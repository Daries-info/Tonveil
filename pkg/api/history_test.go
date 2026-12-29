package api

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
)

func TestHistoryMediaTypes(t *testing.T) {
	s := startServer(t)
	admin := s.admin()
	stream := s.newStream(admin, "one").str("id")
	started := time.Now().Add(-time.Hour)
	for i, kind := range []string{storage.TypeMusic, storage.TypeJingle, storage.TypeAd, storage.TypeOther, ""} {
		e := storage.LogEntry{
			StreamID: uuid.MustParse(stream), Source: storage.SourceAutoDJ, Title: kind, MediaType: &kind,
			StartedAt: started.Add(time.Duration(i) * time.Minute),
		}
		if kind == "" {
			e.Source, e.Title, e.MediaType = storage.SourceDJ, "live", nil
		}
		if _, err := s.store.AddLog(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}

	path := "/streams/" + stream + "/history"
	// Newest first; an entry without a type is null.
	types := func(query string) (list []any) {
		for _, item := range s.must(200, "GET", path+query, admin, nil).items() {
			list = append(list, item["media_type"])
		}
		return list
	}
	for query, want := range map[string][]any{
		"":                                      {nil, "other", "ad", "jingle", "music"},
		"?exclude_media_type=jingle":            {nil, "other", "ad", "music"},
		"?exclude_media_type=jingle,ad":         {nil, "other", "music"},
		"?exclude_media_type=jingle,ad&limit=2": {nil, "other"},
		"?exclude_media_type=music,jingle,ad,other": {nil},
	} {
		if got := types(query); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", query, got, want)
		}
	}
	for _, query := range []string{"?exclude_media_type=song", "?exclude_media_type="} {
		s.must(400, "GET", path+query, admin, nil)
	}
}
