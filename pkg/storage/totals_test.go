package storage_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/storage/storagetest"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// addTitle stores a ready title of the given length without a file.
func addTitle(t *testing.T, store *storage.Store, location uuid.UUID, ms int) storage.Media {
	t.Helper()
	m, err := store.InsertMedia(t.Context(), storage.Media{
		LocationID: location, Path: uuid.NewString() + ".mp3", ModifiedAt: time.Now(),
		Checksum: []byte(uuid.NewString()), Type: storage.TypeMusic, State: storage.StateReady, Format: "mp3",
		DurationMS: ms,
	})
	check(t, err)
	return m
}

// total reads what is stored for one playlist.
func total(t *testing.T, store *storage.Store, list uuid.UUID) storage.PlaylistTotal {
	t.Helper()
	totals, err := store.PlaylistTotals(t.Context(), []uuid.UUID{list})
	check(t, err)
	return totals[list]
}

// stored compares what is read without computing anything.
func stored(t *testing.T, store *storage.Store, step string, list uuid.UUID, want storage.PlaylistTotal) {
	t.Helper()
	if got := total(t, store, list); got != want {
		t.Errorf("%s: %+v, want %+v", step, got, want)
	}
}

// current and outdated are the values of a computed playlist.
func current(count int, ms int64) storage.PlaylistTotal {
	return storage.PlaylistTotal{Count: count, DurationMS: ms, Computed: true, Current: true}
}

func outdated(count int, ms int64) storage.PlaylistTotal {
	return storage.PlaylistTotal{Count: count, DurationMS: ms, Computed: true}
}

// expect computes what is outdated and compares one playlist.
func expect(t *testing.T, store *storage.Store, step string, list uuid.UUID, count int, ms int64) {
	t.Helper()
	check(t, store.RefreshTotals(t.Context()))
	stored(t, store, step, list, current(count, ms))
}

// The stored values follow every way of changing what a playlist can play.
func TestPlaylistTotals(t *testing.T) {
	store, _ := storagetest.New(t)
	ctx := t.Context()
	location, err := store.CreateLocation(ctx, storage.Location{ID: uuid.New(), Name: "a", Path: "a"})
	check(t, err)
	a, b := addTitle(t, store, location.ID, 1000), addTitle(t, store, location.ID, 20000)
	rock, err := store.CreateCategory(ctx, "Rock")
	check(t, err)
	pop, err := store.CreateCategory(ctx, "Pop")
	check(t, err)
	both, err := store.CreatePlaylist(ctx, storage.Playlist{Name: "both", Kind: storage.KindCategories, Shuffle: true})
	check(t, err)
	list, err := store.CreatePlaylist(ctx, storage.Playlist{Name: "list", Kind: storage.KindTracks})
	check(t, err)
	expect(t, store, "empty categories", both.ID, 0, 0)
	expect(t, store, "empty list", list.ID, 0, 0)

	check(t, store.SetPlaylistCategories(ctx, both.ID, []uuid.UUID{rock.ID, pop.ID}))
	check(t, store.AddToCategory(ctx, rock.ID, []uuid.UUID{a.ID, b.ID}))
	expect(t, store, "assigned", both.ID, 2, 21000)
	check(t, store.AddToCategory(ctx, pop.ID, []uuid.UUID{a.ID}))
	expect(t, store, "in two categories", both.ID, 2, 21000)
	check(t, store.RemoveFromCategory(ctx, rock.ID, []uuid.UUID{b.ID}))
	expect(t, store, "unassigned", both.ID, 1, 1000)
	check(t, store.SetMediaCategories(ctx, b.ID, []uuid.UUID{pop.ID}))
	expect(t, store, "categories of the title", both.ID, 2, 21000)
	check(t, store.DeleteCategory(ctx, pop.ID))
	expect(t, store, "category deleted", both.ID, 1, 1000)
	check(t, store.SetPlaylistCategories(ctx, both.ID, nil))
	expect(t, store, "playlist categories", both.ID, 0, 0)
	check(t, store.SetPlaylistCategories(ctx, both.ID, []uuid.UUID{rock.ID}))

	check(t, store.InsertItems(ctx, list.ID, []uuid.UUID{a.ID, b.ID, a.ID}, -1))
	expect(t, store, "entries", list.ID, 3, 22000)
	items, err := store.PlaylistItems(ctx, list.ID)
	check(t, err)
	check(t, store.DeleteItem(ctx, list.ID, items[1].ID))
	expect(t, store, "entry removed", list.ID, 2, 2000)
	check(t, store.ReplaceItems(ctx, list.ID, []uuid.UUID{a.ID, b.ID}))
	expect(t, store, "replaced", list.ID, 2, 21000)
	expect(t, store, "still stored", both.ID, 1, 1000)

	a.DurationMS = 3000
	check(t, store.UpdateMedia(ctx, a))
	expect(t, store, "length, list", list.ID, 2, 23000)
	expect(t, store, "length, categories", both.ID, 1, 3000)
	a.State = storage.StateMissing
	check(t, store.UpdateMedia(ctx, a))
	expect(t, store, "not ready, list", list.ID, 1, 20000)
	expect(t, store, "not ready, categories", both.ID, 0, 0)
	a.State = storage.StatePending
	check(t, store.UpdateMedia(ctx, a))
	state, err := store.SaveAnalysis(ctx, storage.Media{ID: a.ID, Checksum: a.Checksum, State: storage.StateReady,
		DurationMS: 4000})
	check(t, err)
	if state == "" {
		t.Fatal("the analysis was not stored")
	}
	// Music without an artist is not played.
	expect(t, store, "analysed without artist", both.ID, 0, 0)
	a.State, a.Artist, a.DurationMS = storage.StateReady, "x", 4000
	check(t, store.UpdateMedia(ctx, a))
	expect(t, store, "ready again", both.ID, 1, 4000)

	check(t, store.Withdraw(ctx, a.ID))
	expect(t, store, "withdrawn", list.ID, 1, 20000)
	check(t, store.DeleteMedia(ctx, a.ID))
	expect(t, store, "title deleted", both.ID, 0, 0)
	check(t, store.AddToCategory(ctx, rock.ID, []uuid.UUID{b.ID}))
	expect(t, store, "before the location goes", both.ID, 1, 20000)
	check(t, store.DeleteLocation(ctx, location.ID))
	expect(t, store, "location removed, categories", both.ID, 0, 0)
	expect(t, store, "location removed, list", list.ID, 0, 0)

	check(t, store.DeletePlaylist(ctx, list.ID))
	totals, err := store.PlaylistTotals(ctx, []uuid.UUID{list.ID})
	check(t, err)
	if got := totals[list.ID]; got.Current {
		t.Errorf("deleted playlist before computing: %+v", got)
	}
	check(t, store.RefreshTotals(ctx))
	stored(t, store, "deleted playlist", list.ID, storage.PlaylistTotal{})
	check(t, store.InTx(ctx, func(q storage.Queries) error { return storage.ComputeTotal(q, ctx, list.ID) }))
	stored(t, store, "computing a deleted playlist", list.ID, storage.PlaylistTotal{})
}

// Reading tells which values are outdated and never computes them.
func TestPlaylistTotalsWhileOutdated(t *testing.T) {
	store, _ := storagetest.New(t)
	ctx := t.Context()
	location, err := store.CreateLocation(ctx, storage.Location{ID: uuid.New(), Name: "a", Path: "a"})
	check(t, err)
	a := addTitle(t, store, location.ID, 1000)
	rock, err := store.CreateCategory(ctx, "Rock")
	check(t, err)
	both, err := store.CreatePlaylist(ctx, storage.Playlist{Name: "both", Kind: storage.KindCategories, Shuffle: true})
	check(t, err)
	list, err := store.CreatePlaylist(ctx, storage.Playlist{Name: "list", Kind: storage.KindTracks})
	check(t, err)
	stored(t, store, "never computed", both.ID, storage.PlaylistTotal{})
	check(t, store.RefreshTotals(ctx))
	stored(t, store, "empty", both.ID, current(0, 0))

	check(t, store.SetPlaylistCategories(ctx, both.ID, []uuid.UUID{rock.ID}))
	stored(t, store, "playlist changed", both.ID, outdated(0, 0))
	stored(t, store, "unaffected", list.ID, current(0, 0))
	check(t, store.RefreshTotals(ctx))
	check(t, store.AddToCategory(ctx, rock.ID, []uuid.UUID{a.ID}))
	stored(t, store, "category changed", both.ID, outdated(0, 0))
	check(t, store.RefreshTotals(ctx))
	check(t, store.InsertItems(ctx, list.ID, []uuid.UUID{a.ID}, -1))
	check(t, store.RefreshTotals(ctx))
	a.DurationMS = 2000
	check(t, store.UpdateMedia(ctx, a))
	stored(t, store, "title changed, categories", both.ID, outdated(1, 1000))
	stored(t, store, "title changed, list", list.ID, outdated(1, 1000))

	// A change between resolving and computing is still noted afterwards.
	check(t, store.InTx(ctx, func(q storage.Queries) error { return storage.ResolveChanges(q, ctx) }))
	stored(t, store, "resolved", both.ID, outdated(1, 1000))
	a.DurationMS = 3000
	check(t, store.UpdateMedia(ctx, a))
	check(t, store.InTx(ctx, func(q storage.Queries) error { return storage.ComputeTotal(q, ctx, both.ID) }))
	stored(t, store, "changed meanwhile", both.ID, outdated(1, 3000))
	expect(t, store, "next round", both.ID, 1, 3000)
	stored(t, store, "next round, list", list.ID, current(1, 3000))

	// With too many noted changes even an unaffected playlist is outdated.
	limit := *storage.BacklogLimit
	t.Cleanup(func() { *storage.BacklogLimit = limit })
	*storage.BacklogLimit = 1
	check(t, store.SetPlaylistCategories(ctx, both.ID, nil))
	stored(t, store, "one noted change", list.ID, current(1, 3000))
	check(t, store.SetPlaylistCategories(ctx, both.ID, []uuid.UUID{rock.ID}))
	stored(t, store, "backlog", list.ID, outdated(1, 3000))
	expect(t, store, "backlog resolved", list.ID, 1, 3000)
}

// A change which is not committed yet must not get lost, although what the
// playlist holds changes and is read meanwhile.
func TestPlaylistTotalsOfParallelChanges(t *testing.T) {
	store, _ := storagetest.New(t)
	ctx := t.Context()
	location, err := store.CreateLocation(ctx, storage.Location{ID: uuid.New(), Name: "a", Path: "a"})
	check(t, err)
	a := addTitle(t, store, location.ID, 1000)
	rock, err := store.CreateCategory(ctx, "Rock")
	check(t, err)
	list, err := store.CreatePlaylist(ctx, storage.Playlist{Name: "p", Kind: storage.KindCategories, Shuffle: true})
	check(t, err)

	check(t, store.InTx(ctx, func(q storage.Queries) error {
		check(t, q.AddToCategory(ctx, rock.ID, []uuid.UUID{a.ID}))
		check(t, store.SetPlaylistCategories(ctx, list.ID, []uuid.UUID{rock.ID}))
		expect(t, store, "assignment open", list.ID, 0, 0)
		return nil
	}))
	stored(t, store, "assignment committed", list.ID, outdated(0, 0))
	expect(t, store, "assignment computed", list.ID, 1, 1000)

	check(t, store.SetPlaylistCategories(ctx, list.ID, nil))
	a.State, a.Artist = storage.StatePending, "x"
	check(t, store.UpdateMedia(ctx, a))
	check(t, store.InTx(ctx, func(q storage.Queries) error {
		_, err := q.SaveAnalysis(ctx, storage.Media{ID: a.ID, Checksum: a.Checksum, State: storage.StateReady,
			DurationMS: 2000})
		check(t, err)
		check(t, store.SetPlaylistCategories(ctx, list.ID, []uuid.UUID{rock.ID}))
		expect(t, store, "analysis open", list.ID, 0, 0)
		return nil
	}))
	stored(t, store, "analysis committed", list.ID, outdated(0, 0))
	expect(t, store, "analysis computed", list.ID, 1, 2000)
}
