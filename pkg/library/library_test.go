package library

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/storage/storagetest"
)

type fixture struct {
	t     *testing.T
	lib   *Library
	store *storage.Store
	media string // the media root
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store, _ := storagetest.New(t)
	f := &fixture{t: t, store: store, media: t.TempDir()}
	f.lib = New(Options{Store: store, MediaDir: f.media, CacheDir: t.TempDir(),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	t.Cleanup(f.lib.Close)
	return f
}

// location creates a directory and registers it like the API does.
func (f *fixture) location(dir string, change ...func(*storage.Location)) storage.Location {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Join(f.media, dir), 0o755); err != nil {
		f.t.Fatal(err)
	}
	ctx := f.t.Context()
	l := storage.Location{ID: uuid.New(), Name: dir, Path: dir}
	for _, c := range change {
		c(&l)
	}
	others, err := f.store.ListLocations(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	imports, err := f.store.ListImportFolders(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	if l, err = f.lib.PrepareLocation(ctx, l, others, imports, true); err != nil {
		f.t.Fatal(err)
	}
	if l, err = f.store.CreateLocation(ctx, l); err != nil {
		f.t.Fatal(err)
	}
	return l
}

// sound returns a file with silence, a tone and silence, in seconds.
func sound(t *testing.T, ext string, before, tone, after float64, frequency int, tags ...string) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sound"+ext)
	filter := "sine=frequency=" + itoa(frequency) + ":sample_rate=48000:duration=" + ftoa(tone) +
		",adelay=" + itoa(int(before*1000)) + ":all=1,apad=pad_dur=" + ftoa(after)
	args := []string{"-v", "error", "-f", "lavfi", "-i", filter, "-ac", "2"}
	for _, tag := range tags {
		args = append(args, "-metadata", tag)
	}
	if out, err := exec.Command("ffmpeg", append(args, path)...).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (f *fixture) upload(name string, data []byte, location *uuid.UUID) (storage.Media, error) {
	return f.lib.Add(f.t.Context(), Upload{
		Body: bytes.NewReader(data), Size: int64(len(data)), Filename: name, Type: storage.TypeMusic, LocationID: location,
	})
}

func (f *fixture) mustUpload(name string, data []byte) storage.Media {
	f.t.Helper()
	m, err := f.upload(name, data, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return m
}

// put writes a file as a copy program would, long enough ago to be taken.
func (f *fixture) put(path string, data []byte) {
	f.t.Helper()
	full := filepath.Join(f.media, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		f.t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(full, old, old); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) check(l storage.Location) map[string]any {
	f.t.Helper()
	if err := f.lib.Check(f.t.Context(), l); err != nil {
		f.t.Fatal(err)
	}
	f.wait("the check", func() bool {
		_, running := f.lib.Checking(l.ID)
		return !running
	})
	stored, err := f.store.GetLocation(f.t.Context(), l.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return stored.LastCheck
}

// path is where the file of a title lies, below the media root.
func (f *fixture) path(m storage.Media) string {
	f.t.Helper()
	l, err := f.store.GetLocation(f.t.Context(), m.LocationID)
	if err != nil {
		f.t.Fatal(err)
	}
	return filepath.Join(f.media, l.Path, m.Path)
}

func (f *fixture) wait(what string, done func() bool) {
	f.t.Helper()
	for range 600 {
		if done() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	f.t.Fatalf("waited too long for %s", what)
}

func (f *fixture) get(id uuid.UUID) storage.Media {
	f.t.Helper()
	m, err := f.store.GetMedia(f.t.Context(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return m
}

func (f *fixture) byPath(l storage.Location) map[string]storage.Media {
	f.t.Helper()
	list, err := f.store.MediaOfLocation(f.t.Context(), l.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[string]storage.Media{}
	for _, m := range list {
		out[m.Path] = m
	}
	return out
}

// files lists everything below a directory but the marker.
func (f *fixture) files(dir string) []string {
	f.t.Helper()
	var names []string
	entries, err := os.ReadDir(filepath.Join(f.media, dir))
	if err != nil {
		f.t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != marker {
			names = append(names, e.Name())
		}
	}
	return names
}

func refused(t *testing.T, err error, code Code) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code {
		t.Errorf("got %v, want a refusal %q", err, code)
		return &Error{}
	}
	return e
}

func TestUploadAndAnalysis(t *testing.T) {
	f := newFixture(t)
	f.location("music")
	if err := f.lib.Start(); err != nil {
		t.Fatal(err)
	}
	wav := f.mustUpload("The Artist - The Title.wav", sound(t, ".wav", 1, 2, 1.5, 440))
	tagged := f.mustUpload("x.mp3", sound(t, ".mp3", 0, 2, 0, 500, "title=Tagged", "artist=Band", "date=1987"))
	if wav.Path != wav.ID.String()+".wav" || wav.OriginalName != "The Artist - The Title.wav" {
		t.Errorf("names: %q %q", wav.Path, wav.OriginalName)
	}
	if wav.Artist != "The Artist" || wav.Title != "The Title" || wav.State != storage.StatePending {
		t.Errorf("from the name: %+v", wav)
	}
	if tagged.Artist != "Band" || tagged.Title != "Tagged" || tagged.Year == nil || *tagged.Year != 1987 {
		t.Errorf("from the tags: %+v", tagged)
	}
	for _, id := range []uuid.UUID{wav.ID, tagged.ID} {
		f.wait("the analysis", func() bool { return f.get(id).State != storage.StatePending })
	}
	m := f.get(wav.ID)
	if m.State != storage.StateReady {
		t.Fatalf("state %s: %s", m.State, m.Error)
	}
	near := func(name string, got *int, want int) {
		if got == nil || *got < want-1 || *got > want+1 {
			t.Errorf("%s: %v, want %d", name, got, want)
		}
	}
	near("start of the tone", m.AudioStartMS, 1000)
	near("end of the tone", m.AudioEndMS, 3000)
	near("duration", &m.DurationMS, 4500)
	// The sine of ffmpeg has an amplitude of 1/8 (-18 dB); spreading it over two
	// channels takes another 3 dB.
	if l, p := value(m.LoudnessLUFS), value(m.PeakDB); !(l > -30 && l < -10) || !(p > -22 && p < -20) {
		t.Errorf("loudness %v peak %v", value(m.LoudnessLUFS), value(m.PeakDB))
	}

	nameless := f.mustUpload("03_Nameless.wav", sound(t, ".wav", 0, 1, 0, 700))
	f.wait("the analysis", func() bool { return f.get(nameless.ID).State != storage.StatePending })
	if m := f.get(nameless.ID); m.State != storage.StateNeedsInfo || m.Title != "Nameless" ||
		!slices.Equal(m.MissingFields(), []string{"artist"}) {
		t.Errorf("without artist: %s %q %v", m.State, m.Title, m.MissingFields())
	}

	quiet := f.mustUpload("quiet.wav", sound(t, ".wav", 0, 1, 0, 440)[:44+4000])
	f.wait("the analysis", func() bool { return f.get(quiet.ID).State != storage.StatePending })
	silent := f.mustUpload("silent.wav", silentWAV(t))
	f.wait("the analysis", func() bool { return f.get(silent.ID).State != storage.StatePending })
	if m := f.get(silent.ID); m.State != storage.StateFailed || m.Error == "" {
		t.Errorf("a silent file cannot be played: %s %q", m.State, m.Error)
	}

	file, release, err := f.lib.Open(t.Context(), f.get(wav.ID))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filepath.Base(file.Name()), cachePrefix) {
		t.Errorf("played from the location instead of a copy: %s", file.Name())
	}
	release()
	if _, err := os.Stat(file.Name()); !os.IsNotExist(err) {
		t.Errorf("the copy was not removed: %v", err)
	}
}

func silentWAV(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.wav")
	out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "anullsrc=r=48000:cl=stereo",
		"-t", "1", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestUploadRefusals(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()

	_, err := f.upload("a.mp3", []byte("x"), nil)
	refused(t, err, CodeNoLocation)

	l := f.location("music")
	song := sound(t, ".mp3", 0, 1, 0, 300)

	_, err = f.upload("a.txt", song, nil)
	refused(t, err, CodeFormat)
	_, err = f.upload("a.mp3", []byte("this is not audio at all, just some text"), nil)
	refused(t, err, CodeFormat)
	// A list that would make ffmpeg read other files must not be followed.
	_, err = f.upload("list.ogg", []byte("ffconcat version 1.0\nfile /etc/passwd\n"), nil)
	refused(t, err, CodeFormat)

	_, err = f.lib.Add(ctx, Upload{Body: io.MultiReader(bytes.NewReader(song[:100]), brokenReader{}),
		Size: int64(len(song)), Filename: "a.mp3", Type: storage.TypeMusic})
	refused(t, err, CodeIncomplete)
	_, err = f.lib.Add(ctx, Upload{Body: bytes.NewReader(song[:100]), Size: int64(len(song)), Filename: "a.mp3", Type: storage.TypeMusic})
	refused(t, err, CodeIncomplete)
	if left := f.files("music"); len(left) != 0 {
		t.Fatalf("refused uploads left files: %v", left)
	}

	first := f.mustUpload("../../a.mp3", song)
	if first.Path != first.ID.String()+".mp3" || first.OriginalName != "a.mp3" {
		t.Errorf("path %q, name %q", first.Path, first.OriginalName)
	}
	_, err = f.upload("b.mp3", song, &l.ID)
	if e := refused(t, err, CodeDuplicate); e.MediaID != first.ID {
		t.Errorf("duplicate of %s, want %s", e.MediaID, first.ID)
	}
	// The same recording with other tags is the same file to the library.
	_, err = f.upload("c.mp3", sound(t, ".mp3", 0, 1, 0, 300, "title=Other", "artist=Name"), nil)
	refused(t, err, CodeDuplicate)
	if left := f.files("music"); len(left) != 1 {
		t.Errorf("duplicates left files: %v", left)
	}

	removed := f.get(first.ID)
	removed.State = storage.StateRemoved
	if err := f.store.UpdateMedia(ctx, removed); err != nil {
		t.Fatal(err)
	}
	_, err = f.upload("b.mp3", song, nil)
	if e := refused(t, err, CodeDuplicate); e.MediaID != first.ID {
		t.Errorf("a removed title is named: %s", e.MediaID)
	}

	settings, err := f.store.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.MaxUploadMB = 1
	if err := f.store.UpdateSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	_, err = f.upload("big.wav", make([]byte, 1<<20+1), nil)
	refused(t, err, CodeTooLarge)
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("connection lost") }

func TestUploadChoosesByFreeSpace(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	// Both lie on one file system, so the reserves decide who has more space.
	small := f.location("small", func(l *storage.Location) { l.ReserveBytes = 1 << 20 })
	big := f.location("big")
	m := f.mustUpload("a.mp3", sound(t, ".mp3", 0, 1, 0, 300))
	if m.LocationID != big.ID {
		t.Errorf("stored in the location with less space")
	}
	big.ReserveBytes = 1 << 62
	if err := f.store.UpdateLocation(ctx, big); err != nil {
		t.Fatal(err)
	}
	if m := f.mustUpload("c.mp3", sound(t, ".mp3", 0, 1, 0, 302)); m.LocationID != small.ID {
		t.Errorf("the reserve was not respected")
	}
	small.ReserveBytes = 1 << 62
	if err := f.store.UpdateLocation(ctx, small); err != nil {
		t.Fatal(err)
	}
	_, err := f.upload("d.mp3", sound(t, ".mp3", 0, 1, 0, 303), nil)
	refused(t, err, CodeNoSpace)
	// A full location is the reason as long as one can be reached.
	if err := os.Remove(filepath.Join(f.media, "big", marker)); err != nil {
		t.Fatal(err)
	}
	_, err = f.upload("d.mp3", sound(t, ".mp3", 0, 1, 0, 303), nil)
	refused(t, err, CodeNoSpace)
}

// A location that is being changed takes no file, but can later.
func TestUploadWhileLocationClaimed(t *testing.T) {
	f := newFixture(t)
	l := f.location("music")
	release, ok := f.lib.Claim(l.ID)
	if !ok {
		t.Fatal("claim")
	}
	defer release()
	song := sound(t, ".mp3", 0, 1, 0, 300)
	_, err := f.upload("a.mp3", song, nil)
	refused(t, err, CodeBusy)
	_, err = f.upload("a.mp3", song, &l.ID)
	refused(t, err, CodeBusy)
}

func TestLocationPaths(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	f.location("music")
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.mp3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.media, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(f.media, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	others, err := f.store.ListLocations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for path, code := range map[string]Code{
		"..": CodeBadPath, "../x": CodeBadPath, "a/../..": CodeBadPath, "/etc": CodeBadPath, ".hidden": CodeBadPath,
		`a\b`: CodeBadPath, "missing": CodeBadPath, "link": CodeBadPath,
		".": CodeOverlap, "music": CodeOverlap, "music/sub": CodeOverlap,
	} {
		_, err := f.lib.PrepareLocation(ctx, storage.Location{ID: uuid.New(), Name: "x", Path: path}, others, nil, true)
		var e *Error
		if !errors.As(err, &e) || e.Code != code {
			t.Errorf("%q: %v, want %s", path, err, code)
		}
	}
	// Only the server stores files in a location; hidden ones do not count.
	f.put("filled/song.mp3", []byte("x"))
	_, err = f.lib.PrepareLocation(ctx, storage.Location{ID: uuid.New(), Name: "x", Path: "filled"}, others, nil, true)
	refused(t, err, CodeNotEmpty)
	f.put("empty/.DS_Store", []byte("x"))
	f.put("empty/lost+found/x", []byte("x"))
	if _, err = f.lib.PrepareLocation(ctx, storage.Location{ID: uuid.New(), Name: "x", Path: "empty"}, others, nil, true); err != nil {
		t.Errorf("an empty directory: %v", err)
	}

	// A link inside a location is not followed by a check.
	l := others[0]
	if err := os.Symlink(filepath.Join(outside, "secret.mp3"), filepath.Join(f.media, "music", "stolen.mp3")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.media, "music", "dir")); err != nil {
		t.Fatal(err)
	}
	if result := f.check(l); result["foreign"] != float64(0) || result["complete"] != true {
		t.Errorf("check: %v", result)
	}
	// Nor can a path in the database lead outside.
	_, _, err = f.lib.Open(ctx, storage.Media{LocationID: l.ID, Path: "stolen.mp3"})
	refused(t, err, CodeUnavailable)
}

func TestCheck(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	one, other := f.location("one"), f.location("other", func(l *storage.Location) { l.ReserveBytes = 1 << 40 })
	m := f.mustUpload("Band - One.mp3", sound(t, ".mp3", 0, 1, 0, 301))
	kept := f.mustUpload("Band - Two.mp3", sound(t, ".mp3", 0, 1, 0, 302))
	if m.LocationID != one.ID {
		t.Fatal("expected the location with the smaller reserve")
	}
	zero := 0
	m.State, m.AudioStartMS, m.AudioEndMS, m.Title = storage.StateReady, &zero, &zero, "My Title"
	if err := f.store.UpdateMedia(ctx, m); err != nil {
		t.Fatal(err)
	}
	f.put("one/strange.mp3", []byte("x"))
	f.put("one/note.txt", []byte("x"))

	if result := f.check(one); result["foreign"] != float64(2) || result["missing"] != float64(0) {
		t.Errorf("nothing changed: %v", result)
	}

	// Gone, then back.
	file, aside := f.path(m), filepath.Join(f.media, "aside")
	if err := os.Rename(file, aside); err != nil {
		t.Fatal(err)
	}
	if result := f.check(one); result["missing"] != float64(1) || f.get(m.ID).State != storage.StateMissing {
		t.Errorf("gone: %v %s", result, f.get(m.ID).State)
	}
	if err := os.Rename(aside, file); err != nil {
		t.Fatal(err)
	}
	if result := f.check(one); result["restored"] != float64(1) || f.get(m.ID).State != storage.StateReady {
		t.Errorf("back: %v %s", result, f.get(m.ID).State)
	}

	// Moved by hand into the other location.
	if err := os.Rename(file, filepath.Join(f.media, "other", m.Path)); err != nil {
		t.Fatal(err)
	}
	if result := f.check(other); result["moved"] != float64(1) {
		t.Errorf("moved: %v", result)
	}
	if got := f.get(m.ID); got.LocationID != other.ID || got.Title != "My Title" || got.State != storage.StateReady {
		t.Errorf("moved title: %q %s", got.Title, got.State)
	}
	f.check(one)
	if got := f.get(m.ID); got.State != storage.StateReady {
		t.Errorf("the old location took the title back: %s", got.State)
	}

	// A different recording under the name of a title is not that title.
	f.check(other)
	if err := os.Remove(f.path(kept)); err != nil {
		t.Fatal(err)
	}
	f.check(one)
	f.put("one/"+kept.Path, sound(t, ".mp3", 0, 1, 0, 399))
	if result := f.check(one); result["restored"] != float64(0) || f.get(kept.ID).State != storage.StateMissing {
		t.Errorf("another recording: %v %s", result, f.get(kept.ID).State)
	}
}

// Without its marker a location is not mounted: nothing is read, written or
// declared missing.
func TestUnmountedLocation(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	l := f.location("disk")
	m := f.mustUpload("a.mp3", sound(t, ".mp3", 0, 1, 0, 300))
	if info := f.lib.Info(ctx, l); !info.Available || info.FreeBytes <= 0 {
		t.Errorf("info: %+v", info)
	}
	// What an empty mount point looks like.
	for _, name := range append(f.files("disk"), marker) {
		if err := os.Remove(filepath.Join(f.media, "disk", name)); err != nil {
			t.Fatal(err)
		}
	}
	if info := f.lib.Info(ctx, l); info.Available {
		t.Error("an unmounted location is shown as available")
	}
	refused(t, f.lib.Check(ctx, l), CodeUnavailable)
	_, err := f.upload("b.mp3", sound(t, ".mp3", 0, 1, 0, 301), nil)
	refused(t, err, CodeUnavailable)
	_, err = f.upload("b.mp3", sound(t, ".mp3", 0, 1, 0, 301), &l.ID)
	refused(t, err, CodeUnavailable)
	_, _, err = f.lib.Open(ctx, m)
	refused(t, err, CodeUnavailable)
	refused(t, f.lib.DeleteFile(ctx, m), CodeUnavailable)
	if left := f.files("disk"); len(left) != 0 {
		t.Errorf("written into an unmounted location: %v", left)
	}
	if state := f.get(m.ID).State; state != storage.StatePending {
		t.Errorf("state %s", state)
	}
}

func TestDeleteFile(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	l := f.location("music")
	m := f.mustUpload("a.mp3", sound(t, ".mp3", 0, 1, 0, 300))

	release, ok := f.lib.Claim(l.ID)
	if !ok {
		t.Fatal("an idle location cannot be claimed")
	}
	refused(t, f.lib.DeleteFile(ctx, m), CodeBusy)
	_, err := f.upload("b.mp3", sound(t, ".mp3", 0, 1, 0, 301), &l.ID)
	refused(t, err, CodeBusy)
	release()

	if err := f.lib.DeleteFile(ctx, m); err != nil {
		t.Fatal(err)
	}
	if left := f.files("music"); len(left) != 0 {
		t.Errorf("still there: %v", left)
	}
}

func TestFromName(t *testing.T) {
	for name, want := range map[string][2]string{
		"Band - Song.mp3":      {"Band", "Song"},
		"01 - Band - Song.mp3": {"Band", "Song"},
		"07. Band - Song.mp3":  {"Band", "Song"},
		"05 Song.mp3":          {"", "Song"},
		"99 Luftballons.mp3":   {"", "99 Luftballons"},
		"01 - Song.mp3":        {"", "Song"},
		"03_Some_Song.mp3":     {"", "Some Song"},
		"Some_Band_-_Song.mp3": {"Some Band", "Song"},
		"311 - Down.mp3":       {"311", "Down"},
		"2 Unlimited - X.mp3":  {"2 Unlimited", "X"},
		"99.mp3":               {"", "99"},
		"under_score song.mp3": {"", "under_score song"},
	} {
		if artist, title := fromName(name); artist != want[0] || title != want[1] {
			t.Errorf("%q: %q %q, want %q", name, artist, title, want)
		}
	}
}

func TestSanitize(t *testing.T) {
	for in, want := range map[string]string{
		"a.mp3": "a.mp3", "/etc/passwd": "passwd", `C:\x\y.mp3`: "y.mp3", "..": "upload", ".tonveil-location": "tonveil-location",
		"a<b>:c?.mp3": "a_b__c_.mp3", "a\x00b\n.mp3": "ab.mp3", "  . x .mp3 ": "x .mp3",
		strings.Repeat("ä", 200) + ".flac": strings.Repeat("ä", 75) + ".flac",
	} {
		got := sanitize(in)
		if got != want {
			t.Errorf("sanitize(%q) = %q, want %q", in, got, want)
		}
		if strings.HasPrefix(got, ".") || strings.ContainsAny(got, "/\\") || slices.Contains([]string{"", ".."}, got) {
			t.Errorf("sanitize(%q) = %q is not safe", in, got)
		}
	}
}

func itoa(v int) string     { return strconv.Itoa(v) }
func ftoa(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func value(p *float64) float64 {
	if p == nil {
		return math.NaN()
	}
	return *p
}
