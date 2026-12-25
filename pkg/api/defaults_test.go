package api

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

// named returns the entry of a list with the given name.
func named(r response, name string) map[string]any {
	for _, item := range r.items() {
		if item["name"] == name {
			return item
		}
	}
	return nil
}

func TestDefaultCategoryAndPlaylist(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	category := named(s.must(200, "GET", "/categories", admin, nil), "Default")
	playlist := named(s.must(200, "GET", "/playlists", admin, nil), "Default")
	if category == nil || playlist == nil || category["is_default"] != true || playlist["is_default"] != true ||
		playlist["kind"] != "categories" || playlist["shuffle"] != true || playlist["stream_id"] != nil {
		t.Fatalf("defaults: %v %v", category, playlist)
	}
	categoryID, playlistID := category["id"].(string), playlist["id"].(string)
	path := "/playlists/" + playlistID

	s.must(409, "DELETE", "/categories/"+categoryID, admin, nil)
	s.must(409, "DELETE", path, admin, nil)
	stream := s.newStream(admin, "one").str("id")
	s.must(409, "PATCH", path, admin, map[string]any{"stream_id": stream})
	other := s.must(201, "POST", "/categories", admin, map[string]any{"name": "Rock"}).str("id")
	s.must(409, "PATCH", path, admin, map[string]any{"category_ids": []string{other}})
	s.must(409, "PATCH", path, admin, map[string]any{"category_ids": []string{}})
	s.must(400, "PATCH", path, admin, map[string]any{"shuffle": false})
	s.must(200, "PATCH", path, admin, map[string]any{"category_ids": []string{categoryID, other}, "name": "Base"})
	s.must(200, "PATCH", path, admin, map[string]any{"stream_id": nil})
	s.must(200, "PATCH", "/categories/"+categoryID, admin, map[string]any{"name": "All music"})

	// A change of the type moves a title in and out, unless the request says
	// which categories it has.
	title := "/media/" + s.newTitle("A", "a")
	in := func(r response) bool {
		return slices.ContainsFunc(r.body["category_ids"].([]any), func(v any) bool { return v == categoryID })
	}
	if in(s.must(200, "PATCH", title, admin, map[string]any{"type": "jingle"})) {
		t.Error("a jingle got into the default category")
	}
	if !in(s.must(200, "PATCH", title, admin, map[string]any{"type": "music"})) {
		t.Error("music did not get back into the default category")
	}
	if in(s.must(200, "PATCH", title, admin, map[string]any{"category_ids": []string{}})) {
		t.Error("the title cannot be taken out")
	}
	if in(s.must(200, "PATCH", title, admin, map[string]any{"genre": "Pop"})) {
		t.Error("an unrelated change put the title back")
	}
	s.must(200, "PATCH", title, admin, map[string]any{"type": "jingle", "category_ids": []string{categoryID}})
	s.must(400, "PATCH", title, admin, map[string]any{"category_ids": []string{uuid.NewString()}})
}
