package api

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/stream"
)

// scripted answers every control action with err and notes what was meant.
type scripted struct {
	idleRuntime
	err          error
	calls        int
	playback, dj *uuid.UUID
	state        *stream.DJState
}

func (r *scripted) Disconnect(_ uuid.UUID, dj *uuid.UUID, state *stream.DJState, _ time.Duration) error {
	r.calls++
	r.dj, r.state = dj, state
	return r.err
}

func (r *scripted) Skip(_ uuid.UUID, playback *uuid.UUID) error {
	r.calls++
	r.playback = playback
	return r.err
}

func (r *scripted) OnAir(_ uuid.UUID, dj *uuid.UUID) error {
	r.calls++
	r.dj = dj
	return r.err
}

// raw sends a body with the given content type; "" leaves the header out.
func (s *testServer) raw(path, key, contentType, body string) (int, string) {
	s.t.Helper()
	req, err := http.NewRequest("POST", s.url(path), strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := s.client.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(res.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	return res.StatusCode, string(answer)
}

func TestExpectations(t *testing.T) {
	runtime := &scripted{}
	s := startServer(t, func(o *Options) { o.Runtime = runtime })
	admin := s.admin()
	path := "/streams/" + s.newStream(admin, "one").str("id")
	id := uuid.New()

	actions := []struct {
		path, field, nothing string
		got                  func() *uuid.UUID
	}{
		{path + "/autodj/skip", "playback_id", codeNotPlaying, func() *uuid.UUID { return runtime.playback }},
		{path + "/dj/on-air", "dj_id", codeNotWaiting, func() *uuid.UUID { return runtime.dj }},
		{path + "/dj/disconnect", "dj_id", codeNoDJ, func() *uuid.UUID { return runtime.dj }},
	}
	for _, a := range actions {
		// Without a body, whatever the header says, and with an empty object
		// nothing is expected.
		runtime.err = nil
		for _, c := range []struct{ contentType, body string }{
			{"", ""}, {"application/json", ""}, {"application/json", "{}"},
		} {
			calls := runtime.calls
			if status, answer := s.raw(a.path, admin, c.contentType, c.body); status != 204 {
				t.Errorf("%s with %q %q: %d %s", a.path, c.contentType, c.body, status, answer)
			}
			if runtime.calls != calls+1 || a.got() != nil {
				t.Errorf("%s with %q: expected %v", a.path, c.body, a.got())
			}
		}
		body := map[string]any{a.field: id}
		s.must(204, "POST", a.path, admin, body)
		if got := a.got(); got == nil || *got != id {
			t.Errorf("%s: %v reached the stream", a.path, got)
		}
		for err, code := range map[error]string{stream.ErrChanged: codeChanged, stream.ErrNothing: a.nothing} {
			runtime.err = err
			if r := s.do("POST", a.path, admin, body); r.status != 409 || r.code() != code {
				t.Errorf("%s: %d %s, want %s", a.path, r.status, r.raw, code)
			}
		}
		// A misspelled or broken expectation is not ignored.
		calls := runtime.calls
		s.must(400, "POST", a.path, admin, map[string]any{"playbackid": id})
		s.must(400, "POST", a.path, admin, map[string]any{a.field: "yesterday"})
		// The same holds when the client says nothing or something else about
		// the type, as curl -d does.
		for _, contentType := range []string{"", "application/x-www-form-urlencoded"} {
			for _, broken := range []string{
				`{"playbackid":"` + id.String() + `"}`, `{"` + a.field + `":"yesterday"}`,
			} {
				if status, answer := s.raw(a.path, admin, contentType, broken); status != 400 {
					t.Errorf("%s with %q %s: %d %s", a.path, contentType, broken, status, answer)
				}
			}
		}
		if runtime.calls != calls {
			t.Errorf("%s acted on a broken request", a.path)
		}
	}

	runtime.err = nil
	s.must(204, "POST", path+"/dj/disconnect", admin, map[string]any{"dj_state": "waiting"})
	if runtime.state == nil || *runtime.state != stream.DJWaiting {
		t.Errorf("state %v", runtime.state)
	}
	s.must(400, "POST", path+"/dj/disconnect", admin, map[string]any{"dj_state": "none"})

	// Only actions that happened are in the change log.
	count := map[string]int{}
	for _, entry := range s.must(200, "GET", "/audit?limit=200", admin, nil).items() {
		action, _ := entry["action"].(string)
		count[action]++
	}
	if count["autodj.skip"] != 4 || count["dj.on_air"] != 4 || count["dj.disconnect"] != 5 {
		t.Errorf("change log: %v", count)
	}
}
