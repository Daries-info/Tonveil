package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Daries-info/Tonveil/pkg/library"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/storage/storagetest"
	"github.com/Daries-info/Tonveil/pkg/utils"
)

const passphrase = "correct horse battery"

type fixture struct {
	t          *testing.T
	store      *storage.Store
	cfg        utils.Config
	lib        *library.Library
	service    *Service
	media, dir string
	location   storage.Location
	clock      time.Time
	emergency  string
	settings   Settings
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store, cfg := storagetest.New(t)
	return fixtureOn(t, store, cfg)
}

func fixtureOn(t *testing.T, store *storage.Store, cfg utils.Config) *fixture {
	t.Helper()
	f := &fixture{t: t, store: store, cfg: cfg, media: t.TempDir(), dir: t.TempDir(),
		clock: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), settings: Defaults()}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	f.lib = library.New(library.Options{Store: store, MediaDir: f.media, CacheDir: t.TempDir(), Logger: quiet})
	t.Cleanup(f.lib.Close)
	f.service = New(Options{Store: store, Database: cfg, Library: f.lib, Dir: f.dir, MediaDir: f.media,
		Logger: quiet, WorkFactor: 10})
	t.Cleanup(f.service.Close)
	f.service.now = func() time.Time { return f.clock }

	f.location = f.addLocation("music")
	return f
}

func (f *fixture) addLocation(dir string) storage.Location {
	f.t.Helper()
	ctx := f.t.Context()
	if err := os.MkdirAll(filepath.Join(f.media, dir), 0o755); err != nil {
		f.t.Fatal(err)
	}
	locations, err := f.store.ListLocations(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	l, err := f.lib.PrepareLocation(ctx, storage.Location{ID: uuid.New(), Name: dir, Path: dir}, locations, nil, true)
	if err != nil {
		f.t.Fatal(err)
	}
	if l, err = f.store.CreateLocation(ctx, l); err != nil {
		f.t.Fatal(err)
	}
	return l
}

// title writes a file and its entry.
func (f *fixture) title(name, content, kind string) storage.Media {
	f.t.Helper()
	id := uuid.New()
	file := filepath.Join(f.media, "music", id.String()+".mp3")
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(file, old, old); err != nil {
		f.t.Fatal(err)
	}
	sum, audio := sha256.Sum256([]byte(content)), sha256.Sum256([]byte("audio "+content))
	m, err := f.store.InsertMedia(f.t.Context(), storage.Media{
		ID: id, LocationID: f.location.ID, Path: id.String() + ".mp3", Size: int64(len(content)), ModifiedAt: old,
		Checksum: sum[:], AudioHash: audio[:], Type: kind, State: storage.StateReady, Title: name, Artist: "a",
		Format: "mp3", DurationMS: 1000,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return m
}

func (f *fixture) path(m storage.Media) string { return filepath.Join(f.media, "music", m.Path) }

func (f *fixture) configure(change ...func(*Change)) error {
	c := Change{Settings: f.settings}
	b, found, err := f.store.GetBackup(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	if f.settings.Encrypted && (!found || b.PublicKey == "") {
		c.Passphrase = passphrase
	}
	for _, fn := range change {
		fn(&c)
	}
	emergency, err := f.service.Configure(f.t.Context(), c, func(storage.Queries, Settings) error { return nil })
	if emergency != "" {
		f.emergency = emergency
	}
	return err
}

func (f *fixture) must(change ...func(*Change)) {
	f.t.Helper()
	if err := f.configure(change...); err != nil {
		f.t.Fatal(err)
	}
}

// run makes a backup a minute after the last one.
func (f *fixture) run() (string, []string) {
	f.t.Helper()
	f.clock = f.clock.Add(time.Minute)
	name, warnings, err := f.service.once(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	return name, warnings
}

func (f *fixture) fails(code Code) {
	f.t.Helper()
	f.clock = f.clock.Add(time.Minute)
	_, _, err := f.service.once(f.t.Context())
	refused(f.t, err, code)
}

func refused(t *testing.T, err error, code Code) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code {
		t.Errorf("got %v, want a refusal %q", err, code)
	}
}

// onTarget lists all files of the target, sorted.
func (f *fixture) onTarget(prefix string) []string {
	f.t.Helper()
	var names []string
	root := filepath.Join(f.dir, baseDir)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(root, p)
		if strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	slices.Sort(names)
	return names
}

func (f *fixture) target(name string) string { return filepath.Join(f.dir, baseDir, name) }

func (f *fixture) options(change ...func(*RestoreOptions)) (RestoreOptions, *bytes.Buffer) {
	out := &bytes.Buffer{}
	o := RestoreOptions{
		Database: f.cfg, MediaDir: f.media, BackupDir: f.dir, Out: out, Lang: "en",
		Passphrase: func() (string, error) { return passphrase, nil },
		Confirm:    func(string) bool { return true },
	}
	for _, fn := range change {
		fn(&o)
	}
	return o, out
}

func TestRunCopiesOnlyWhatIsNew(t *testing.T) {
	f := newFixture(t)
	a := f.title("a", "content a", storage.TypeMusic)
	f.title("j", "content jingle", storage.TypeJingle)
	f.settings.Contents.MediaTypes = []string{storage.TypeMusic}
	f.must()
	if !strings.HasPrefix(f.emergency, "AGE-SECRET-KEY-1") {
		t.Fatalf("emergency key: %q", f.emergency)
	}

	first, warnings := f.run()
	if len(warnings) != 0 {
		t.Fatal(warnings)
	}
	objects := f.onTarget("media/")
	if len(objects) != 1 || !strings.Contains(objects[0], a.ID.String()) || !strings.HasSuffix(objects[0], ".mp3.age") {
		t.Fatalf("objects: %v", objects)
	}
	for _, name := range f.onTarget("") {
		data, err := os.ReadFile(f.target(name))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("content a")) || bytes.Contains(data, []byte(passphrase)) {
			t.Errorf("%s holds something in clear", name)
		}
	}
	before, err := os.Stat(f.target(objects[0]))
	if err != nil {
		t.Fatal(err)
	}

	f.title("b", "content b", storage.TypeMusic)
	second, _ := f.run()
	after, err := os.Stat(f.target(objects[0]))
	if err != nil || !os.SameFile(before, after) {
		t.Error("copied again")
	}
	if len(f.onTarget("media/")) != 2 || first == second || len(f.onTarget("snapshots/")) != 6 {
		t.Errorf("target: %v", f.onTarget(""))
	}
}

func TestOldSnapshotsAreRemoved(t *testing.T) {
	f := newFixture(t)
	a := f.title("a", "content a", storage.TypeMusic)
	f.title("b", "content b", storage.TypeMusic)
	f.settings.Keep = 2
	f.must()
	f.run()
	if err := f.store.DeleteMedia(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	f.run()
	if len(f.onTarget("media/")) != 2 {
		t.Error("removed although the first snapshot needs it")
	}
	f.run()
	if names, _ := snapshotNames(f); len(names) != 2 || len(f.onTarget("media/")) != 1 {
		t.Errorf("after three runs: %v %v", names, f.onTarget("media/"))
	}

	// A damaged list: nothing is removed, the run says so.
	names, _ := snapshotNames(f)
	list := f.target(path.Join(snapshotsDir, names[0], listName))
	data, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(list, data[:len(data)-20], 0o600); err != nil {
		t.Fatal(err)
	}
	f.title("c", "content c", storage.TypeMusic)
	_, warnings := f.run()
	if after, _ := snapshotNames(f); len(warnings) != 1 || len(after) != 3 || len(f.onTarget("media/")) != 2 {
		t.Errorf("damaged list: %v, %v", warnings, after)
	}
}

func snapshotNames(f *fixture) ([]string, error) {
	t, err := openFolder(f.dir, "", false)
	if err != nil {
		return nil, err
	}
	defer t.Close()
	return snapshots(t)
}

// A share that is away for longer than the retention keeps its copies.
func TestUnreachableFilesKeepTheirCopies(t *testing.T) {
	f := newFixture(t)
	f.title("a", "content a", storage.TypeMusic)
	gone := f.title("b", "content b", storage.TypeMusic)
	f.settings.Keep = 2
	f.must()
	f.run()
	if err := os.Rename(filepath.Join(f.media, "music"), filepath.Join(f.media, "away")); err != nil {
		t.Fatal(err)
	}
	// The check has noticed meanwhile.
	gone.State = storage.StateMissing
	if err := f.store.UpdateMedia(t.Context(), gone); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, warnings := f.run(); len(warnings) != 0 {
			t.Errorf("warnings although there is a copy: %v", warnings)
		}
	}
	if len(f.onTarget("media/")) != 2 {
		t.Errorf("objects: %v", f.onTarget("media/"))
	}
}

func TestTargetHasToBeOurs(t *testing.T) {
	f := newFixture(t)
	f.must()
	f.run()

	// Not mounted: the marker is missing.
	marker, hidden := f.target(markerName), f.target("hidden")
	if err := os.Rename(marker, hidden); err != nil {
		t.Fatal(err)
	}
	f.fails(CodeUnavailable)
	if err := os.WriteFile(marker, []byte(`{"format":1,"installation_id":"`+uuid.NewString()+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f.fails(CodeConflict)

	f.must(func(c *Change) { c.Adopt = true })
	f.run()
}

func TestTargetApartFromMusic(t *testing.T) {
	f := newFixture(t)
	// The backup directory is the media directory.
	f.service.o.Dir = f.media
	for _, target := range []string{"", "music", "music/sub"} {
		f.settings.Target.Path = target
		refused(t, f.configure(), CodeConflict)
	}
	f.settings.Target.Path = "safe"
	f.must()
}

func TestChangedByHand(t *testing.T) {
	f := newFixture(t)
	a := f.title("a", "content a", storage.TypeMusic)
	f.must()
	if err := os.WriteFile(f.path(a), []byte("tags edited by hand"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, warnings := f.run()
	objects := f.onTarget("media/")
	if len(warnings) != 1 || len(objects) != 1 {
		t.Fatalf("%v %v", warnings, objects)
	}
	before, _ := os.Stat(f.target(objects[0]))
	f.run()
	after, _ := os.Stat(f.target(objects[0]))
	if !os.SameFile(before, after) || len(f.onTarget("media/")) != 1 {
		t.Error("copied again")
	}
}

// meanwhile does something when the first file is read, as users do during a
// run.
type meanwhile struct {
	inner Source
	do    *func()
}

func (s meanwhile) Source(ctx context.Context, m storage.Media) (io.ReadCloser, fs.FileInfo, error) {
	if do := *s.do; do != nil {
		*s.do = nil
		do()
	}
	return s.inner.Source(ctx, m)
}

func TestTitleChangedDuringRun(t *testing.T) {
	f := newFixture(t)
	a := f.title("a", "content a", storage.TypeMusic)
	f.must()
	var added storage.Media
	do := func() { added = f.title("new", "added during the run", storage.TypeMusic) }
	f.service.o.Library = meanwhile{f.lib, &do}
	if _, warnings := f.run(); len(warnings) != 0 {
		t.Fatal(warnings)
	}
	objects := f.onTarget("media/")
	if len(objects) != 2 || !strings.Contains(strings.Join(objects, " "), added.ID.String()) ||
		!strings.Contains(strings.Join(objects, " "), a.ID.String()) {
		t.Errorf("objects: %v", objects)
	}
}

func TestPassphrase(t *testing.T) {
	f := newFixture(t)
	f.title("a", "content a", storage.TypeMusic)
	refused(t, f.configure(func(c *Change) { c.Passphrase = "short" }), CodeInvalid)
	f.must()
	f.run()
	key := f.emergency

	change := func(pass, old, emergency string) error {
		return f.configure(func(c *Change) { c.Passphrase, c.OldPassphrase, c.EmergencyKey = pass, old, emergency })
	}
	refused(t, change("another passphrase", "", ""), CodeInvalid)
	refused(t, change("another passphrase", "wrong passphrase", ""), CodeInvalid)
	if err := change("another passphrase", passphrase, ""); err != nil {
		t.Fatal(err)
	}
	verify := func(pass, emergency string) error {
		o, _ := f.options(func(o *RestoreOptions) {
			o.Passphrase = func() (string, error) { return pass, nil }
			o.EmergencyKey = emergency
		})
		return Verify(t.Context(), o)
	}
	if err := verify("another passphrase", ""); err != nil {
		t.Errorf("new passphrase: %v", err)
	}
	refused(t, verify(passphrase, ""), CodeInvalid)
	if err := verify("", key); err != nil {
		t.Errorf("emergency key: %v", err)
	}
	if err := change("a third passphrase", "", key); err != nil {
		t.Errorf("with the emergency key: %v", err)
	}

	// Changed while the target is away; the next run brings it up to date.
	away := f.dir + "-away"
	if err := os.Rename(f.dir, away); err != nil {
		t.Fatal(err)
	}
	if err := change("a fourth passphrase", "a third passphrase", ""); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(away, f.dir); err != nil {
		t.Fatal(err)
	}
	f.run()
	if err := verify("a fourth passphrase", ""); err != nil {
		t.Errorf("after the run: %v", err)
	}

	// Damage is noticed.
	object := f.target(f.onTarget("media/")[0])
	data, err := os.ReadFile(object)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(object, data, 0o600); err != nil {
		t.Fatal(err)
	}
	refused(t, verify("a fourth passphrase", ""), CodeConflict)
}

func TestSchedule(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	at := func(month time.Month, day, hour, minute int) time.Time {
		return time.Date(2027, month, day, hour, minute, 0, 0, berlin)
	}
	daily := Schedule{Frequency: Daily, Time: "02:30", Weekday: 1, Timezone: "Europe/Berlin"}
	weekly := Schedule{Frequency: Weekly, Time: "03:00", Weekday: 1, Timezone: "Europe/Berlin"}
	for _, c := range []struct {
		s          Schedule
		now        time.Time
		last, next time.Time
	}{
		{daily, at(1, 5, 12, 0), at(1, 5, 2, 30), at(1, 6, 2, 30)},
		{daily, at(1, 5, 1, 0), at(1, 4, 2, 30), at(1, 5, 2, 30)},
		// The clocks go forward on 28 March: 02:30 does not exist that night.
		{daily, at(3, 28, 12, 0), at(3, 28, 2, 30), at(3, 29, 2, 30)},
		// 4 January 2027 is a Monday.
		{weekly, at(1, 6, 12, 0), at(1, 4, 3, 0), at(1, 11, 3, 0)},
		{weekly, at(1, 4, 2, 0), at(12, 28, 3, 0).AddDate(-1, 0, 0), at(1, 4, 3, 0)},
	} {
		last, _ := c.s.last(c.now)
		next, _ := c.s.next(c.now)
		if !last.Equal(c.last) || !next.Equal(c.next) {
			t.Errorf("%s at %s: last %s, next %s", c.s.Frequency, c.now, last, next)
		}
	}
	if _, ok := (Schedule{Frequency: Off}).last(time.Now()); ok {
		t.Error("off has no time")
	}
}

// A time the server missed is made up once.
func TestMissedTimes(t *testing.T) {
	f := newFixture(t)
	f.settings.Schedule.Frequency = Daily
	f.must()
	runs := func() int {
		t.Helper()
		if err := f.service.due(t.Context()); err != nil {
			t.Fatal(err)
		}
		for f.service.Running() {
			time.Sleep(20 * time.Millisecond)
		}
		names, err := snapshotNames(f)
		if err != nil {
			t.Fatal(err)
		}
		return len(names)
	}
	if n := runs(); n != 0 {
		t.Errorf("ran at once: %d", n)
	}
	f.clock = f.clock.Add(72 * time.Hour)
	if n := runs(); n != 1 {
		t.Errorf("after three days: %d", n)
	}
	f.clock = f.clock.Add(time.Minute)
	if n := runs(); n != 1 {
		t.Errorf("again: %d", n)
	}
	f.clock = f.clock.Add(24 * time.Hour)
	if n := runs(); n != 2 {
		t.Errorf("next day: %d", n)
	}
}

func TestRestore(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	kept := f.title("kept", "content kept", storage.TypeMusic)
	lost := f.title("lost", "content lost", storage.TypeMusic)
	other := f.title("other", "content other", storage.TypeMusic)
	jingle := f.title("jingle", "content jingle", storage.TypeJingle)
	f.settings.Contents = Contents{MediaTypes: []string{storage.TypeMusic}}
	f.settings.Schedule.Frequency = Daily
	list, err := f.store.CreatePlaylist(ctx, storage.Playlist{Name: "Morning", Kind: storage.KindTracks})
	if err != nil {
		t.Fatal(err)
	}
	f.must()
	f.run()
	before, _, err := f.store.GetBackup(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Afterwards: one file lost, one replaced by something else, one title gone.
	for _, m := range []storage.Media{lost, jingle} {
		if err := os.Remove(f.path(m)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(f.path(other), []byte("something else"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.store.DeleteMedia(ctx, kept.ID); err != nil {
		t.Fatal(err)
	}

	o, _ := f.options()
	refused(t, Restore(ctx, o), CodeConflict) // the server is connected
	f.store.Close()
	refused(t, Restore(ctx, o), CodeConflict) // not empty

	o, out := f.options(func(o *RestoreOptions) { o.Force = true })
	if err := Restore(ctx, o); err != nil {
		t.Fatal(err, out.String())
	}
	dropLater(t, f.cfg, out.String())
	store, err := storage.Open(ctx, f.cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	get := func(id uuid.UUID) storage.Media {
		t.Helper()
		m, err := store.GetMedia(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	content := func(m storage.Media) string {
		data, _ := os.ReadFile(f.path(m))
		return string(data)
	}
	if m := get(kept.ID); m.State != storage.StateReady || content(m) != "content kept" {
		t.Errorf("kept: %s %q", m.State, content(m))
	}
	if m := get(lost.ID); m.Path != lost.Path || content(m) != "content lost" || m.State != storage.StateReady {
		t.Errorf("lost: %s %q", m.Path, content(m))
	}
	// Nothing is overwritten: the restored file gets another name.
	if m := get(other.ID); m.Path == other.Path || content(m) != "content other" || content(other) != "something else" {
		t.Errorf("other: %s %q", m.Path, content(m))
	}
	if m := get(jingle.ID); m.State != storage.StateMissing {
		t.Errorf("not in the backup: %s", m.State)
	}
	if p, err := store.GetPlaylist(ctx, list.ID); err != nil || p.Name != "Morning" {
		t.Errorf("playlist: %q %v", p.Name, err)
	}
	after, _, err := store.GetBackup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := decodeSettings(after)
	if err != nil || settings.Schedule.Frequency != Off || after.InstallationID == before.InstallationID {
		t.Errorf("after restore: %s %s", settings.Schedule.Frequency, after.InstallationID)
	}
	// The run that made the snapshot must not look interrupted.
	if after.StartedAt != nil || after.FinishedAt != nil || after.Status != "" {
		t.Error("runs after restore:", after.StartedAt, after.Status)
	}
	// Statistics were left out; their secret is made again.
	if _, err := store.PseudonymKey(ctx); err != nil {
		t.Error(err)
	}
	// The target is only used again when it is taken over.
	f.service.o.Store = store
	f.store = store
	f.fails(CodeConflict)
	f.settings = settings
	f.must(func(c *Change) { c.Adopt = true })
	f.run()
}

// A restore that stops half way leaves the current database alone.
func TestRestoreStopped(t *testing.T) {
	f := newFixture(t)
	a := f.title("a", "content a", storage.TypeMusic)
	f.must()
	f.run()
	f.title("later", "content later", storage.TypeMusic)
	// The marker of the location is gone, so the restore asks.
	if err := os.Remove(filepath.Join(f.media, "music", ".tonveil-location")); err != nil {
		t.Fatal(err)
	}
	f.store.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	o, out := f.options(func(o *RestoreOptions) {
		o.Force = true
		o.Confirm = func(string) bool { cancel(); return false }
	})
	if err := Restore(ctx, o); !errors.Is(err, context.Canceled) {
		t.Fatal(err, out.String())
	}
	store, err := storage.Open(t.Context(), f.cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	list, err := store.BackupMediaList(t.Context())
	if err != nil || len(list) != 2 {
		t.Errorf("%d titles in the old database (%v), want 2 with %s", len(list), err, a.ID)
	}
}

// dropLater removes the previous database a restore keeps.
func dropLater(t *testing.T, cfg utils.Config, output string) {
	t.Helper()
	_, rest, found := strings.Cut(output, "previous database is kept as ")
	name, _, _ := strings.Cut(rest, ";")
	if !found || name == "" {
		t.Fatal("the previous database is not named:", output)
	}
	t.Cleanup(func() {
		cfg.DBName = "postgres"
		conn, err := pgx.Connect(context.Background(), cfg.DSN())
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close(context.Background()) }()
		if _, err := conn.Exec(context.Background(), "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
}

// The passphrase changed after the snapshot stays the one that works.
func TestRestoreKeepsTheNewPassphrase(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	f.title("a", "content a", storage.TypeMusic)
	f.must()
	f.run()
	f.must(func(c *Change) { c.Passphrase, c.OldPassphrase = "a newer passphrase", passphrase })
	f.store.Close()
	o, out := f.options(func(o *RestoreOptions) {
		o.Force = true
		o.Passphrase = func() (string, error) { return "a newer passphrase", nil }
	})
	if err := Restore(ctx, o); err != nil {
		t.Fatal(err, out.String())
	}
	dropLater(t, f.cfg, out.String())
	store, err := storage.Open(ctx, f.cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	f.store, f.service.o.Store = store, store
	state, err := f.service.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.settings = state.Settings
	// Without adopt the target of the original is refused, whatever changes.
	f.settings.Schedule.Frequency = Daily
	refused(t, f.configure(), CodeConflict)
	f.must(func(c *Change) { c.Adopt = true })
	f.run()
	if err := Verify(ctx, o); err != nil {
		t.Errorf("the new passphrase after a run: %v", err)
	}
}

// What an aborted run leaves is cleared by the next one.
func TestAbortedRun(t *testing.T) {
	f := newFixture(t)
	f.title("a", "content a", storage.TypeMusic)
	f.must()
	first, _ := f.run()
	objects := f.onTarget("media/")
	for _, name := range []string{
		path.Join(snapshotsDir, "20300101T000000Z", dumpName), path.Join(path.Dir(objects[0]), partPrefix+"x"),
	} {
		if err := os.MkdirAll(filepath.Dir(f.target(name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f.target(name), []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if names, _ := snapshotNames(f); len(names) != 1 || names[0] != first {
		t.Errorf("an unfinished snapshot counts: %v", names)
	}
	f.run()
	if len(f.onTarget("snapshots/20300101")) != 0 || len(f.onTarget("media/")) != 1 {
		t.Errorf("left over: %v", f.onTarget(""))
	}

	// A run that never ended is recorded as failed at the next start.
	if err := f.store.SetBackupStarted(t.Context(), f.clock.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := f.service.interrupted(t.Context()); err != nil {
		t.Fatal(err)
	}
	if state, err := f.service.State(t.Context()); err != nil || state.Status != StatusFailed {
		t.Errorf("status %q %v", state.Status, err)
	}
}

// A run that fails after it has started to write removes nothing.
func TestFailedRunKeepsTheSnapshots(t *testing.T) {
	f := newFixture(t)
	old := f.title("a", "content a", storage.TypeMusic)
	f.settings.Keep = 1
	f.must()
	first, _ := f.run()
	objects := f.onTarget("media/")

	// Gone since, so that only the old snapshot still needs its copy.
	if err := f.store.DeleteMedia(t.Context(), old.ID); err != nil {
		t.Fatal(err)
	}
	f.title("b", "content b", storage.TypeMusic)
	good := f.service.o.Database
	f.service.o.Database.DBName = "tonveil_no_such_database"
	f.fails(CodeUnavailable)

	if names, _ := snapshotNames(f); len(names) != 1 || names[0] != first {
		t.Errorf("snapshots after a failed run: %v", names)
	}
	for _, name := range objects {
		if _, err := os.Stat(f.target(name)); err != nil {
			t.Error("removed by a failed run:", err)
		}
	}

	// The next good run replaces it.
	f.service.o.Database = good
	second, _ := f.run()
	if names, _ := snapshotNames(f); len(names) != 1 || names[0] != second {
		t.Errorf("snapshots afterwards: %v", names)
	}
}

// Only the directory of the target has to be writable.
func TestTargetBelowReadOnlyDirectory(t *testing.T) {
	if os.Getuid() == 0 {
		// Root writes everywhere; the layout is what can be checked.
		f := newFixture(t)
		f.settings.Target.Path = "disk1/backup"
		if owner, err := f.service.Test(t.Context(), &f.settings.Target); err != nil || owner.Owner != "none" {
			t.Errorf("a new directory: %q %v", owner, err)
		}
		if entries, _ := os.ReadDir(f.dir); len(entries) != 0 {
			t.Errorf("the test left %v", entries)
		}
		f.must()
		if entries, _ := os.ReadDir(f.dir); len(entries) != 1 || entries[0].Name() != "disk1" {
			t.Errorf("made besides the target: %v", entries)
		}
	}
}

// A newer database is not taken apart by an older program.
func TestRestoreNewer(t *testing.T) {
	f := newFixture(t)
	f.settings.Encrypted = false
	f.must()
	name, _ := f.run()
	file := f.target(path.Join(snapshotsDir, name, manifestName))
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	newer := bytes.Replace(data, []byte(`"schema_version":`), []byte(`"schema_version":9`), 1)
	if err := os.WriteFile(file, newer, 0o600); err != nil {
		t.Fatal(err)
	}
	o, _ := f.options(func(o *RestoreOptions) { o.Force, o.AllowUnencrypted = true, true })
	f.store.Close()
	refused(t, Restore(t.Context(), o), CodeConflict)
}

type stuck struct {
	files
	release chan struct{}
}

func (s stuck) list(string) ([]entry, error) {
	<-s.release
	return nil, nil
}

func TestHangingTarget(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	slow := &timed{inner: stuck{release: release}, limit: 20 * time.Millisecond}
	if _, err := slow.list("x"); !errors.Is(err, errHanging) {
		t.Fatal(err)
	}
	if err := slow.remove("x"); !errors.Is(err, errHanging) {
		t.Errorf("after it hung once: %v", err)
	}
}
