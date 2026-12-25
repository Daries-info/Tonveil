package api

import (
	"testing"

	"github.com/google/uuid"
)

func TestSchedules(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	one, two := s.newStream(admin, "one").str("id"), s.newStream(admin, "two").str("id")
	shared, _ := s.newPlaylist(admin, "shared", nil, s.newTitle("A", "a"))
	foreign, _ := s.newPlaylist(admin, "foreign", two, s.newTitle("B", "b"))
	path := "/streams/" + one + "/schedules"

	r := s.must(201, "POST", path, admin, map[string]any{"name": " news ", "playlist_id": shared})
	if r.str("name") != "news" || r.num("priority") != 50 || r.body["enabled"] != true || r.body["repeat"] != true ||
		r.body["from_start"] != false || r.body["start_time"] != nil || len(r.body["weekdays"].([]any)) != 0 {
		t.Errorf("defaults: %s", r.raw)
	}
	id := r.str("id")

	for name, body := range map[string]map[string]any{
		"no end":       {"start_time": "10:00"},
		"no length":    {"start_time": "10:00", "end_time": "10:00"},
		"no time":      {"start_time": "24:00", "end_time": "10:00"},
		"backwards":    {"from_date": "2030-02-01", "to_date": "2030-01-31"},
		"weekday 8":    {"weekdays": []int{8}},
		"priority":     {"priority": 101},
		"unknown":      {"foo": 1},
		"empty":        {},
		"blank name":   {"name": "  "},
		"wrong format": {"start_time": "9:00", "end_time": "10:00"},
	} {
		if r := s.do("PATCH", path+"/"+id, admin, body); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	s.must(409, "PATCH", path+"/"+id, admin, map[string]any{"playlist_id": foreign})
	s.must(409, "POST", path, admin, map[string]any{"name": "x", "playlist_id": foreign})
	s.must(409, "POST", path, admin, map[string]any{"name": "x", "playlist_id": uuid.NewString()})

	r = s.must(200, "PATCH", path+"/"+id, admin, map[string]any{
		"weekdays": []int{1, 5}, "start_time": "22:00", "end_time": "02:30",
		"from_date": "2030-01-01", "to_date": "2030-12-31", "priority": 0, "from_start": true, "repeat": false,
	})
	if r.str("start_time") != "22:00" || r.str("end_time") != "02:30" || r.str("to_date") != "2030-12-31" ||
		r.num("priority") != 0 || r.body["repeat"] != false {
		t.Errorf("update: %s", r.raw)
	}
	r = s.must(200, "PATCH", path+"/"+id, admin, map[string]any{"start_time": nil, "end_time": nil, "from_date": nil})
	if r.body["start_time"] != nil || r.body["from_date"] != nil || r.str("to_date") != "2030-12-31" {
		t.Errorf("cleared: %s", r.raw)
	}

	// The playlist is in use now.
	s.must(409, "DELETE", "/playlists/"+shared, admin, nil)
	s.must(409, "PATCH", "/playlists/"+shared, admin, map[string]any{"stream_id": two})
	if items := s.must(200, "GET", path, admin, nil).items(); len(items) != 1 {
		t.Errorf("list: %v", items)
	}
	// Another stream does not see it.
	s.must(404, "PATCH", "/streams/"+two+"/schedules/"+id, admin, map[string]any{"name": "mine"})
	s.must(404, "DELETE", "/streams/"+two+"/schedules/"+id, admin, nil)
	s.must(404, "GET", "/streams/"+uuid.NewString()+"/schedules", admin, nil)

	s.must(204, "DELETE", path+"/"+id, admin, nil)
	s.must(404, "DELETE", path+"/"+id, admin, nil)
	s.must(204, "DELETE", "/playlists/"+shared, admin, nil)
}

func TestInserts(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	stream := s.newStream(admin, "one").str("id")
	list, _ := s.newPlaylist(admin, "jingles", stream, s.newTitle("A", "a"))
	path := "/streams/" + stream + "/inserts"
	base := func(more map[string]any) map[string]any {
		body := map[string]any{"name": "jingles", "playlist_id": list}
		for k, v := range more {
			body[k] = v
		}
		return body
	}
	for name, body := range map[string]map[string]any{
		"no rule":   base(nil),
		"two rules": base(map[string]any{"every_songs": 3, "every_minutes": 3}),
		"no minute": base(map[string]any{"at_minutes": []int{}}),
		"minute 60": base(map[string]any{"at_minutes": []int{60}}),
		"too many":  base(map[string]any{"every_songs": 3, "count": 11}),
	} {
		if r := s.do("POST", path, admin, body); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	r := s.must(201, "POST", path, admin, base(map[string]any{"every_songs": 3}))
	if r.num("count") != 1 || r.num("every_songs") != 3 || r.body["every_minutes"] != nil {
		t.Errorf("created: %s", r.raw)
	}
	id := r.str("id")
	// The result must have one rule.
	s.must(400, "PATCH", path+"/"+id, admin, map[string]any{"every_minutes": 20})
	r = s.must(200, "PATCH", path+"/"+id, admin, map[string]any{"at_minutes": []int{0, 30}, "every_songs": nil, "count": 2})
	if r.body["every_songs"] != nil || len(r.body["at_minutes"].([]any)) != 2 || r.num("count") != 2 {
		t.Errorf("changed: %s", r.raw)
	}
	r = s.must(200, "PATCH", path+"/"+id, admin, map[string]any{"at_minutes": []int{}, "every_minutes": 20})
	if r.num("every_minutes") != 20 || len(r.body["at_minutes"].([]any)) != 0 {
		t.Errorf("changed again: %s", r.raw)
	}

	// A stream goes with its rules and playlists.
	s.must(201, "POST", "/streams/"+stream+"/schedules", admin, map[string]any{"name": "x", "playlist_id": list})
	s.must(204, "DELETE", "/streams/"+stream, admin, nil)
	s.must(404, "GET", path, admin, nil)
	s.must(404, "GET", "/playlists/"+list, admin, nil)
}

func TestCrossfadeSetting(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	r := s.newStream(admin, "one")
	if r.num("crossfade_ms") != 0 {
		t.Errorf("a new stream crossfades: %s", r.raw)
	}
	path := "/streams/" + r.str("id")
	s.must(400, "PATCH", path, admin, map[string]any{"crossfade_ms": 10001})
	if r := s.must(200, "PATCH", path, admin, map[string]any{"crossfade_ms": 3000}); r.num("crossfade_ms") != 3000 {
		t.Errorf("update: %s", r.raw)
	}
	if r := s.must(200, "PATCH", path, admin, map[string]any{"name": "two"}); r.num("crossfade_ms") != 3000 {
		t.Errorf("kept: %s", r.raw)
	}
}
