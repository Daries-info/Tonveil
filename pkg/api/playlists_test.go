package api

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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

	if got := names(s.must(200, "GET", "/playlists", key, nil)); !slices.Equal(got, []string{"Default", "mine", "shared"}) {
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
	// Removing leaves a gap in the positions, which the next insert closes.
	first := r.body["items"].([]any)[0].(map[string]any)["id"].(string)
	s.must(204, "DELETE", path+"/items/"+first, admin, nil)
	r = s.must(200, "POST", path+"/items", admin, map[string]any{"media_ids": []string{c}, "at": 1})
	if order(r) != "bca" {
		t.Errorf("insert after removing: %s", order(r))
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

	// A removed title leaves playlists and cannot be added.
	other, _ := s.newPlaylist(admin, "other", nil, a, b)
	s.must(204, "DELETE", "/media/"+a, admin, nil)
	if got := order(s.must(200, "GET", "/playlists/"+other, admin, nil)); got != "b" {
		t.Errorf("after removing: %s", got)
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

// An unknown category or stream names the field, not the database.
func TestUnknownReferences(t *testing.T) {
	s, media := libraryServer(t)
	admin := s.admin()
	for _, dir := range []string{"in", "other"} {
		if err := os.Mkdir(filepath.Join(media, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	playlist := "/playlists/" + s.must(201, "POST", "/playlists", admin,
		map[string]any{"name": "list", "kind": "categories"}).str("id")
	folder := "/import-folders/" + s.must(201, "POST", "/import-folders", admin,
		map[string]any{"name": "in", "path": "in"}).str("id")
	title := "/media/" + s.newTitle("A", "a")
	unknown := []string{uuid.NewString()}

	for _, c := range []struct {
		method, path, field string
		body                map[string]any
	}{
		{"POST", "/playlists", "category_ids", map[string]any{"name": "x", "kind": "categories", "category_ids": unknown}},
		{"POST", "/playlists", "stream_id", map[string]any{"name": "x", "kind": "tracks", "stream_id": unknown[0]}},
		{"PATCH", playlist, "category_ids", map[string]any{"category_ids": unknown}},
		{"PATCH", playlist, "stream_id", map[string]any{"stream_id": unknown[0]}},
		{"PATCH", title, "category_ids", map[string]any{"category_ids": unknown}},
		{"POST", "/import-folders", "category_ids",
			map[string]any{"name": "x", "path": "other", "category_ids": unknown}},
		{"PATCH", folder, "category_ids", map[string]any{"category_ids": unknown}},
		{"POST", "/keys", "stream_ids", map[string]any{"name": "x", "role": "viewer", "stream_ids": unknown}},
	} {
		r := s.do(c.method, c.path, admin, c.body)
		failed, _ := r.body["error"].(map[string]any)
		details, _ := failed["details"].(map[string]any)
		message, _ := failed["message"].(string)
		if r.status != 400 || r.code() != codeValidation || details["field"] != c.field ||
			details["rule"] != "unknown" || strings.Contains(message, "fkey") {
			t.Errorf("%s %s: %d %s", c.method, c.path, r.status, r.raw)
		}
	}
}

// Every order can be reversed and paged through without gaps.
func TestSortedTitles(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	ctx := t.Context()
	location, err := s.store.CreateLocation(ctx, storage.Location{ID: uuid.New(), Name: "test", Path: "test"})
	if err != nil {
		t.Fatal(err)
	}
	// In the order of their creation.
	for _, m := range []storage.Media{
		{Artist: "b", Title: "x", DurationMS: 3000},
		{Artist: "a", Title: "z", DurationMS: 1000},
		{Artist: "c", Title: "y", DurationMS: 1000},
		{Artist: "a", Title: "w", DurationMS: 2000},
	} {
		m.LocationID, m.Path, m.Checksum = location.ID, m.Title+".mp3", []byte(m.Title)
		m.ModifiedAt, m.Type, m.State, m.Format = time.Now(), storage.TypeMusic, storage.StateReady, "mp3"
		if _, err := s.store.InsertMedia(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	titles := func(query string) (all string) {
		for _, m := range s.must(200, "GET", "/media?"+query, admin, nil).items() {
			all += m["title"].(string)
		}
		return all
	}
	reversed := func(text string) string {
		r := []byte(text)
		slices.Reverse(r)
		return string(r)
	}
	for query, want := range map[string]string{
		"": "wzxy", "sort=artist": "wzxy", "sort=title": "wxyz", "sort=created_at": "xzyw",
		// The two of equal length come in the order of their IDs.
		"sort=duration": "",
	} {
		asc := titles(query)
		if want != "" && asc != want {
			t.Errorf("%q: %s, want %s", query, asc, want)
		}
		if want == "" && asc != "zywx" && asc != "yzwx" {
			t.Errorf("%q: %s", query, asc)
		}
		if desc := titles(query + "&order=desc"); desc != reversed(asc) {
			t.Errorf("%q descending: %s after %s", query, desc, asc)
		}
		paged := ""
		for offset := range 4 {
			paged += titles(query + "&limit=1&offset=" + strconv.Itoa(offset))
		}
		if paged != asc {
			t.Errorf("%q in pages: %s, want %s", query, paged, asc)
		}
	}
	s.must(400, "GET", "/media?sort=size", admin, nil)
	s.must(400, "GET", "/media?order=up", admin, nil)
}

// Reordering keeps the entries and refuses an outdated state.
func TestReorderPlaylist(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	a, b := s.newTitle("A", "a"), s.newTitle("B", "b")
	list, _ := s.newPlaylist(admin, "list", nil, a, b, a)
	path := "/playlists/" + list
	entries := func(r response) (ids []string, order string) {
		for _, entry := range r.body["items"].([]any) {
			e := entry.(map[string]any)
			ids = append(ids, e["id"].(string))
			order += e["media"].(map[string]any)["title"].(string)
		}
		return ids, order
	}
	read := s.must(200, "GET", path, admin, nil)
	ids, _ := entries(read)
	state := read.str("updated_at")
	turned := []string{ids[2], ids[0], ids[1]}

	r := s.must(200, "PUT", path+"/items", admin, map[string]any{"item_ids": turned, "updated_at": state})
	if got, order := entries(r); !slices.Equal(got, turned) || order != "aab" {
		t.Errorf("reorder: %s %v", order, got)
	}
	// The first state is outdated now.
	for _, body := range []map[string]any{
		{"item_ids": ids, "updated_at": state},
		{"media_ids": []string{b}, "updated_at": state},
		{"item_ids": ids[:2]},
		{"item_ids": []string{ids[0], ids[1], uuid.NewString()}},
		{"item_ids": append(slices.Clone(ids), uuid.NewString())},
	} {
		if r := s.do("PUT", path+"/items", admin, body); r.status != 409 || r.code() != codeConflict {
			t.Errorf("%v: %d %s", body, r.status, r.raw)
		}
	}
	for name, body := range map[string]map[string]any{
		"both":         {"item_ids": ids, "media_ids": []string{a}},
		"neither":      {"updated_at": state},
		"twice":        {"item_ids": []string{ids[0], ids[0], ids[1]}},
		"twice, upper": {"item_ids": []string{ids[0], strings.ToUpper(ids[0]), ids[1]}},
	} {
		if r := s.do("PUT", path+"/items", admin, body); r.status != 400 || r.code() != codeValidation {
			t.Errorf("%s: %d %s", name, r.status, r.raw)
		}
	}
	if got, _ := entries(s.must(200, "GET", path, admin, nil)); !slices.Equal(got, turned) {
		t.Errorf("a refused change was stored: %v", got)
	}
	// A title in the bin is gone from the list, which an old list does not know.
	state = s.must(200, "GET", path, admin, nil).str("updated_at")
	s.must(204, "DELETE", "/media/"+b, admin, nil)
	s.must(409, "PUT", path+"/items", admin, map[string]any{"item_ids": turned})
	s.must(400, "PUT", path+"/items", admin, map[string]any{"media_ids": []string{a, b}, "updated_at": state})
	rest, _ := entries(s.must(200, "GET", path, admin, nil))
	s.must(200, "PUT", path+"/items", admin, map[string]any{"item_ids": []string{rest[1], rest[0]}})
	s.must(200, "PUT", path+"/items", admin, map[string]any{"media_ids": []string{}})
	s.must(200, "PUT", path+"/items", admin, map[string]any{"item_ids": []string{}})

	// A restricted key reorders only playlists of its streams.
	own, other := s.newStream(admin, "own").str("id"), s.newStream(admin, "other").str("id")
	key, _ := s.newKey(admin, "manager", own)
	mine, item := s.newPlaylist(admin, "mine", own, a)
	s.must(200, "PUT", "/playlists/"+mine+"/items", key, map[string]any{"item_ids": []string{item}})
	foreign, item := s.newPlaylist(admin, "foreign", other, a)
	s.must(404, "PUT", "/playlists/"+foreign+"/items", key, map[string]any{"item_ids": []string{item}})
}

// Playlists and title lists say how much there is to play.
func TestPlayableTotals(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	a, b := s.newTitle("A", "a"), s.newTitle("B", "zulu") // 200 seconds each
	rock := s.must(201, "POST", "/categories", admin, map[string]any{"name": "Rock"}).str("id")
	pop := s.must(201, "POST", "/categories", admin, map[string]any{"name": "Pop"}).str("id")
	empty := s.must(201, "POST", "/categories", admin, map[string]any{"name": "Empty"}).str("id")
	s.must(200, "POST", "/categories/"+rock+"/media", admin, map[string]any{"add": []string{a, b}})
	s.must(200, "POST", "/categories/"+pop+"/media", admin, map[string]any{"add": []string{a}})

	totals := func(r response, count, ms int) {
		t.Helper()
		if r.num("playable_count") != count || r.num("playable_duration_ms") != ms {
			t.Errorf("%d and %d wanted: %s", count, ms, r.raw)
		}
	}
	list, _ := s.newPlaylist(admin, "list", nil, a, b, a)
	totals(s.computed(admin, "/playlists/"+list), 3, 600_000)
	cats := s.must(201, "POST", "/playlists", admin,
		map[string]any{"name": "cats", "kind": "categories", "category_ids": []string{rock, pop}})
	totals(s.computed(admin, "/playlists/"+cats.str("id")), 2, 400_000)
	none := s.must(201, "POST", "/playlists", admin, map[string]any{"name": "none", "kind": "tracks"})
	totals(s.computed(admin, "/playlists/"+none.str("id")), 0, 0)
	listed := named(s.computed(admin, "/playlists"), "cats")
	if listed["playable_count"] != 2.0 || listed["playable_duration_ms"] != 400_000.0 {
		t.Errorf("list: %v", listed)
	}

	for query, want := range map[string][2]int{
		"":                                 {2, 400_000},
		"category_ids=" + rock + "," + pop: {2, 400_000},
		"category_ids=" + pop:              {1, 200_000},
		"category_ids=" + empty + "," + uuid.NewString():       {0, 0},
		"category_ids=" + pop + "&category_id=" + rock:         {1, 200_000},
		"category_ids=" + rock + "&state=ready&q=zulu&limit=1": {1, 200_000},
		"category_ids=" + rock + "&state=pending":              {0, 0},
		"category_ids=" + rock + "&limit=1":                    {2, 400_000},
	} {
		r := s.must(200, "GET", "/media?"+query, admin, nil)
		if r.num("total") != want[0] || r.num("total_duration_ms") != want[1] {
			t.Errorf("%q: %s", query, r.raw)
		}
	}
	s.must(400, "GET", "/media?category_ids=rock", admin, nil)
}

// computed reads until the playlists in the answer are current.
func (s *testServer) computed(key, path string) response {
	s.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		r := s.must(200, "GET", path, key, nil)
		playlists := r.items()
		if r.body["playable_state"] != nil {
			playlists = []map[string]any{r.body}
		}
		if !slices.ContainsFunc(playlists, func(p map[string]any) bool { return p["playable_state"] != "current" }) {
			return r
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("not computed: %s", r.raw)
		}
	}
}

// Reading never waits for playlist values, and stopping never waits for the
// one computing them.
func TestPlayableTotalsInBackground(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	a, b := s.newTitle("A", "a"), s.newTitle("B", "b") // 200 seconds each
	list, _ := s.newPlaylist(admin, "list", nil, a)
	s.computed(admin, "/playlists")

	// While another connection holds the lock nothing gets computed.
	db, err := pgx.Connect(t.Context(), s.cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(context.Background()) })
	lock := func(function string) {
		t.Helper()
		// storage.lockTotals
		if _, err := db.Exec(t.Context(), "SELECT "+function+"($1)", int64(0x746f6e7665696c03)); err != nil {
			t.Fatal(err)
		}
	}
	values := func(p map[string]any, count any, state string) {
		t.Helper()
		if p["playable_count"] != count || p["playable_state"] != state {
			t.Errorf("%v and %s wanted: %v", count, state, p)
		}
	}
	lock("pg_advisory_lock")
	s.must(200, "POST", "/playlists/"+list+"/items", admin, map[string]any{"media_ids": []string{b}})
	values(s.must(200, "GET", "/playlists/"+list, admin, nil).body, 1.0, "updating")
	values(named(s.must(200, "GET", "/playlists", admin, nil), "list"), 1.0, "updating")
	added := s.must(201, "POST", "/playlists", admin, map[string]any{"name": "new", "kind": "tracks"})
	values(added.body, nil, "updating")
	if v, ok := added.body["playable_duration_ms"]; !ok || v != nil {
		t.Errorf("new playlist: %s", added.raw)
	}
	lock("pg_advisory_unlock")
	values(s.computed(admin, "/playlists/"+list).body, 2.0, "current")
	values(s.computed(admin, "/playlists/"+added.str("id")).body, 0.0, "current")

	// A listener which fails ends Serve, and so does stopping, although the
	// values are being waited for.
	lock("pg_advisory_lock")
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = closed.Close()
	failed := make(chan error, 1)
	go func() { failed <- s.srv.Serve(context.Background(), closed) }()
	select {
	case err := <-failed:
		if err == nil {
			t.Error("no error of the closed listener")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return")
	}
	s.must(200, "POST", "/playlists/"+list+"/items", admin, map[string]any{"media_ids": []string{b}})
	s.must(200, "GET", "/playlists", admin, nil)
	time.Sleep(200 * time.Millisecond)
	s.stop()
	lock("pg_advisory_unlock")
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

// Every title names the level its plan has today.
func TestRotationLevelOfTitles(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	a, b := s.newTitle("A", "a"), s.newTitle("B", "b")
	day := func(n int) string { return time.Now().UTC().AddDate(0, 0, n).Format(time.DateOnly) }
	// plan gives a title one level for days, from the day start days from now.
	plan := func(id string, start, days int, level string) {
		s.must(200, "PUT", "/media/"+id+"/rotation", admin, map[string]any{
			"start_date": day(start), "segments": []map[string]any{{"days": days, "level": level}},
		})
	}
	expect := func(when, wantA, wantB string) {
		t.Helper()
		got := map[string]any{}
		for _, item := range s.must(200, "GET", "/media", admin, nil).items() {
			got[item["id"].(string)] = item["rotation_level"]
		}
		for id, want := range map[string]string{a: wantA, b: wantB} {
			one := s.must(200, "GET", "/media/"+id, admin, nil).str("rotation_level")
			today := s.must(200, "GET", "/media/"+id+"/rotation", admin, nil).str("level")
			if got[id] != want || one != want || today != want {
				t.Errorf("%s: list %v, title %s, plan %s; want %s", when, got[id], one, today, want)
			}
		}
	}

	expect("without a plan", "low", "low")
	plan(a, 1, 1, "high")    // from tomorrow
	plan(b, -3, 3, "medium") // until yesterday
	expect("around today", "low", "low")
	plan(a, -1, 3, "medium")
	plan(b, 0, 1, "high")
	expect("today", "medium", "high")

	_, item := s.newPlaylist(admin, "list", nil, b)
	list := s.must(200, "GET", "/playlists", admin, nil).items()
	for _, p := range list {
		if p["name"] != "list" {
			continue
		}
		entries := s.must(200, "GET", "/playlists/"+p["id"].(string), admin, nil).body["items"].([]any)
		media := entries[0].(map[string]any)["media"].(map[string]any)
		if entries[0].(map[string]any)["id"] != item || media["rotation_level"] != "high" {
			t.Errorf("entry of a playlist: %v", entries[0])
		}
	}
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

func TestActions(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	stream := s.newStream(admin, "one").str("id")
	path := "/streams/" + stream
	a := s.newTitle("A", "a")

	// Nothing but the schedule decides what plays: there is no queue.
	s.must(404, "GET", path+"/autodj/queue", admin, nil)
	s.must(404, "POST", path+"/autodj/queue", admin, map[string]any{"media_id": a})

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
