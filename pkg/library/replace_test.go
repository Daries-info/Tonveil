package library

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
)

func (f *fixture) replace(ctx context.Context, id uuid.UUID, name string, data []byte,
	change ...func(*Replacement)) (storage.Media, error) {
	r := Replacement{MediaID: id, Body: bytes.NewReader(data), Size: int64(len(data)), Filename: name}
	for _, c := range change {
		c(&r)
	}
	return f.lib.Replace(ctx, r)
}

// during runs something while the new file is analysed.
func during(do func()) func(*Replacement) {
	return func(r *Replacement) {
		r.Received = func() func() {
			do()
			return func() {}
		}
	}
}

// analysed waits until the title can be played.
func (f *fixture) analysed(id uuid.UUID) storage.Media {
	f.t.Helper()
	f.wait("the analysis", func() bool { return f.get(id).State != storage.StatePending })
	return f.get(id)
}

// replaceFixture has one analysed title with cuts in one location.
func replaceFixture(t *testing.T) (*fixture, storage.Location, storage.Media) {
	t.Helper()
	f := newFixture(t)
	l := f.location("music")
	if err := f.lib.Start(); err != nil {
		t.Fatal(err)
	}
	m := f.analysed(f.mustUpload("Band - Song.wav", sound(t, ".wav", 0, 2, 0, 440)).ID)
	start, end := 100, 1900
	m.StartCutMS, m.EndCutMS = &start, &end
	if err := f.store.UpdateMedia(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	return f, l, f.get(m.ID)
}

// unchanged fails if the title or the files of the location are not as before.
func (f *fixture) unchanged(before storage.Media) {
	f.t.Helper()
	now := f.get(before.ID)
	if now.Path != before.Path || !bytes.Equal(now.Checksum, before.Checksum) || now.State != before.State ||
		now.StartCutMS == nil {
		f.t.Errorf("the title changed: %q %s", now.Path, now.State)
	}
	if files := f.files("music"); !slices.Equal(files, []string{before.Path}) {
		f.t.Errorf("files: %v, want %q", files, before.Path)
	}
}

func TestReplaceFile(t *testing.T) {
	f, _, old := replaceFixture(t)
	changed := 0
	f.lib.o.OnChange = func() { changed++ }

	m, err := f.replace(t.Context(), old.ID, "Better version.mp3", sound(t, ".mp3", 1, 4, 1, 500, "title=Other", "artist=Else"))
	if err != nil {
		t.Fatal(err)
	}
	if m.Path != old.ID.String()+"~1.mp3" || m.Format != "mp3" || m.OriginalName != "Better version.mp3" {
		t.Errorf("file: %q %q %q", m.Path, m.Format, m.OriginalName)
	}
	if m.Title != old.Title || m.Artist != old.Artist {
		t.Errorf("texts changed: %q %q", m.Title, m.Artist)
	}
	if m.State != storage.StateReady || m.StartCutMS != nil || m.EndCutMS != nil || m.DurationMS < 5900 ||
		m.AudioStartMS == nil || *m.AudioStartMS < 500 || bytes.Equal(m.Checksum, old.Checksum) {
		t.Errorf("analysis: %s, %d ms, cuts %v %v", m.State, m.DurationMS, m.StartCutMS, m.EndCutMS)
	}
	if files := f.files("music"); !slices.Equal(files, []string{m.Path}) || changed != 1 {
		t.Errorf("files %v, %d changes", files, changed)
	}

	// The next one counts on, and the same file again is no duplicate.
	data := sound(t, ".mp3", 0, 2, 0, 600)
	for _, want := range []string{"~2.mp3", "~3.mp3"} {
		if m, err = f.replace(t.Context(), old.ID, "x.mp3", data); err != nil || m.Path != old.ID.String()+want {
			t.Fatalf("%q, %v; want %s", m.Path, err, want)
		}
	}
	if files := f.files("music"); !slices.Equal(files, []string{m.Path}) {
		t.Errorf("files: %v", files)
	}
}

func TestReplaceRefused(t *testing.T) {
	f, _, old := replaceFixture(t)
	other := f.analysed(f.mustUpload("other.wav", sound(t, ".wav", 0, 1, 0, 800)).ID)
	old = f.get(old.ID)

	_, err := f.replace(t.Context(), old.ID, "a.wav", sound(t, ".wav", 0, 1, 0, 800))
	if e := refused(t, err, CodeDuplicate); e.MediaID != other.ID {
		t.Errorf("duplicate of %s", e.MediaID)
	}
	_, err = f.replace(t.Context(), old.ID, "a.txt", []byte("text"))
	refused(t, err, CodeFormat)
	_, err = f.replace(t.Context(), old.ID, "a.wav", []byte("not audio at all"))
	if err == nil {
		t.Error("text taken as audio")
	}
	if _, err = f.replace(t.Context(), uuid.New(), "a.wav", nil); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("unknown title: %v", err)
	}
	f.lib.commit = func(context.Context, func(storage.Queries) error) error { return errors.New("database gone") }
	if _, err = f.replace(t.Context(), old.ID, "a.wav", sound(t, ".wav", 0, 1, 0, 900)); err == nil {
		t.Error("no error")
	}
	// A client that goes away during the analysis.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err = f.replace(ctx, old.ID, "a.wav", sound(t, ".wav", 0, 1, 0, 901), during(cancel))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if err := f.store.DeleteMedia(t.Context(), other.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.lib.DeleteFile(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	f.unchanged(old)

	removed := f.get(old.ID)
	removed.State = storage.StateRemoved
	if err := f.store.UpdateMedia(t.Context(), removed); err != nil {
		t.Fatal(err)
	}
	_, err = f.replace(t.Context(), old.ID, "a.wav", sound(t, ".wav", 0, 1, 0, 902))
	refused(t, err, CodeOverlap)
}

// A commit can fail although it happened; then the new file is the title's.
func TestReplaceUnclearCommit(t *testing.T) {
	f, _, old := replaceFixture(t)
	commit := f.lib.commit
	f.lib.commit = func(ctx context.Context, fn func(storage.Queries) error) error {
		if err := commit(ctx, fn); err != nil {
			return err
		}
		return errors.New("connection lost")
	}
	m, err := f.replace(t.Context(), old.ID, "a.wav", sound(t, ".wav", 0, 1, 0, 900))
	if err != nil {
		t.Fatal(err)
	}
	if files := f.files("music"); m.Path == old.Path || !slices.Equal(files, []string{m.Path}) || f.get(old.ID).Path != m.Path {
		t.Errorf("path %q, files %v", m.Path, files)
	}
}

// What happens to a title while its new file is analysed stays.
func TestReplaceMeanwhile(t *testing.T) {
	f, _, old := replaceFixture(t)
	m, err := f.replace(t.Context(), old.ID, "a.wav", sound(t, ".wav", 0, 1, 0, 900), during(func() {
		patched := f.get(old.ID)
		patched.Title = "Renamed"
		if err := f.store.UpdateMedia(t.Context(), patched); err != nil {
			t.Error(err)
		}
	}))
	if err != nil || m.Title != "Renamed" || m.Path == old.Path {
		t.Fatalf("%q %q %v", m.Title, m.Path, err)
	}

	// Deleted meanwhile: nothing comes back.
	_, err = f.replace(t.Context(), old.ID, "a.wav", sound(t, ".wav", 0, 1, 0, 901), during(func() {
		defer f.lib.LockTitle(old.ID)()
		now := f.get(old.ID)
		if err := f.lib.DeleteFile(t.Context(), now); err != nil {
			t.Error(err)
		}
		if err := f.store.DeleteMedia(t.Context(), old.ID); err != nil {
			t.Error(err)
		}
	}))
	if !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("deleted title: %v", err)
	}
	if files := f.files("music"); len(files) != 0 {
		t.Errorf("files left: %v", files)
	}
}

// A check knows further files of a title by their name, and a title whose file
// is gone can get another one.
func TestReplaceAndCheck(t *testing.T) {
	f, l, old := replaceFixture(t)
	m, err := f.replace(t.Context(), old.ID, "a.wav", sound(t, ".wav", 0, 1, 0, 900))
	if err != nil {
		t.Fatal(err)
	}
	other := f.location("other")
	if err := os.Rename(f.path(m), filepath.Join(f.media, "other", m.Path)); err != nil {
		t.Fatal(err)
	}
	f.check(l)
	f.check(other)
	if moved := f.get(m.ID); moved.LocationID != other.ID || moved.State != storage.StateReady {
		t.Errorf("after moving: %s in %s", moved.State, moved.LocationID)
	}

	if err := os.Remove(filepath.Join(f.media, "other", m.Path)); err != nil {
		t.Fatal(err)
	}
	f.check(other)
	if state := f.get(m.ID).State; state != storage.StateMissing {
		t.Fatalf("state %s", state)
	}
	if m, err = f.replace(t.Context(), m.ID, "b.wav", sound(t, ".wav", 0, 1, 0, 901)); err != nil || m.State != storage.StateReady {
		t.Fatalf("missing title: %s %v", m.State, err)
	}
}
