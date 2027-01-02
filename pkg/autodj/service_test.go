package autodj

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/storage/storagetest"
	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/utils"
)

// files serves every title from one file.
type files string

func (f files) Open(context.Context, storage.Media) (*os.File, func(), error) {
	file, err := os.Open(string(f))
	if err != nil {
		return nil, nil, err
	}
	return file, func() { _ = file.Close() }, nil
}

type fixture struct {
	t        *testing.T
	store    *storage.Store
	service  *Service
	location uuid.UUID
	stream   storage.Stream
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store, _ := storagetest.New(t)
	ctx := t.Context()
	song := filepath.Join(t.TempDir(), "song.wav")
	out, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=r=48000:d=100", "-ac", "2", song).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	f := &fixture{t: t, store: store}
	f.service = New(Options{Store: store, Files: files(song), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	location, err := store.CreateLocation(ctx, storage.Location{ID: uuid.New(), Name: "music", Path: "music"})
	if err != nil {
		t.Fatal(err)
	}
	f.location = location.ID
	err = store.InTx(ctx, func(q storage.Queries) error {
		var err error
		f.stream, err = q.CreateStream(ctx, storage.Stream{
			Name: "radio", Timezone: "UTC", DJBufferMS: 500, DefaultBitrate: 128, AutoDJEnabled: true,
		}, storage.PortRequest{RangeMin: 8000, RangeMax: 8100, Free: func(int) bool { return true }})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// title stores a ready title of the given length.
func (f *fixture) title(name string, length time.Duration) storage.Media {
	f.t.Helper()
	m, err := f.store.InsertMedia(f.t.Context(), storage.Media{
		LocationID: f.location, Path: name + ".wav", Size: 1, ModifiedAt: time.Now(), Checksum: []byte(name),
		Type: storage.TypeMusic, State: storage.StateReady, Title: name, Artist: "artist " + name,
		Format: "wav", DurationMS: int(length.Milliseconds()),
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return m
}

// base creates the base playlist of the stream.
func (f *fixture) base(shuffle bool, media ...storage.Media) uuid.UUID {
	f.t.Helper()
	ctx := f.t.Context()
	list, err := f.store.CreatePlaylist(ctx, storage.Playlist{Name: "base", Kind: storage.KindTracks, Shuffle: shuffle})
	if err != nil {
		f.t.Fatal(err)
	}
	ids := make([]uuid.UUID, len(media))
	for i, m := range media {
		ids[i] = m.ID
	}
	if err := f.store.InTx(ctx, func(q storage.Queries) error { return q.InsertItems(ctx, list.ID, ids, -1) }); err != nil {
		f.t.Fatal(err)
	}
	f.stream.BasePlaylistID = &list.ID
	return list.ID
}

// feeder is one without its goroutine, so a test drives it step by step, with
// a clock of its own.
type driven struct {
	*feeder
	at time.Time
}

func (f *fixture) feeder() *driven {
	d := &driven{feeder: f.service.newFeeder(f.stream.ID), at: time.Now()}
	d.random = rand.New(rand.NewPCG(1, 2))
	d.now = func() time.Time { return d.at }
	f.t.Cleanup(d.drop)
	return d
}

// ready waits until the prepared title can play; false if there is none.
func ready(fd *driven) bool {
	for range 1000 {
		fd.mu.Lock()
		next := fd.next
		fd.mu.Unlock()
		if next == nil {
			return false
		}
		if ok, failed := next.track.ready(); ok || failed {
			return ok
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

// prepare runs one step of the feeder; nil if it has nothing to offer.
func (f *fixture) prepare(fd *driven) *prepared {
	f.t.Helper()
	fd.drain(f.t.Context())
	fd.prepare(f.t.Context(), f.stream)
	if !ready(fd) {
		return nil
	}
	fd.mu.Lock()
	defer fd.mu.Unlock()
	return fd.next
}

// take hands the prepared title over, as the loop does.
func (f *fixture) take(fd *driven) *prepared {
	f.t.Helper()
	p := f.prepare(fd)
	if p == nil {
		f.t.Fatal("nothing to play")
	}
	track := fd.Take(nil)
	if track == nil {
		f.t.Fatal("the prepared title was not handed over")
	}
	f.t.Cleanup(track.Close)
	return p
}

// start chooses the next title and puts it on air.
func (f *fixture) start(fd *driven) *prepared {
	f.t.Helper()
	p := f.take(fd)
	f.report(fd, stream.TrackStarted, p, 0)
	return p
}

func (f *fixture) report(fd *driven, kind stream.EventKind, p *prepared, played time.Duration) {
	fd.record(f.t.Context(), stream.Event{Kind: kind, Track: p.meta.info, Played: played, At: fd.at})
}

// play puts the next title on air and lets it run to its end.
func (f *fixture) play(fd *driven) *prepared {
	f.t.Helper()
	p := f.start(fd)
	f.prepare(fd) // the next one is chosen while this one plays
	length := p.meta.info.Duration - p.meta.info.Offset
	fd.at = fd.at.Add(length)
	f.report(fd, stream.TrackEnded, p, length)
	p.track.Close()
	return p
}

// log lists the history, oldest first.
func (f *fixture) log() []storage.LogEntry {
	f.t.Helper()
	entries, err := f.store.History(f.t.Context(), f.stream.ID, time.Time{}, time.Now().AddDate(20, 0, 0), 1000)
	if err != nil {
		f.t.Fatal(err)
	}
	slices.Reverse(entries)
	return entries
}

func (f *fixture) plays(m storage.Media) int {
	f.t.Helper()
	plays, err := f.store.LastPlays(f.t.Context(), f.stream.ID, []uuid.UUID{m.ID}, time.Now().AddDate(100, 0, 0))
	if err != nil {
		f.t.Fatal(err)
	}
	return len(plays)
}

func TestOrderedPlaylistKeepsItsPlace(t *testing.T) {
	f := newFixture(t)
	a, b, c := f.title("a", time.Minute), f.title("b", time.Minute), f.title("c", time.Minute)
	f.base(false, a, b, c)
	var got string
	fd := f.feeder()
	for i := range 7 {
		if i == 2 {
			fd = f.feeder() // the server was restarted
		}
		p := f.start(fd)
		got += p.meta.info.Title
		f.report(fd, stream.TrackEnded, p, time.Minute)
	}
	if got != "abcabca" {
		t.Errorf("order %s", got)
	}
}

func TestShuffleDoesNotRepeatTheTitleOnAir(t *testing.T) {
	f := newFixture(t)
	a, b := f.title("a", time.Minute), f.title("b", time.Minute)
	f.base(true, a, b)
	fd := f.feeder()
	p := f.start(fd)
	// The next one is chosen while p is on air and not yet counted.
	for range 10 {
		fd.stale = true
		next := f.prepare(fd)
		if next == nil || next.meta.info.MediaID == p.meta.info.MediaID {
			t.Fatal("the title on air was chosen again, or nothing")
		}
	}
}

func TestPlaysCountAfterThirtySeconds(t *testing.T) {
	f := newFixture(t)
	long, short, skipped := f.title("long", time.Minute), f.title("short", 10*time.Second), f.title("skipped", 10*time.Second)
	f.base(false, long, short, skipped)
	fd := f.feeder()

	p := f.start(fd)
	f.report(fd, stream.TrackProgress, p, 29*time.Second)
	if f.plays(long) != 0 {
		t.Error("counted before 30 s")
	}
	f.report(fd, stream.TrackProgress, p, 30*time.Second)
	f.report(fd, stream.TrackEnded, p, 31*time.Second)
	if f.plays(long) != 1 {
		t.Error("not counted after 30 s")
	}
	p = f.start(fd)
	f.report(fd, stream.TrackEnded, p, 10*time.Second)
	if f.plays(short) != 1 {
		t.Error("a short title played to its end counts")
	}
	p = f.start(fd)
	f.report(fd, stream.TrackEnded, p, 3*time.Second)
	if f.plays(skipped) != 0 {
		t.Error("a skipped title must not count")
	}
	entries := f.log()
	if len(entries) != 3 || entries[0].PlayedMS != 31_000 || entries[2].PlayedMS != 3_000 {
		t.Errorf("log: %+v", entries)
	}
}

func TestResume(t *testing.T) {
	// A clean stop saves with StreamStopping, a crash leaves only the progress
	// report; both continue in the same log entry.
	for name, last := range map[string]stream.EventKind{"stop": stream.StreamStopping, "crash": stream.TrackProgress} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			a, b := f.title("a", time.Minute), f.title("b", time.Minute)
			f.base(false, a, b)
			fd := f.feeder()
			p := f.start(fd)
			f.report(fd, last, p, 40*time.Second)

			fd = f.feeder()
			p = f.start(fd)
			if p.meta.info.MediaID != a.ID || !p.resumed || p.meta.info.Offset != 40*time.Second || p.meta.info.Duration != time.Minute {
				t.Fatalf("resumed %s at %s of %s", p.meta.info.Title, p.meta.info.Offset, p.meta.info.Duration)
			}
			f.report(fd, stream.TrackEnded, p, 20*time.Second)
			if entries := f.log(); len(entries) != 1 || entries[0].PlayedMS != 60_000 {
				t.Errorf("log: %+v", entries)
			}
			if f.plays(a) != 1 {
				t.Error("not counted")
			}
			if p = f.start(fd); p.meta.info.MediaID != b.ID {
				t.Errorf("then %s", p.meta.info.Title)
			}
		})
	}

	t.Run("too long ago", func(t *testing.T) {
		f := newFixture(t)
		ctx := t.Context()
		a, b := f.title("a", time.Minute), f.title("b", time.Minute)
		f.base(false, a, b)
		fd := f.feeder()
		p := f.start(fd)
		f.report(fd, stream.StreamStopping, p, 40*time.Second)
		state, _, err := f.store.Resume(ctx, f.stream.ID)
		if err != nil {
			t.Fatal(err)
		}
		state.SavedAt = time.Now().Add(-resumeWithin - time.Second)
		if err := f.store.SaveResume(ctx, state); err != nil {
			t.Fatal(err)
		}
		if p = f.start(f.feeder()); p.meta.info.MediaID != b.ID || p.resumed {
			t.Errorf("started %s", p.meta.info.Title)
		}
	})

	t.Run("a DJ took over", func(t *testing.T) {
		f := newFixture(t)
		a := f.title("a", time.Minute)
		f.base(false, a)
		fd := f.feeder()
		p := f.start(fd)
		f.report(fd, stream.TrackProgress, p, 40*time.Second)
		f.report(fd, stream.DJTookOver, p, 0)
		if _, found, _ := f.store.Resume(t.Context(), f.stream.ID); found {
			t.Error("the position is still there")
		}
	})
}

func TestCutsDecideWhatPlays(t *testing.T) {
	ms := func(v int) *int { return &v }
	m := storage.Media{DurationMS: 10_000, AudioStartMS: ms(500), AudioEndMS: ms(9_000)}
	for _, c := range []struct {
		start, end *int
		skip       bool
		from, to   int
	}{
		{nil, nil, true, 500, 9_000},
		{nil, nil, false, 0, 10_000},
		{ms(1_000), nil, true, 1_000, 9_000},
		{nil, ms(9_500), true, 500, 9_500},
		{ms(1), ms(2), false, 1, 2},
		{nil, ms(20_000), false, 0, 10_000},
	} {
		m.StartCutMS, m.EndCutMS = c.start, c.end
		from, to := Cuts(m, c.skip)
		if from.Milliseconds() != int64(c.from) || to.Milliseconds() != int64(c.to) {
			t.Errorf("cuts %v %v skip %v: %s to %s", c.start, c.end, c.skip, from, to)
		}
	}
}

// A start cut is neither played time nor lost when a title continues.
func TestStartCutIsNotPlayed(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	a := f.title("a", 100*time.Second)
	cut := 40_000
	a.StartCutMS = &cut
	if err := f.store.UpdateMedia(ctx, a); err != nil {
		t.Fatal(err)
	}
	f.base(false, a)
	fd := f.feeder()
	p := f.start(fd)
	f.report(fd, stream.TrackProgress, p, 10*time.Second)
	if f.plays(a) != 0 || f.log()[0].PlayedMS != 10_000 {
		t.Errorf("after 10 s: %d plays, %d ms", f.plays(a), f.log()[0].PlayedMS)
	}
	state, _, err := f.store.Resume(ctx, f.stream.ID)
	if err != nil || state.PositionMS != 50_000 {
		t.Fatalf("saved position %d (%v), want 50000 in the file", state.PositionMS, err)
	}
	p = f.start(f.feeder())
	if p.meta.info.Offset != 10*time.Second || p.meta.info.Duration != 60*time.Second {
		t.Errorf("continues at %s of %s", p.meta.info.Offset, p.meta.info.Duration)
	}
}

func TestTooSmallPlaylistIsReportedOnce(t *testing.T) {
	f := newFixture(t)
	f.service.o.Hub = utils.NewHub()
	events := f.service.o.Hub.Subscribe(uuid.Nil, nil)
	a, b := f.title("a", time.Minute), f.title("b", time.Minute)
	f.base(true, a, b)
	fd := f.feeder()
	// Both are locked for a day after their first play.
	for range 6 {
		p := f.start(fd)
		f.report(fd, stream.TrackEnded, p, time.Minute)
	}
	reports := 0
	for len(events.Events) > 0 {
		if e := <-events.Events; e.Type == "error" && e.Data["code"] == "playlist_too_small" {
			reports++
		}
	}
	if reports != 1 {
		t.Errorf("reported %d times", reports)
	}
}

// slowFiles holds every title back until the gate opens.
type slowFiles struct {
	files
	entered, gate chan struct{}
}

func (s slowFiles) Open(ctx context.Context, m storage.Media) (*os.File, func(), error) {
	s.entered <- struct{}{}
	<-s.gate
	return s.files.Open(ctx, m)
}

// A change makes the AutoDJ choose again, but the title prepared before stays
// ready until the new one can play.
func TestChangeNeverLeavesAGap(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	a, b := f.title("a", time.Minute), f.title("b", time.Minute)
	f.base(false, a)
	fd := f.feeder()
	title := func() string {
		if !ready(fd) {
			return ""
		}
		info, _ := fd.Next()
		return info.Title
	}
	fd.prepare(ctx, f.stream)
	if got := title(); got != "a" {
		t.Fatalf("prepared %q", got)
	}

	// A changed playlist replaces the prepared title once the new one can play.
	replace := func(media ...storage.Media) {
		t.Helper()
		ids := make([]uuid.UUID, len(media))
		for i, m := range media {
			ids[i] = m.ID
		}
		if err := f.store.InTx(ctx, func(q storage.Queries) error {
			return q.ReplaceItems(ctx, *f.stream.BasePlaylistID, ids)
		}); err != nil {
			t.Fatal(err)
		}
		fd.stale = true
	}
	replace(b)
	fd.prepare(ctx, f.stream)
	if info, ok := fd.Next(); !ok || info.Title != "b" {
		t.Fatalf("after the change: %q %v", info.Title, ok)
	}

	// While a slow file is opened, the old choice can still go on air.
	replace(a)
	plain := f.service.o.Files.(files)
	slow := slowFiles{files: plain, entered: make(chan struct{}), gate: make(chan struct{})}
	f.service.o.Files = slow
	fd.stale = true
	done := make(chan struct{})
	go func() {
		defer close(done)
		fd.prepare(ctx, f.stream)
	}()
	<-slow.entered
	if fd.Take(nil) == nil {
		t.Fatal("nothing to play while the new title is opened")
	}
	close(slow.gate)
	<-done
	// The late choice did not know what went on air, so it is made again.
	if _, ok := fd.Next(); ok {
		t.Error("an outdated choice was kept")
	}
	f.service.o.Files = plain
	fd.prepare(ctx, f.stream)
	if got := title(); got != "a" {
		t.Errorf("then %q", got)
	}

	// With nothing left to choose from, the old choice goes too.
	replace()
	fd.prepare(ctx, f.stream)
	if info, ok := fd.Next(); ok {
		t.Errorf("still prepared: %s", info.Title)
	}
}

type canceledFiles struct{ files }

func (canceledFiles) Open(context.Context, storage.Media) (*os.File, func(), error) {
	return nil, nil, fmt.Errorf("open: %w", context.Canceled)
}

func TestStoppingIsNoFaultOfTheFile(t *testing.T) {
	f := newFixture(t)
	f.base(false, f.title("a", time.Minute))
	f.service.o.Files = canceledFiles{f.service.o.Files.(files)}
	fd := f.feeder()
	fd.prepare(t.Context(), f.stream)
	if len(fd.failed) != 0 {
		t.Errorf("titles marked as unusable: %v", fd.failed)
	}
}

// The example of the specification: 5 days high, 3 medium, 2 high, 6 medium,
// then low again.
func TestPlanDayByDay(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	m := f.title("a", time.Minute)
	start := time.Date(2026, 3, 27, 0, 0, 0, 0, time.UTC)
	var ranges []storage.PlanRange
	day := start
	for _, s := range []struct {
		days  int
		level string
	}{{5, "high"}, {3, "medium"}, {2, "high"}, {6, "medium"}} {
		ranges = append(ranges, storage.PlanRange{From: day, To: day.AddDate(0, 0, s.days-1), Level: s.level})
		day = day.AddDate(0, 0, s.days)
	}
	if err := f.store.InTx(ctx, func(q storage.Queries) error { return q.SetRotationPlan(ctx, m.ID, start, ranges) }); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	// Noon in Berlin of each day; the clocks change on 29 March.
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 17 {
		at := time.Date(2026, 3, 27+i, 12, 0, 0, 0, berlin)
		levels, err := f.store.LevelsOn(ctx, dayOf(at, "Europe/Berlin"), []uuid.UUID{m.ID})
		if err != nil {
			t.Fatal(err)
		}
		level := levels[m.ID]
		if level == "" {
			level = storage.LevelLow
		}
		got.WriteByte(level[0])
	}
	if want := "hhhhhmmmhhmmmmmml"; got.String() != want {
		t.Errorf("levels %s, want %s", got.String(), want)
	}
}

func TestDayFollowsTheZoneOfTheStream(t *testing.T) {
	for _, c := range []struct {
		at, zone, day string
	}{
		{"2026-03-28T22:59:59Z", "Europe/Berlin", "2026-03-28"},
		{"2026-03-28T23:00:00Z", "Europe/Berlin", "2026-03-29"},
		// Summer time: midnight is an hour earlier in UTC.
		{"2026-03-29T21:59:59Z", "Europe/Berlin", "2026-03-29"},
		{"2026-03-29T22:00:00Z", "Europe/Berlin", "2026-03-30"},
		{"2026-10-25T22:59:59Z", "Europe/Berlin", "2026-10-25"},
		{"2026-01-01T03:00:00Z", "America/New_York", "2025-12-31"},
		{"2026-01-01T03:00:00Z", "unknown", "2026-01-01"},
	} {
		at, err := time.Parse(time.RFC3339, c.at)
		if err != nil {
			t.Fatal(err)
		}
		if got := dayOf(at, c.zone).Format(storage.Day); got != c.day {
			t.Errorf("%s in %s: %s, want %s", c.at, c.zone, got, c.day)
		}
	}
}

// With the engine: titles follow each other, are logged once and counted, and
// switching the AutoDJ off lets the title on air end.
func TestWithTheEngine(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	a, b := f.title("a", time.Second), f.title("b", 2*time.Second)
	f.base(false, a, b)
	if err := f.store.InTx(ctx, func(q storage.Queries) error {
		next := f.stream
		_, err := q.UpdateStream(ctx, f.stream, next, storage.PortRequest{
			DJ: f.stream.DJPort, Listener: f.stream.ListenerPort, RangeMin: 8000, RangeMax: 8100,
			Free: func(int) bool { return true },
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	engine := stream.New(stream.Options{
		Store: f.store, Bind: "127.0.0.1", AutoDJ: f.service,
		Settings: func() storage.Settings { return storage.Settings{} },
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	defer engine.Close()
	run := f.stream
	run.DJPort, run.ListenerPort = 0, 0 // any free ports
	if err := engine.Start(ctx, run, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	wait := func(what string, done func() bool) {
		t.Helper()
		for range 200 {
			if done() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("waited too long for %s: %+v", what, f.log())
	}
	wait("three titles", func() bool { return len(f.log()) == 3 })
	f.stream.AutoDJEnabled = false
	if err := f.store.InTx(ctx, func(q storage.Queries) error {
		_, err := q.UpdateStream(ctx, f.stream, f.stream, storage.PortRequest{
			DJ: f.stream.DJPort, Listener: f.stream.ListenerPort, RangeMin: 8000, RangeMax: 8100,
			Free: func(int) bool { return true },
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	engine.Reconcile(ctx, f.stream.ID)
	f.service.Changed()
	if status := engine.Status(run); status.Program != stream.ProgramAutoDJ {
		t.Errorf("the title on air was cut off: %s", status.Program)
	}
	wait("silence", func() bool { return engine.Status(run).Program == stream.ProgramSilence })
	entries := f.log()
	if len(entries) != 3 {
		t.Fatalf("log: %+v", entries)
	}
	for i, want := range []struct {
		title  string
		played int
	}{{"a", 1000}, {"b", 2000}, {"a", 1000}} {
		if e := entries[i]; e.Title != want.title || e.PlayedMS != want.played {
			t.Errorf("entry %d: %s for %d ms", i, e.Title, e.PlayedMS)
		}
	}
	if f.plays(a) != 1 || f.plays(b) != 1 {
		t.Error("short titles played to the end count")
	}
}

// The entry of a DJ ends when the DJ goes off air, not when something follows.
func TestDJEntryEndsWithTheDJ(t *testing.T) {
	f := newFixture(t)
	fd := f.feeder()
	record := func(e stream.Event) {
		e.At = fd.at
		fd.record(t.Context(), e)
	}
	record(stream.Event{Kind: stream.DJTitle, Title: "song", DJName: "Anna"})
	fd.at = fd.at.Add(3 * time.Second)
	record(stream.Event{Kind: stream.DJEnded})
	fd.at = fd.at.Add(15 * time.Second)
	record(stream.Event{Kind: stream.StreamStopping})

	entries := f.log()
	if len(entries) != 1 || entries[0].PlayedMS != 3000 {
		t.Errorf("log: %+v", entries)
	}
}

// The history keeps the type a title had when it was on air.
func TestHistoryKeepsTheMediaType(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	song, jingle := f.title("song", time.Minute), f.title("jingle", time.Minute)
	jingle.Type = storage.TypeJingle
	if err := f.store.UpdateMedia(ctx, jingle); err != nil {
		t.Fatal(err)
	}
	f.base(false, song, jingle)
	f.service.o.Hub = utils.NewHub()
	events := f.service.o.Hub.Subscribe(uuid.Nil, nil)
	fd := f.feeder()
	// The title on air and the event name the type, too.
	for _, want := range []string{storage.TypeMusic, storage.TypeJingle} {
		if got := f.play(fd).track.Info().MediaType; got != want {
			t.Errorf("on air: %s, want %s", got, want)
		}
	}
	var announced []any
	for len(events.Events) > 0 {
		if e := <-events.Events; e.Type == "track.started" {
			announced = append(announced, e.Data["media_type"])
		}
	}
	if len(announced) != 2 || announced[0] != storage.TypeMusic || announced[1] != storage.TypeJingle {
		t.Errorf("events: %v", announced)
	}
	fd.record(ctx, stream.Event{Kind: stream.DJTitle, Title: "live", DJName: "Anna", At: fd.at})

	song.Type = storage.TypeOther
	if err := f.store.UpdateMedia(ctx, song); err != nil {
		t.Fatal(err)
	}
	if err := f.store.DeleteMedia(ctx, jingle.ID); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range f.log() {
		kind := "-"
		if e.MediaType != nil {
			kind = *e.MediaType
		}
		got = append(got, kind)
	}
	if want := []string{"music", "jingle", "-"}; !slices.Equal(got, want) {
		t.Errorf("types: %v, want %v", got, want)
	}
}
