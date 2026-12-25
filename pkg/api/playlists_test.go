package api

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
)

// newTitle stores a ready title without a file, for tests of lists and rules.
func (s *testServer) newTitle(artist, title string) string {
	s.t.Helper()
	ctx := s.t.Context()
	locations, err := s.store.ListLocations(ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	if len(locations) == 0 {
		l, err := s.store.CreateLocation(ctx, storage.Location{ID: uuid.New(), Name: "test", Path: "test"})
		if err != nil {
			s.t.Fatal(err)
		}
		locations = []storage.Location{l}
	}
	m, err := s.store.InsertMedia(ctx, storage.Media{
		LocationID: locations[0].ID, Path: uuid.NewString() + ".mp3", Size: 1, ModifiedAt: time.Now(),
		Checksum: []byte(uuid.NewString()), Type: storage.TypeMusic, State: storage.StateReady,
		Artist: artist, Title: title, Format: "mp3", DurationMS: 200_000,
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return m.ID.String()
}

func (s *testServer) newPlaylist(admin, name string, stream any, media ...string) (id, item string) {
	s.t.Helper()
	r := s.must(201, "POST", "/playlists", admin,
		map[string]any{"name": name, "kind": "tracks", "stream_id": stream, "media_ids": media})
	if len(media) > 0 {
		first, _ := r.body["items"].([]any)[0].(map[string]any)
		item, _ = first["id"].(string)
	}
	return r.str("id"), item
}

func names(r response) []string {
	var list []string
	for _, item := range r.items() {
		name, _ := item["name"].(string)
		list = append(list, name)
	}
	return list
}

// Every playlist operation with a key restricted to one stream, against its
// own, a shared and a foreign playlist. The policy lets these operations pass,
// so the handlers are the only protection.
func TestRestrictedPlaylists(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	own := s.newStream(admin, "own").str("id")
	foreign := s.newStream(admin, "foreign").str("id")
	title := s.newTitle("A", "one")
	shared, sharedItem := s.newPlaylist(admin, "shared", nil, title)
	mine, mineItem := s.newPlaylist(admin, "mine", own, title)
	theirs, theirsItem := s.newPlaylist(admin, "theirs", foreign, title)
	key, _ := s.newKey(admin, "manager", own)

	if got := names(s.must(200, "GET", "/playlists", key, nil)); len(got) != 2 || got[0] != "mine" || got[1] != "shared" {
		t.Errorf("list: %v", got)
	}
	s.must(200, "GET", "/playlists?stream_id="+own, key, nil)
	s.must(404, "GET", "/playlists?stream_id="+foreign, key, nil)

	items := map[string]any{"media_ids": []string{title}}
	for name, c := range map[string]struct {
		list, item string
		read       int
		write      int // 0 = allowed
	}{
		"shared":  {shared, sharedItem, 200, 403},
		"foreign": {theirs, theirsItem, 404, 404},
		"unknown": {uuid.NewString(), uuid.NewString(), 404, 404},
		"own":     {mine, mineItem, 200, 0},
	} {
		path := "/playlists/" + c.list
		want := func(allowed int) int {
			if c.write == 0 {
				return allowed
			}
			return c.write
		}
		s.must(c.read, "GET", path, key, nil)
		for _, call := range []struct {
			method, path string
			body         any
			allowed      int
		}{
			{"PATCH", path, map[string]any{"name": name}, 200},
			{"PUT", path + "/items", items, 200},
			{"POST", path + "/items", items, 200},
		} {
			if r := s.do(call.method, call.path, key, call.body); r.status != want(call.allowed) {
				t.Errorf("%s %s on %s playlist: %d %s", call.method, call.path, name, r.status, r.raw)
			}
		}
		item := c.item
		if c.write == 0 {
			// The entries of the own list were replaced above.
			current, _ := s.must(200, "GET", path, key, nil).body["items"].([]any)
			item, _ = current[0].(map[string]any)["id"].(string)
		}
		if r := s.do("DELETE", path+"/items/"+item, key, nil); r.status != want(204) {
			t.Errorf("remove from %s playlist: %d %s", name, r.status, r.raw)
		}
		if r := s.do("DELETE", path, key, nil); r.status != want(204) {
			t.Errorf("delete %s playlist: %d %s", name, r.status, r.raw)
		}
	}

	create := func(stream any) map[string]any {
		return map[string]any{"name": "new", "kind": "tracks", "stream_id": stream}
	}
	s.must(403, "POST", "/playlists", key, create(nil))
	s.must(404, "POST", "/playlists", key, create(foreign))
	s.must(403, "POST", "/playlists", key, map[string]any{"name": "new", "kind": "tracks"})
	created := s.must(201, "POST", "/playlists", key, create(own)).str("id")
	// Handing a playlist on needs the right to write at both ends.
	s.must(403, "PATCH", "/playlists/"+created, key, map[string]any{"stream_id": nil})
	s.must(404, "PATCH", "/playlists/"+created, key, map[string]any{"stream_id": foreign})

	// The base playlist of the own stream must be shared or its own.
	s.must(409, "PATCH", "/streams/"+own, key, map[string]any{"base_playlist_id": theirs})
	s.must(409, "PATCH", "/streams/"+own, key, map[string]any{"base_playlist_id": uuid.NewString()})
	s.must(200, "PATCH", "/streams/"+own, key, map[string]any{"base_playlist_id": shared})
	s.must(200, "PATCH", "/streams/"+own, key, map[string]any{"base_playlist_id": created})
	// The foreign playlist is untouched.
	r := s.must(200, "GET", "/playlists/"+theirs, admin, nil)
	if r.str("name") != "theirs" || r.num("item_count") != 1 {
		t.Errorf("foreign playlist was changed: %s", r.raw)
	}

	s.must(200, "GET", "/media", key, nil)
	s.must(200, "GET", "/media/"+title, key, nil)
	s.must(200, "GET", "/media/"+title+"/rotation", key, nil)
	s.must(200, "GET", "/categories", key, nil)

	viewer, _ := s.newKey(admin, "viewer", own)
	s.must(200, "GET", "/playlists/"+created, viewer, nil)
	s.must(403, "PATCH", "/playlists/"+created, viewer, map[string]any{"name": "x"})
	s.must(403, "POST", "/playlists", viewer, create(own))
}

func TestPlaylistRules(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	one, two := s.newStream(admin, "one").str("id"), s.newStream(admin, "two").str("id")
	a, b, c := s.newTitle("A", "a"), s.newTitle("B", "b"), s.newTitle("C", "c")
	category := s.must(201, "POST", "/categories", admin, map[string]any{"name": "Rock"}).str("id")
	s.must(409, "POST", "/categories", admin, map[string]any{"name": "rock"})

	order := func(r response) string {
		text := ""
		for _, entry := range r.body["items"].([]any) {
			media, _ := entry.(map[string]any)["media"].(map[string]any)
			text += media["title"].(string)
		}
		return text
	}
	list, _ := s.newPlaylist(admin, "list", nil, a, b)
	path := "/playlists/" + list
	r := s.must(200, "POST", path+"/items", admin, map[string]any{"media_ids": []string{c}, "at": 1})
	if order(r) != "acb" {
		t.Errorf("insert: %s", order(r))
	}
	r = s.must(200, "PUT", path+"/items", admin, map[string]any{"media_ids": []string{b, b, a}})
	if order(r) != "bba" {
		t.Errorf("replace: %s", order(r))
	}
	s.must(400, "POST", path+"/items", admin, map[string]any{"media_ids": []string{uuid.NewString()}})
	s.must(400, "PATCH", path, admin, map[string]any{"category_ids": []string{category}})

	s.must(400, "POST", "/playlists", admin,
		map[string]any{"name": "x", "kind": "categories", "media_ids": []string{a}})
	s.must(400, "POST", "/playlists", admin, map[string]any{"name": "x", "kind": "categories", "shuffle": false})
	r = s.must(201, "POST", "/playlists", admin,
		map[string]any{"name": "cats", "kind": "categories", "category_ids": []string{category}})
	if r.body["shuffle"] != true {
		t.Errorf("category playlists shuffle: %s", r.raw)
	}
	cats := "/playlists/" + r.str("id")
	s.must(400, "PATCH", cats, admin, map[string]any{"shuffle": false})
	s.must(400, "PUT", cats+"/items", admin, map[string]any{"media_ids": []string{a}})

	// A playlist in use can neither be deleted nor moved to another stream.
	s.must(200, "PATCH", "/streams/"+one, admin, map[string]any{"base_playlist_id": list, "autodj_enabled": true})
	s.must(409, "DELETE", path, admin, nil)
	s.must(409, "PATCH", path, admin, map[string]any{"stream_id": two})
	s.must(200, "PATCH", path, admin, map[string]any{"stream_id": one})
	s.must(409, "PATCH", "/streams/"+two, admin, map[string]any{"base_playlist_id": list})
	s.must(409, "POST", "/streams", admin, map[string]any{"name": "three", "base_playlist_id": list})
	r = s.must(200, "GET", "/streams/"+one, admin, nil)
	if r.str("base_playlist_id") != list || r.body["autodj_enabled"] != true {
		t.Errorf("stream: %s", r.raw)
	}
	s.must(200, "PATCH", "/streams/"+one, admin, map[string]any{"base_playlist_id": nil})
	s.must(204, "DELETE", path, admin, nil)

	// Deleting a stream takes its playlists with it, even the one it uses.
	mine, _ := s.newPlaylist(admin, "mine", two, a)
	s.must(200, "PATCH", "/streams/"+two, admin, map[string]any{"base_playlist_id": mine})
	s.must(204, "DELETE", "/streams/"+two, admin, nil)
	s.must(404, "GET", "/playlists/"+mine, admin, nil)

	// A removed title leaves playlists and queues and cannot be added.
	other, _ := s.newPlaylist(admin, "other", nil, a, b)
	entry := s.must(201, "POST", "/streams/"+one+"/autodj/queue", admin, map[string]any{"media_id": a})
	s.must(204, "DELETE", "/media/"+a, admin, nil)
	if got := order(s.must(200, "GET", "/playlists/"+other, admin, nil)); got != "b" {
		t.Errorf("after removing: %s", got)
	}
	if items := s.must(200, "GET", "/streams/"+one+"/autodj/queue", admin, nil).items(); len(items) != 0 {
		t.Errorf("queue after removing: %v (%s)", items, entry.raw)
	}
	s.must(400, "PUT", "/playlists/"+other+"/items", admin, map[string]any{"media_ids": []string{a}})
	if total := s.must(200, "GET", "/media", admin, nil).num("total"); total != 2 {
		t.Errorf("removed titles are listed: %d", total)
	}
	if total := s.must(200, "GET", "/media?state=removed", admin, nil).num("total"); total != 1 {
		t.Errorf("removed titles: %d", total)
	}
	if r := s.must(200, "POST", "/media/"+a+"/restore", admin, nil); r.str("state") != "pending" {
		t.Errorf("an unanalysed title waits after restoring: %s", r.raw)
	}
	s.must(409, "POST", "/media/"+a+"/restore", admin, nil)
}

func TestMediaAndRotation(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	a, b := s.newTitle("A", "a"), s.newTitle("B", "b")

	r := s.must(200, "PATCH", "/media/"+a, admin, map[string]any{
		"title": " New ", "artist": "Someone", "year": 1999, "type": "jingle", "start_cut_ms": 1000, "end_cut_ms": 2000,
	})
	if r.str("title") != "New" || r.str("type") != "jingle" || r.num("year") != 1999 || r.num("end_cut_ms") != 2000 {
		t.Errorf("update: %s", r.raw)
	}
	for _, cuts := range []map[string]any{
		{"end_cut_ms": 1000},
		{"start_cut_ms": 200_000, "end_cut_ms": nil},
		{"end_cut_ms": 200_001},
	} {
		s.must(400, "PATCH", "/media/"+a, admin, cuts)
	}
	s.must(200, "PATCH", "/media/"+a, admin, map[string]any{"start_cut_ms": nil, "end_cut_ms": nil, "year": nil})

	category := s.must(201, "POST", "/categories", admin, map[string]any{"name": "Rock"}).str("id")
	other := s.must(201, "POST", "/categories", admin, map[string]any{"name": "Pop"}).str("id")
	r = s.must(200, "POST", "/categories/"+category+"/media", admin, map[string]any{"add": []string{a, b}})
	if r.num("media_count") != 2 {
		t.Errorf("assign: %s", r.raw)
	}
	s.must(400, "POST", "/categories/"+category+"/media", admin, map[string]any{"add": []string{uuid.NewString()}})
	s.must(200, "PATCH", "/media/"+a, admin, map[string]any{"category_ids": []string{category, other}})
	if total := s.must(200, "GET", "/media?category_id="+other, admin, nil).num("total"); total != 1 {
		t.Errorf("by category: %d", total)
	}
	if total := s.must(200, "GET", "/media?q=someone&type=jingle", admin, nil).num("total"); total != 1 {
		t.Errorf("by text and type: %d", total)
	}

	// The example of the specification: 5 days high, 3 medium, 2 high,
	// 6 medium, then low again.
	plan := []map[string]any{
		{"days": 5, "level": "high"}, {"days": 3, "level": "medium"},
		{"days": 2, "level": "high"}, {"days": 6, "level": "medium"},
	}
	r = s.must(200, "PUT", "/media/"+a+"/rotation", admin, map[string]any{"segments": plan})
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }
	text := func(r response) string {
		out := ""
		for _, v := range r.body["ranges"].([]any) {
			m := v.(map[string]any)
			out += m["from"].(string) + ".." + m["to"].(string) + " " + m["level"].(string) + "; "
		}
		return out
	}
	want := day(0) + ".." + day(4) + " high; " + day(5) + ".." + day(7) + " medium; " +
		day(8) + ".." + day(9) + " high; " + day(10) + ".." + day(15) + " medium; "
	if r.str("level") != "high" || text(r) != want {
		t.Errorf("plan: %s %s, want %s", r.str("level"), text(r), want)
	}

	// A single day in the middle of a range splits it.
	r = s.must(200, "PUT", "/media/"+a+"/rotation/"+day(2), admin, map[string]any{"level": "low"})
	want = day(0) + ".." + day(1) + " high; " + day(3) + ".." + day(4) + " high; " + day(5) + ".." + day(7) + " medium; " +
		day(8) + ".." + day(9) + " high; " + day(10) + ".." + day(15) + " medium; "
	if text(r) != want {
		t.Errorf("single day: %s, want %s", text(r), want)
	}
	// A new plan from a later day keeps the days before it.
	r = s.must(200, "PUT", "/media/"+a+"/rotation", admin,
		map[string]any{"start_date": day(4), "segments": []map[string]any{{"days": 1, "level": "medium"}}})
	want = day(0) + ".." + day(1) + " high; " + day(3) + ".." + day(3) + " high; " + day(4) + ".." + day(4) + " medium; "
	if text(r) != want {
		t.Errorf("replaced: %s, want %s", text(r), want)
	}

	s.must(204, "POST", "/media/rotation", admin, map[string]any{
		"media_ids": []string{b, b}, "segments": []map[string]any{{"days": 1, "level": "high"}},
	})
	if level := s.must(200, "GET", "/media/"+b+"/rotation", admin, nil).str("level"); level != "high" {
		t.Errorf("bulk: %s", level)
	}
	s.must(400, "POST", "/media/rotation", admin, map[string]any{
		"media_ids": []string{uuid.NewString()}, "segments": []map[string]any{},
	})
	s.must(404, "PUT", "/media/"+uuid.NewString()+"/rotation", admin, map[string]any{"segments": []map[string]any{}})
}

func TestSettingsOfStageC(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	r := s.must(200, "GET", "/settings", admin, nil)
	if r.num("rotation_low_hours") != 24 || r.num("weight_high") != 3 || r.num("artist_distance_minutes") != 120 ||
		r.body["skip_silence"] != true || r.num("loudness_target_lufs") != -14 {
		t.Errorf("defaults: %s", r.raw)
	}
	r = s.must(200, "PATCH", "/settings", admin, map[string]any{"rotation_high_hours": 2, "skip_silence": false})
	if r.num("rotation_high_hours") != 2 || r.body["skip_silence"] != false || r.num("rotation_low_hours") != 24 {
		t.Errorf("update: %s", r.raw)
	}
	s.must(400, "PATCH", "/settings", admin, map[string]any{"weight_low": 0})
}

func TestQueueAndActions(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	stream := s.newStream(admin, "one").str("id")
	path := "/streams/" + stream
	a, b := s.newTitle("A", "a"), s.newTitle("B", "b")

	s.must(201, "POST", path+"/autodj/queue", admin, map[string]any{"media_id": a})
	entry := s.must(201, "POST", path+"/autodj/queue", admin, map[string]any{"media_id": b, "next": true}).str("id")
	queue := s.must(200, "GET", path+"/autodj/queue", admin, nil).items()
	if len(queue) != 2 || queue[0]["id"] != entry {
		t.Errorf("next goes first: %v", queue)
	}
	s.must(204, "DELETE", path+"/autodj/queue/"+entry, admin, nil)
	s.must(404, "DELETE", path+"/autodj/queue/"+entry, admin, nil)
	s.must(400, "POST", path+"/autodj/queue", admin, map[string]any{"media_id": uuid.NewString()})
	s.must(404, "POST", "/streams/"+uuid.NewString()+"/autodj/queue", admin, map[string]any{"media_id": a})

	if r := s.do("POST", path+"/autodj/skip", admin, nil); r.status != 409 || r.code() != codeNotPlaying {
		t.Errorf("skip without a title: %d %s", r.status, r.raw)
	}
	if r := s.do("POST", path+"/dj/on-air", admin, nil); r.status != 409 || r.code() != codeNotWaiting {
		t.Errorf("on air without a DJ: %d %s", r.status, r.raw)
	}
	if items := s.must(200, "GET", path+"/history", admin, nil).items(); len(items) != 0 {
		t.Errorf("history: %v", items)
	}
}
