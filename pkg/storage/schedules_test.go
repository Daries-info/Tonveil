package storage_test

import (
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/storage/storagetest"
)

func newStream(t *testing.T, store *storage.Store) storage.Stream {
	t.Helper()
	var st storage.Stream
	err := store.InTx(t.Context(), func(q storage.Queries) error {
		var err error
		st, err = q.CreateStream(t.Context(), storage.Stream{
			Name: "radio", Timezone: "UTC", DJBufferMS: 500, DefaultBitrate: 128,
		}, storage.PortRequest{RangeMin: 8000, RangeMax: 8100, Free: func(int) bool { return true }})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// A category deleted between the check and the assignment is not found; an
// unknown title stays an invalid value.
func TestAssignToMissingCategory(t *testing.T) {
	store, _ := storagetest.New(t)
	ctx := t.Context()
	location, err := store.CreateLocation(ctx, storage.Location{ID: uuid.New(), Name: "a", Path: "a"})
	if err != nil {
		t.Fatal(err)
	}
	title, err := store.InsertMedia(ctx, storage.Media{
		LocationID: location.ID, Path: "a.mp3", ModifiedAt: time.Now(), Checksum: []byte("a"),
		Type: storage.TypeMusic, State: storage.StateReady, Format: "mp3",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddToCategory(ctx, uuid.New(), []uuid.UUID{title.ID}); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("unknown category: %v", err)
	}
	category, err := store.CreateCategory(ctx, "Rock")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddToCategory(ctx, category.ID, []uuid.UUID{uuid.New()}); !errors.Is(err, storage.ErrInvalid) {
		t.Errorf("unknown title: %v", err)
	}
}

// A schedule and an insert hold their playlist, but not against the deletion of
// their own stream.
func TestSchedulesAndInserts(t *testing.T) {
	store, _ := storagetest.New(t)
	ctx := t.Context()
	st := newStream(t, store)
	list, err := store.CreatePlaylist(ctx, storage.Playlist{Name: "own", Kind: storage.KindTracks, StreamID: &st.ID})
	if err != nil {
		t.Fatal(err)
	}
	schedule, err := store.CreateSchedule(ctx, storage.Schedule{
		StreamID: st.ID, Name: "monday", PlaylistID: list.ID, Priority: 50, Enabled: true,
		TimeWindow: storage.TimeWindow{Weekdays: []int{1, 5}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(schedule.Weekdays, []int{1, 5}) || schedule.StartMinute != nil || schedule.FromDate != nil {
		t.Errorf("%+v", schedule)
	}
	every := 3
	insert, err := store.CreateInsert(ctx, storage.Insert{
		StreamID: st.ID, Name: "jingle", PlaylistID: list.ID, Enabled: true, Count: 1, EverySongs: &every,
	})
	if err != nil {
		t.Fatal(err)
	}
	insert.EverySongs, insert.AtMinutes = nil, []int{0, 30}
	if err := store.UpdateInsert(ctx, insert); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetInsert(ctx, st.ID, insert.ID); err != nil || !slices.Equal(got.AtMinutes, []int{0, 30}) {
		t.Errorf("%+v %v", got, err)
	}
	insert.AtMinutes = []int{60}
	if err := store.UpdateInsert(ctx, insert); err == nil {
		t.Error("minute 60 was accepted")
	}

	users, err := store.StreamsUsingPlaylist(ctx, list.ID)
	if err != nil || !slices.Equal(users, []uuid.UUID{st.ID}) {
		t.Errorf("users %v %v", users, err)
	}
	if err := store.DeletePlaylist(ctx, list.ID); err == nil {
		t.Error("a playlist in use was deleted")
	}
	if err := store.DeleteStream(ctx, st.ID); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationsGoBackAndForth(t *testing.T) {
	store, cfg := storagetest.New(t)
	ctx := t.Context()
	st := newStream(t, store)
	standard, err := store.DefaultPlaylist(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st.BasePlaylistID = &standard
	err = store.InTx(ctx, func(q storage.Queries) error {
		_, err := q.UpdateStream(ctx, st, st, storage.PortRequest{})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateSchedule(ctx, storage.Schedule{StreamID: st.ID, Name: "s", PlaylistID: standard}); err != nil {
		t.Fatal(err)
	}

	pool, err := pgxpool.New(ctx, cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
}

// The upgrade of an install of the version before: its own category "default"
// becomes the default one, its music moves in and the queue is gone.
func TestUpgradeWithData(t *testing.T) {
	store, cfg := storagetest.New(t)
	ctx := t.Context()
	st := newStream(t, store)
	pool, err := pgxpool.New(ctx, cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 3); err != nil {
		t.Fatal(err)
	}
	location := uuid.New()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("DELETE FROM categories")
	exec("INSERT INTO categories (name) VALUES ('default')")
	exec("INSERT INTO storage_locations (id, name, path) VALUES ($1, 'music', 'music')", location)
	for _, kind := range []string{"music", "jingle"} {
		exec(`INSERT INTO media (location_id, path, size, modified_at, checksum, type, state, title, format)
			VALUES ($1, $2, 1, now(), $3, $2, 'ready', $2, 'mp3')`, location, kind, []byte(kind))
	}
	exec(`INSERT INTO play_log (stream_id, source, title, started_at) VALUES ($1, 'queue', 'asked for', now())`, st.ID)
	exec(`INSERT INTO autodj_queue (stream_id, media_id, rank) SELECT $1, id, 1 FROM media LIMIT 1`, st.ID)

	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var got string
	err = pool.QueryRow(ctx, `SELECT concat_ws(' ',
		(SELECT string_agg(name || ':' || is_default, ',') FROM categories),
		(SELECT string_agg(m.title, ',') FROM media_categories c JOIN media m ON m.id = c.media_id),
		(SELECT string_agg(source, ',') FROM play_log),
		(SELECT count(*) FROM playlists WHERE is_default),
		to_regclass('autodj_queue') IS NULL)`).Scan(&got)
	if err != nil {
		t.Fatal(err)
	}
	if want := "default:true music autodj 1 t"; got != want {
		t.Errorf("after the upgrade: %q, want %q", got, want)
	}
}

// The history of an older install gets the type its titles have now; entries
// of DJs and of titles that are gone stay without one.
func TestUpgradeHistoryMediaType(t *testing.T) {
	store, cfg := storagetest.New(t)
	ctx := t.Context()
	st := newStream(t, store)
	pool, err := pgxpool.New(ctx, cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 7); err != nil {
		t.Fatal(err)
	}
	location, jingle := uuid.New(), uuid.New()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO storage_locations (id, name, path) VALUES ($1, 'music', 'music')", location)
	exec(`INSERT INTO media (id, location_id, path, size, modified_at, checksum, type, state, title, format)
		VALUES ($1, $2, 'j', 1, now(), 'j', 'jingle', 'ready', 'j', 'mp3')`, jingle, location)
	for _, id := range []any{jingle, uuid.New(), nil} {
		exec(`INSERT INTO play_log (stream_id, media_id, source, title, started_at)
			VALUES ($1, $2, 'autodj', 't', now())`, st.ID, id)
	}

	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var got string
	err = pool.QueryRow(ctx, "SELECT string_agg(coalesce(media_type, '-'), ' ' ORDER BY id) FROM play_log").Scan(&got)
	if err != nil {
		t.Fatal(err)
	}
	if want := "jingle - -"; got != want {
		t.Errorf("after the upgrade: %q, want %q", got, want)
	}
}
