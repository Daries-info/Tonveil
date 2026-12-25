package library

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
)

// importFixture has one storage location and one import folder.
type importFixture struct {
	*fixture
	location storage.Location
	folder   storage.ImportFolder
	clock    time.Time
}

func newImportFixture(t *testing.T) *importFixture {
	t.Helper()
	f := &importFixture{fixture: newFixture(t), clock: time.Now()}
	f.location = f.fixture.location("store")
	f.folder = f.importFolder("in")
	f.lib.imports.now = func() time.Time { return f.clock }
	return f
}

// importFolder creates a directory and registers it like the API does.
func (f *fixture) importFolder(dir string, categories ...uuid.UUID) storage.ImportFolder {
	f.t.Helper()
	ctx := f.t.Context()
	if err := os.MkdirAll(filepath.Join(f.media, dir), 0o755); err != nil {
		f.t.Fatal(err)
	}
	locations, others := f.folders()
	folder, err := f.lib.PrepareImportFolder(ctx, storage.ImportFolder{
		ID: uuid.New(), Name: dir, Path: dir, Type: storage.TypeMusic, CategoryIDs: categories,
	}, locations, others)
	if err != nil {
		f.t.Fatal(err)
	}
	if folder, err = f.store.CreateImportFolder(ctx, folder); err != nil {
		f.t.Fatal(err)
	}
	return folder
}

func (f *fixture) folders() ([]storage.Location, []storage.ImportFolder) {
	f.t.Helper()
	locations, err := f.store.ListLocations(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	imports, err := f.store.ListImportFolders(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	return locations, imports
}

func (f *importFixture) settings() storage.Settings {
	f.t.Helper()
	s, err := f.store.GetSettings(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

// once is one run; a file is only taken at its second.
func (f *importFixture) once() map[string]any {
	f.t.Helper()
	f.lib.importRun(f.t.Context(), f.settings(), false)
	stored, err := f.store.GetImportFolder(f.t.Context(), f.folder.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return stored.LastResult
}

// run looks at the folder, waits out the settle time and runs again.
func (f *importFixture) run() map[string]any {
	f.t.Helper()
	f.once()
	f.clock = f.clock.Add(time.Hour)
	return f.once()
}

func (f *importFixture) titles() []storage.Media {
	f.t.Helper()
	list, _, err := f.store.SearchMedia(f.t.Context(), storage.MediaFilter{Limit: 100})
	if err != nil {
		f.t.Fatal(err)
	}
	return list
}

// all lists every file and directory below dir.
func (f *importFixture) all(dir string) []string {
	f.t.Helper()
	var names []string
	root := filepath.Join(f.media, dir)
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err == nil && path != root && !d.IsDir() && d.Name() != marker {
			rel, _ := filepath.Rel(root, path)
			names = append(names, rel)
		}
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return names
}

func counts(t *testing.T, result map[string]any, want map[string]int) {
	t.Helper()
	for _, key := range []string{"imported", "restored", "duplicates", "failed", "waiting", "errors"} {
		if result[key] != float64(want[key]) {
			t.Errorf("result %v, want %v", result, want)
			return
		}
	}
}

func TestImport(t *testing.T) {
	f := newImportFixture(t)
	ctx := t.Context()
	category, err := f.store.CreateCategory(ctx, "Rock")
	if err != nil {
		t.Fatal(err)
	}
	f.folder.CategoryIDs, f.folder.Type = []uuid.UUID{category.ID}, storage.TypeJingle
	if f.folder, err = f.store.UpdateImportFolder(ctx, f.folder); err != nil {
		t.Fatal(err)
	}
	f.put("in/sub dir/01 - Band - One.mp3", sound(t, ".mp3", 0, 1, 0, 301))
	f.put("in/two.mp3", sound(t, ".mp3", 0, 1, 0, 302))
	f.put("in/broken.mp3", []byte("this is not audio at all, just some text"))
	f.put("in/cover.jpg", []byte("picture"))
	f.put("in/.hidden.mp3", sound(t, ".mp3", 0, 1, 0, 309))

	counts(t, f.once(), map[string]int{"waiting": 3})
	if len(f.titles()) != 0 {
		t.Fatal("imported at the first look")
	}
	f.clock = f.clock.Add(time.Hour)
	counts(t, f.once(), map[string]int{"imported": 2, "failed": 1})
	if left := f.all("in"); !slices.Equal(left, []string{".hidden.mp3", "cover.jpg", "failed/broken.mp3"}) {
		t.Errorf("left in the import folder: %v", left)
	}
	titles := f.titles()
	if len(titles) != 2 {
		t.Fatalf("titles: %v", titles)
	}
	for _, m := range titles {
		if m.Path != m.ID.String()+".mp3" || m.Type != storage.TypeJingle || !slices.Equal(m.CategoryIDs, []uuid.UUID{category.ID}) {
			t.Errorf("title %+v", m)
		}
		if _, err := os.Stat(f.path(m)); err != nil {
			t.Error(err)
		}
		if m.OriginalName == "01 - Band - One.mp3" && (m.Artist != "Band" || m.Title != "One") {
			t.Errorf("from the name: %q %q", m.Artist, m.Title)
		}
	}

	// The same file again, and the same recording with tags: both are doubles.
	f.put("in/two.mp3", sound(t, ".mp3", 0, 1, 0, 302))
	f.put("in/more/two.mp3", sound(t, ".mp3", 0, 1, 0, 302, "title=Renamed", "artist=Someone"))
	counts(t, f.run(), map[string]int{"duplicates": 2})
	want := []string{".hidden.mp3", "cover.jpg", "duplicates/two (2).mp3", "duplicates/two.mp3", "failed/broken.mp3"}
	if left := f.all("in"); !slices.Equal(left, want) {
		t.Errorf("left in the import folder: %v", left)
	}
	if len(f.titles()) != 2 || len(f.all("store")) != 2 {
		t.Errorf("doubles were stored: %v", f.all("store"))
	}
}

func TestImportBatchAndWaiting(t *testing.T) {
	f := newImportFixture(t)
	settings := f.settings()
	settings.ImportBatchSize = 2
	if err := f.store.UpdateSettings(t.Context(), settings); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"c.mp3", "a.mp3", "b.mp3"} {
		f.put("in/"+name, sound(t, ".mp3", 0, 1, 0, 300+i))
		when := time.Now().Add(-time.Duration(3-i) * time.Hour)
		if err := os.Chtimes(filepath.Join(f.media, "in", name), when, when); err != nil {
			t.Fatal(err)
		}
	}
	counts(t, f.run(), map[string]int{"imported": 2})
	// The oldest go first.
	if left := f.all("in"); !slices.Equal(left, []string{"b.mp3"}) {
		t.Errorf("left: %v", left)
	}
	counts(t, f.once(), map[string]int{"imported": 1})

	// A file that changes between two looks waits.
	f.put("in/growing.mp3", sound(t, ".mp3", 0, 1, 0, 310))
	f.once()
	f.clock = f.clock.Add(time.Hour)
	f.put("in/growing.mp3", sound(t, ".mp3", 0, 2, 0, 310))
	counts(t, f.once(), map[string]int{"waiting": 1})

	// So does one that is written to while it is copied.
	f.clock = f.clock.Add(time.Hour)
	f.lib.imports.copied = func(string) {
		work := f.all("in/" + workDir)
		if len(work) != 1 {
			t.Fatalf("work directory: %v", work)
		}
		file, err := os.OpenFile(filepath.Join(f.media, "in", workDir, work[0]), os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString("more"); err != nil {
			t.Fatal(err)
		}
		// Meanwhile the folders are held.
		for _, id := range []uuid.UUID{f.folder.ID, f.location.ID} {
			if _, ok := f.lib.Claim(id); ok {
				t.Error("a folder in use was claimed")
			}
		}
	}
	counts(t, f.once(), map[string]int{"waiting": 1})
	if left := f.all("in"); !slices.Equal(left, []string{"growing.mp3"}) || len(f.all("store")) != 3 {
		t.Errorf("left: %v, stored %v", left, f.all("store"))
	}
}

// Nothing is deleted unless the library certainly holds the file.
func TestImportFailuresKeepTheSource(t *testing.T) {
	f := newImportFixture(t)
	song := sound(t, ".mp3", 0, 1, 0, 301)
	f.put("in/song.mp3", song)
	kept := func(what string) {
		t.Helper()
		if left := f.all("in"); !slices.Equal(left, []string{"song.mp3"}) {
			t.Fatalf("%s: left %v", what, left)
		}
		if stored := f.all("store"); len(stored) != 0 || len(f.titles()) != 0 {
			t.Fatalf("%s: stored %v", what, stored)
		}
	}

	commit := f.lib.commit
	f.lib.commit = func(context.Context, func(storage.Queries) error) error { return errors.New("database gone") }
	counts(t, f.run(), map[string]int{"errors": 1})
	kept("commit fails")
	f.lib.commit = commit

	t.Run("tool missing", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		counts(t, f.run(), map[string]int{"errors": 1})
		kept("no ffmpeg")
	})

	f.location.ReserveBytes = 1 << 62
	if err := f.store.UpdateLocation(t.Context(), f.location); err != nil {
		t.Fatal(err)
	}
	counts(t, f.run(), map[string]int{"errors": 1})
	kept("no space")
	f.location.ReserveBytes = 0
	if err := f.store.UpdateLocation(t.Context(), f.location); err != nil {
		t.Fatal(err)
	}

	// A commit that reports a failure although it happened.
	f.lib.commit = func(ctx context.Context, fn func(storage.Queries) error) error {
		if err := commit(ctx, fn); err != nil {
			return err
		}
		return errors.New("connection lost")
	}
	// Without a place it was never touched, so it has settled long ago.
	counts(t, f.once(), map[string]int{"imported": 1})
	if len(f.all("in")) != 0 || len(f.all("store")) != 1 || len(f.titles()) != 1 {
		t.Errorf("in %v, stored %v", f.all("in"), f.all("store"))
	}
}

func TestImportAfterACrash(t *testing.T) {
	f := newImportFixture(t)
	song := sound(t, ".mp3", 0, 1, 0, 301)

	// Between moving into the work directory and storing: a copy without a
	// title is left in the location.
	id := uuid.New()
	f.put("in/"+workDir+"/"+id.String()+"/Band - Song.mp3", song)
	f.put("store/"+id.String()+".mp3", song[:100])
	counts(t, f.once(), map[string]int{"imported": 1})
	titles := f.titles()
	if len(titles) != 1 || titles[0].ID != id {
		t.Fatalf("titles: %v", titles)
	}
	if left := f.all("in"); len(left) != 0 || !slices.Equal(f.all("store"), []string{id.String() + ".mp3"}) {
		t.Errorf("left %v, stored %v", left, f.all("store"))
	}

	// Between storing and deleting the source: it is not taken for a double.
	f.put("in/"+workDir+"/"+id.String()+"/Band - Song.mp3", song)
	counts(t, f.once(), map[string]int{"imported": 1})
	if left := f.all("in"); len(left) != 0 || len(f.titles()) != 1 {
		t.Errorf("left %v", left)
	}
	if _, err := os.Stat(filepath.Join(f.media, "in", workDir)); !os.IsNotExist(err) {
		t.Errorf("the work directory is left: %v", err)
	}
}

func TestImportAndUploadRestore(t *testing.T) {
	f := newImportFixture(t)
	ctx := t.Context()
	song := sound(t, ".mp3", 0, 1, 0, 301)
	m := f.mustUpload("Band - Song.mp3", song)
	lose := func() {
		if err := os.Remove(f.path(f.get(m.ID))); err != nil {
			t.Fatal(err)
		}
	}

	lose()
	again := f.mustUpload("other.mp3", sound(t, ".mp3", 0, 1, 0, 301, "title=New", "artist=New"))
	if again.ID != m.ID || again.Title != "Song" || again.Artist != "Band" {
		t.Errorf("upload restores the title and keeps its texts: %+v", again)
	}
	lose()
	f.put("in/song.mp3", song)
	counts(t, f.run(), map[string]int{"restored": 1})
	if _, err := os.Stat(f.path(f.get(m.ID))); err != nil || len(f.titles()) != 1 || len(f.all("in")) != 0 {
		t.Errorf("not restored: %v %v", err, f.all("in"))
	}

	// A removed title stays removed, but gets its file back.
	removed := f.get(m.ID)
	removed.State = storage.StateRemoved
	if err := f.store.UpdateMedia(ctx, removed); err != nil {
		t.Fatal(err)
	}
	f.put("in/song.mp3", song)
	counts(t, f.run(), map[string]int{"duplicates": 1})
	lose()
	_, err := f.upload("song.mp3", song, nil)
	if e := refused(t, err, CodeDuplicate); e.MediaID != m.ID {
		t.Errorf("upload of a removed title: %v", e)
	}
	if got := f.get(m.ID); got.State != storage.StateRemoved {
		t.Errorf("state %s", got.State)
	}
	if _, err := os.Stat(f.path(f.get(m.ID))); err != nil {
		t.Errorf("restore would fail: %v", err)
	}

	// While its location does not answer, a title is not judged.
	f.fixture.location("second")
	if err := os.Remove(filepath.Join(f.media, "store", marker)); err != nil {
		t.Fatal(err)
	}
	f.put("in/kept.mp3", song)
	counts(t, f.run(), map[string]int{"errors": 1})
	if !slices.Contains(f.all("in"), "kept.mp3") || len(f.all("second")) != 0 {
		t.Errorf("in %v, second %v", f.all("in"), f.all("second"))
	}
}

// A share that stops answering during a run must not hang it, and the file is
// picked up again later.
func TestImportDeadShare(t *testing.T) {
	f := newImportFixture(t)
	f.put("in/Band - Song.mp3", sound(t, ".mp3", 0, 1, 0, 301))
	hang := func(n int) {
		f.lib.guard.mu.Lock()
		defer f.lib.guard.mu.Unlock()
		f.lib.guard.hanging[f.folder.ID] = n
	}
	f.lib.imports.copied = func(string) { hang(maxHanging) }
	counts(t, f.run(), map[string]int{"errors": 1})
	if left := f.all("in"); len(left) != 1 || filepath.Dir(filepath.Dir(left[0])) != workDir || len(f.titles()) != 0 {
		t.Fatalf("not left in the work directory: %v", left)
	}
	hang(0)
	f.lib.imports.copied = func(string) {}
	counts(t, f.once(), map[string]int{"imported": 1})
	if left := f.all("in"); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
}

// A tool that did not finish says nothing about the file.
func TestToolsOutOfTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.mp3")
	if err := os.WriteFile(path, sound(t, ".mp3", 0, 1, 0, 301), 0o644); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := probe(ctx, "mp3", file); !errors.Is(err, errToolFailed) || errors.Is(err, errNoAudio) {
		t.Errorf("probe: %v", err)
	}
	if _, err := audioHash(ctx, "mp3", file); !errors.Is(err, errToolFailed) || errors.Is(err, errNoAudio) {
		t.Errorf("audio hash: %v", err)
	}
}

// A restored title keeps the name of its file, so a commit that did not happen
// must not be taken for one that did.
func TestImportRestoreThatDoesNotCommit(t *testing.T) {
	f := newImportFixture(t)
	ctx := t.Context()
	song := sound(t, ".mp3", 0, 1, 0, 301)
	m := f.mustUpload("Band - Song.mp3", song)
	if err := os.Remove(f.path(m)); err != nil {
		t.Fatal(err)
	}
	missing := f.get(m.ID)
	missing.State = storage.StateMissing
	if err := f.store.UpdateMedia(ctx, missing); err != nil {
		t.Fatal(err)
	}
	f.put("in/user/song.mp3", song)
	f.lib.commit = func(context.Context, func(storage.Queries) error) error { return errors.New("database gone") }
	counts(t, f.run(), map[string]int{"errors": 1})
	if len(f.all("in")) != 1 || len(f.all("store")) != 0 || f.get(m.ID).State != storage.StateMissing {
		t.Errorf("in %v, stored %v, state %s", f.all("in"), f.all("store"), f.get(m.ID).State)
	}
}

// Copies a crash left behind are removed, those being written are not.
func TestStartRemovesLeftovers(t *testing.T) {
	f := newImportFixture(t)
	old := tempPrefix + "earlier0-x" + tempSuffix
	running := tempPrefix + f.lib.run + "-x" + tempSuffix
	f.put("store/"+old, []byte("x"))
	f.put("store/"+running, []byte("x"))
	f.lib.removeLeftovers(t.Context(), f.location)
	if left := f.all("store"); !slices.Equal(left, []string{running}) {
		t.Errorf("left: %v", left)
	}
}

// What the user put into folders stays where it is.
func TestImportKeepsFoldersOfTheUser(t *testing.T) {
	f := newImportFixture(t)
	settings := f.settings()
	settings.MaxUploadMB = 1
	if err := f.store.UpdateSettings(t.Context(), settings); err != nil {
		t.Fatal(err)
	}
	f.put("in/albums/big.wav", make([]byte, 1<<20+1))
	counts(t, f.run(), map[string]int{"failed": 1})
	if _, err := os.Stat(filepath.Join(f.media, "in/albums")); err != nil {
		t.Errorf("the folder of the user is gone: %v", err)
	}
}

func TestImportFolderPaths(t *testing.T) {
	f := newImportFixture(t)
	ctx := t.Context()
	for _, dir := range []string{"store/sub", "in/sub", "other"} {
		if err := os.MkdirAll(filepath.Join(f.media, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Other names for a storage location and an import folder.
	for _, link := range [][2]string{{"store", "alias"}, {"in", "again"}} {
		if err := os.Symlink(link[0], filepath.Join(f.media, link[1])); err != nil {
			t.Fatal(err)
		}
	}
	locations, others := f.folders()
	for path, code := range map[string]Code{
		"..": CodeBadPath, "missing": CodeBadPath, ".": CodeOverlap, "store": CodeOverlap, "store/sub": CodeOverlap,
		"in": CodeOverlap, "in/sub": CodeOverlap, "alias": CodeOverlap, "again": CodeOverlap,
	} {
		_, err := f.lib.PrepareImportFolder(ctx, storage.ImportFolder{ID: uuid.New(), Name: "x", Path: path}, locations, others)
		var e *Error
		if !errors.As(err, &e) || e.Code != code {
			t.Errorf("%q: %v, want %s", path, err, code)
		}
	}
	for _, path := range []string{"in", "in/sub", "again"} {
		_, err := f.lib.PrepareLocation(ctx, storage.Location{ID: uuid.New(), Name: "x", Path: path}, locations, others, true)
		refused(t, err, CodeOverlap)
	}

	// A folder that turns out to be a storage location is left alone, and so
	// are location trees mounted inside it.
	f.put("in/mounted/"+marker, []byte("id"))
	f.put("in/mounted/a.mp3", sound(t, ".mp3", 0, 1, 0, 301))
	counts(t, f.run(), map[string]int{})
	f.put("in/b.mp3", sound(t, ".mp3", 0, 1, 0, 302))
	f.put("in/"+marker, []byte("id"))
	counts(t, f.run(), map[string]int{"errors": 1})
	if len(f.titles()) != 0 || !slices.Equal(f.all("in"), []string{"b.mp3", "mounted/a.mp3"}) {
		t.Errorf("taken from a storage location: %v", f.all("in"))
	}
}
