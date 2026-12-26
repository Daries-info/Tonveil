package autodj

import (
	"testing"
	"time"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream"
)

// replaced gives a title another file, as far as the AutoDJ can tell.
func (f *fixture) replaced(m storage.Media) storage.Media {
	f.t.Helper()
	m.Checksum, m.Path = append([]byte("new "), m.Checksum...), "new-"+m.Path
	if err := f.store.UpdateMedia(f.t.Context(), m); err != nil {
		f.t.Fatal(err)
	}
	return m
}

// A position saved in one file means nothing in another.
func TestReplacedFileIsNotResumed(t *testing.T) {
	f := newFixture(t)
	a, b := f.title("a", time.Minute), f.title("b", time.Minute)
	f.base(false, a, b)
	fd := f.feeder()
	p := f.start(fd)
	// The title on air keeps the checksum of the file it plays.
	f.replaced(a)
	f.report(fd, stream.StreamStopping, p, 40*time.Second)

	if p = f.start(f.feeder()); p.resumed || p.meta.info.Offset != 0 {
		t.Errorf("resumed %s at %s", p.meta.info.Title, p.meta.info.Offset)
	}
}

// A title that waits to go on is chosen again once its file is replaced.
func TestReplacedWhileWaitingToResume(t *testing.T) {
	f := newFixture(t)
	a, b := f.title("a", time.Minute), f.title("b", time.Minute)
	f.base(false, a, b)
	fd := f.feeder()
	p := f.start(fd)
	f.report(fd, stream.StreamStopping, p, 40*time.Second)

	fd = f.feeder()
	if p = f.prepare(fd); p == nil || !p.resumed {
		t.Fatal("nothing to resume")
	}
	fd.stale, fd.reload = true, true
	if again := f.prepare(fd); again != p {
		t.Error("chosen again although its file is the same")
	}
	f.replaced(a)
	fd.stale, fd.reload = true, true
	if again := f.prepare(fd); again == nil || again == p || again.resumed || again.meta.info.Offset != 0 {
		t.Errorf("after the replacement: %+v", again)
	}
}

// A file that would not play does not keep its successor from playing.
func TestBlockIsPerFile(t *testing.T) {
	f := newFixture(t)
	a := f.title("a", time.Minute)
	fd := f.feeder()
	fd.failTitle(a.ID, a.Checksum, "broken")
	if fd.usable(a) {
		t.Error("the broken file is usable")
	}
	if !fd.usable(f.replaced(a)) {
		t.Error("the new file is blocked")
	}
}
