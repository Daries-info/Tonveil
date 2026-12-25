package library

import (
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
)

// New music is always in the default category, other titles only if somebody
// puts them there.
func TestNewTitlesAndTheDefaultCategory(t *testing.T) {
	f := newImportFixture(t)
	ctx := t.Context()
	standard, err := f.store.DefaultCategory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	uploaded := f.mustUpload("Band - Up.mp3", sound(t, ".mp3", 0, 1, 0, 601))
	if !slices.Equal(uploaded.CategoryIDs, []uuid.UUID{standard}) {
		t.Errorf("upload: %v", uploaded.CategoryIDs)
	}

	rock, err := f.store.CreateCategory(ctx, "Rock")
	if err != nil {
		t.Fatal(err)
	}
	f.folder.CategoryIDs = []uuid.UUID{rock.ID}
	if f.folder, err = f.store.UpdateImportFolder(ctx, f.folder); err != nil {
		t.Fatal(err)
	}
	f.put("in/Band - Imported.mp3", sound(t, ".mp3", 0, 1, 0, 602))
	f.run()
	f.folder.Type = storage.TypeJingle
	f.folder.CategoryIDs = nil
	if f.folder, err = f.store.UpdateImportFolder(ctx, f.folder); err != nil {
		t.Fatal(err)
	}
	f.put("in/Station - Jingle.mp3", sound(t, ".mp3", 0, 1, 0, 603))
	f.run()

	for _, m := range f.titles() {
		want := []uuid.UUID{standard}
		switch m.Title {
		case "Imported":
			want = []uuid.UUID{standard, rock.ID}
		case "Jingle":
			want = []uuid.UUID{}
		}
		got := slices.Clone(m.CategoryIDs)
		order := func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) }
		slices.SortFunc(got, order)
		slices.SortFunc(want, order)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", m.Title, got, want)
		}
	}
	if n := len(f.titles()); n != 3 {
		t.Errorf("%d titles", n)
	}
}
