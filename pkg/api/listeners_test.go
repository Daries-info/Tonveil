package api

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
)

func TestListenerSettingsOfStreams(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	stream := s.newStream(admin, "one")
	offered := func(r response) string {
		return fmt.Sprint(r.body["listener_formats"], r.body["listener_bitrates"], r.body["opus_titles"])
	}
	if got := offered(stream); got != "[mp3 aac opus] [64 96 128 192 256 320] false" {
		t.Errorf("defaults: %s", got)
	}
	path := "/streams/" + stream.str("id")
	changed := s.must(200, "PATCH", path, admin, map[string]any{
		"listener_formats": []string{"mp3"}, "listener_bitrates": []int{128}, "opus_titles": true,
	})
	if got := offered(changed); got != "[mp3] [128] true" {
		t.Errorf("changed: %s", got)
	}
	// Other changes leave them alone.
	if got := offered(s.must(200, "PATCH", path, admin, map[string]any{"name": "two"})); got != "[mp3] [128] true" {
		t.Errorf("after another change: %s", got)
	}
	created := s.must(201, "POST", "/streams", admin, map[string]any{"name": "three", "listener_formats": []string{"opus"}})
	if got := offered(created); got != "[opus] [64 96 128 192 256 320] false" {
		t.Errorf("created: %s", got)
	}
	for _, body := range []map[string]any{
		{"listener_formats": []string{}},
		{"listener_formats": []string{"flac"}},
		{"listener_formats": []string{"mp3", "mp3"}},
		{"listener_bitrates": []int{32}},
		{"default_bitrate": 96},
	} {
		s.must(400, "PATCH", path, admin, body)
	}
}

func TestListenerRetentionSetting(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	if got := s.must(200, "GET", "/settings", admin, nil).num("listener_retention_days"); got != 90 {
		t.Errorf("default %d", got)
	}
	r := s.must(200, "PATCH", "/settings", admin, map[string]any{"listener_retention_days": 400})
	if r.num("listener_retention_days") != 400 {
		t.Errorf("changed: %s", r.raw)
	}
	r = s.must(200, "PATCH", "/settings", admin, map[string]any{"max_listeners": 100})
	if r.num("listener_retention_days") != 400 {
		t.Errorf("after another change: %s", r.raw)
	}
	s.must(400, "PATCH", "/settings", admin, map[string]any{"listener_retention_days": 31})
}

func TestStatistics(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	id := s.must(201, "POST", "/streams", admin, map[string]any{"name": "one", "timezone": "Asia/Kolkata"}).str("id")
	other := s.newStream(admin, "other").str("id")

	at := time.Date(2026, 3, 10, 12, 40, 0, 0, time.UTC)
	err := s.store.InTx(context.Background(), func(q storage.Queries) error {
		return q.ApplyListenerBatch(context.Background(), storage.ListenerBatch{
			Stream: uuid.MustParse(id), Number: 1, At: at, Peak: 3,
			Hours: []storage.ListenerHour{
				{Country: "DE", Format: "mp3", Bitrate: 128, Sessions: 2, Seconds: 60, Bytes: 100},
				{Country: "AT", Format: "opus", Bitrate: 320, Sessions: 1, Seconds: 30, Bytes: 50},
			},
		}, 90*24*time.Hour)
	})
	if err != nil {
		t.Fatal(err)
	}

	path := "/streams/" + id + "/statistics?from=2026-03-01T00:00:00Z&to=2026-04-01T00:00:00Z"
	rows := s.must(200, "GET", path, admin, nil).items()
	if len(rows) != 1 || rows[0]["sessions"] != 3.0 || rows[0]["seconds"] != 90.0 || rows[0]["bytes"] != 150.0 ||
		rows[0]["peak_listeners"] != 3.0 || rows[0]["start"] != "2026-03-10T00:00:00+05:30" {
		t.Errorf("days: %v", rows)
	}
	for group, want := range map[string]string{"country": "AT DE", "format": "mp3 opus", "bitrate": "128 320"} {
		rows := s.must(200, "GET", path+"&interval=hour&group_by="+group, admin, nil).items()
		var got []string
		for _, r := range rows {
			got = append(got, fmt.Sprint(r[group]))
			if _, there := r["peak_listeners"]; there {
				t.Errorf("a peak cannot be split by %s: %v", group, r)
			}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("group %s: %v", group, got)
		}
	}
	if rows := s.must(200, "GET", "/streams/"+id+"/statistics", admin, nil).items(); rows == nil {
		t.Error("the default span must work")
	}
	if rows := s.must(200, "GET", "/streams/"+other+"/statistics?interval=month", admin, nil).items(); len(rows) != 0 {
		t.Errorf("another stream: %v", rows)
	}
	s.must(400, "GET", "/streams/"+id+"/statistics?from=2026-03-02T00:00:00Z&to=2026-03-01T00:00:00Z", admin, nil)
	s.must(400, "GET", path+"&interval=week", admin, nil)
	s.must(404, "GET", "/streams/"+uuid.NewString()+"/statistics", admin, nil)

	// A key for some streams sees only theirs.
	viewer, _ := s.newKey(admin, "viewer", other)
	s.must(200, "GET", "/streams/"+other+"/statistics", viewer, nil)
	if r := s.do("GET", "/streams/"+id+"/statistics", viewer, nil); r.status != 403 && r.status != 404 {
		t.Errorf("foreign stream: %d %s", r.status, r.raw)
	}

	// The statistics go with the stream.
	s.must(204, "DELETE", "/streams/"+id, admin, nil)
	s.must(404, "GET", path, admin, nil)
}

type fakeGeoIP struct {
	triggered, cleared int
	busy               bool
}

func (f *fakeGeoIP) Trigger()      { f.triggered++ }
func (f *fakeGeoIP) Request() bool { return !f.busy }
func (f *fakeGeoIP) Clear()        { f.cleared++ }

func TestGeoip(t *testing.T) {
	countries := &fakeGeoIP{}
	s := startServer(t, func(o *Options) { o.GeoIP = countries })
	admin := s.admin()
	const license = "very-secret-license-key"

	r := s.must(200, "GET", "/geoip", admin, nil)
	if r.body["configured"] != false || !strings.Contains(r.str("attribution"), "MaxMind") {
		t.Errorf("empty: %s", r.raw)
	}
	s.must(409, "POST", "/geoip/update", admin, nil)
	s.must(404, "DELETE", "/geoip", admin, nil)
	s.must(400, "PUT", "/geoip", admin, map[string]any{"account_id": "abc", "license_key": license})

	r = s.must(200, "PUT", "/geoip", admin, map[string]any{"account_id": "42", "license_key": license})
	if r.body["configured"] != true || r.str("account_id") != "42" || countries.triggered != 1 {
		t.Errorf("stored: %s, triggered %d", r.raw, countries.triggered)
	}
	answers := r.raw + s.must(200, "GET", "/geoip", admin, nil).raw + s.must(200, "GET", "/audit", admin, nil).raw
	if strings.Contains(answers, license) {
		t.Error("the license key was given out")
	}

	s.must(202, "POST", "/geoip/update", admin, nil)
	countries.busy = true
	s.must(429, "POST", "/geoip/update", admin, nil)

	s.must(204, "DELETE", "/geoip", admin, nil)
	if countries.cleared != 1 {
		t.Errorf("cleared %d times", countries.cleared)
	}
}
