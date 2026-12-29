package autodj

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream"
)

// monday is 3 June 2030, at a time of day in UTC, the zone of the test stream.
func monday(hour, minute int) time.Time { return time.Date(2030, 6, 3, hour, minute, 0, 0, time.UTC) }

// titles stores titles of one length.
func (f *fixture) titles(length time.Duration, names ...string) []storage.Media {
	f.t.Helper()
	list := make([]storage.Media, len(names))
	for i, name := range names {
		list[i] = f.title(name, length)
	}
	return list
}

// list creates a playlist of titles.
func (f *fixture) list(name string, shuffle bool, media []storage.Media) uuid.UUID {
	f.t.Helper()
	ctx := f.t.Context()
	list, err := f.store.CreatePlaylist(ctx, storage.Playlist{Name: name, Kind: storage.KindTracks, Shuffle: shuffle})
	if err != nil {
		f.t.Fatal(err)
	}
	ids := make([]uuid.UUID, len(media))
	for i, m := range media {
		ids[i] = m.ID
	}
	if len(ids) > 0 {
		if err := f.store.InTx(ctx, func(q storage.Queries) error { return q.InsertItems(ctx, list.ID, ids, -1) }); err != nil {
			f.t.Fatal(err)
		}
	}
	return list.ID
}

func (f *fixture) useBase(list uuid.UUID) { f.stream.BasePlaylistID = &list }

func (f *fixture) schedule(playlist uuid.UUID, w storage.TimeWindow, change ...func(*storage.Schedule)) storage.Schedule {
	f.t.Helper()
	s := storage.Schedule{
		StreamID: f.stream.ID, Name: "s", PlaylistID: playlist, Priority: 50, Enabled: true, Repeat: true, TimeWindow: w,
	}
	for _, c := range change {
		c(&s)
	}
	s, err := f.store.CreateSchedule(f.t.Context(), s)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

// inserted creates an insert whose counters start at since.
func (f *fixture) inserted(playlist uuid.UUID, since time.Time, i storage.Insert) storage.Insert {
	f.t.Helper()
	i.StreamID, i.Name, i.PlaylistID, i.Enabled = f.stream.ID, "i", playlist, true
	if i.Priority == 0 {
		i.Priority = 50
	}
	if i.Count == 0 {
		i.Count = 1
	}
	i, err := f.store.CreateInsert(f.t.Context(), i)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.store.SaveInsertState(f.t.Context(), storage.InsertState{InsertID: i.ID, Since: since}); err != nil {
		f.t.Fatal(err)
	}
	return i
}

// run plays titles one after the other and returns their names.
func (f *fixture) run(fd *driven, n int) string {
	f.t.Helper()
	var got []string
	for range n {
		got = append(got, f.play(fd).meta.info.Title)
	}
	return strings.Join(got, " ")
}

// changed tells a feeder that something was changed through the API.
func changed(fd *driven) {
	fd.stale, fd.reload = true, true
	fd.backoff, fd.retryAt, fd.failedWant = 0, time.Time{}, ""
}

func expect(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("played %q, want %q", got, want)
	}
}

func TestSimulatedWeek(t *testing.T) {
	f := newFixture(t)
	f.useBase(f.list("base", false, f.titles(50*time.Minute, "b1", "b2", "b3")))
	f.schedule(f.list("drive", false, f.titles(50*time.Minute, "d1", "d2")), hours(7, 9, 1, 2, 3, 4, 5))
	f.schedule(f.list("night", false, f.titles(50*time.Minute, "n1", "n2", "n3")), hours(22, 2))
	fd := f.feeder()
	fd.at = monday(0, 0)
	seen := map[byte]int{}
	for fd.at.Before(monday(0, 0).AddDate(0, 0, 7)) {
		at := fd.at
		p := f.play(fd)
		want := byte('b')
		switch weekend := at.Weekday() == time.Saturday || at.Weekday() == time.Sunday; {
		case !weekend && (at.Hour() == 7 || at.Hour() == 8):
			want = 'd'
		case at.Hour() >= 22 || at.Hour() < 2:
			want = 'n'
		}
		if got := p.meta.info.Title[0]; got != want {
			t.Fatalf("%s at %s, want a title of %c", p.meta.info.Title, at.Format("Mon 15:04"), want)
		}
		seen[want]++
	}
	if seen['b'] == 0 || seen['d'] == 0 || seen['n'] == 0 {
		t.Errorf("not every programme ran: %v", seen)
	}
}

// Where a playlist in order begins and what follows its end.
func TestScheduleInOrder(t *testing.T) {
	// The window from 10 to 11 takes three titles.
	days := func(t *testing.T, names []string, change func(*storage.Schedule)) (string, string) {
		f := newFixture(t)
		f.useBase(f.list("base", false, f.titles(20*time.Minute, "x")))
		f.schedule(f.list("show", false, f.titles(20*time.Minute, names...)), hours(10, 11), change)
		fd := f.feeder()
		fd.at = monday(10, 0)
		first := f.run(fd, 3)
		fd = f.feeder() // the server was restarted
		fd.at = monday(10, 0).AddDate(0, 0, 1)
		return first, f.run(fd, 3)
	}
	for name, c := range map[string]struct {
		names         []string
		fromStart     bool
		repeat        bool
		first, second string
	}{
		"continues":   {[]string{"a", "b", "c", "d"}, false, true, "a b c", "d a b"},
		"starts over": {[]string{"a", "b", "c", "d"}, true, true, "a b c", "a b c"},
		"once":        {[]string{"a", "b"}, true, false, "a b x", "a b x"},
	} {
		t.Run(name, func(t *testing.T) {
			first, second := days(t, c.names, func(s *storage.Schedule) { s.FromStart, s.Repeat = c.fromStart, c.repeat })
			expect(t, first, c.first)
			expect(t, second, c.second)
		})
	}
}

// "Once" where the playlist continues: every entry once, from where it is.
func TestOnceFromTheMiddle(t *testing.T) {
	f := newFixture(t)
	f.useBase(f.list("base", false, f.titles(20*time.Minute, "x")))
	show := f.list("show", false, f.titles(20*time.Minute, "a", "b", "c", "d"))
	f.schedule(show, hours(10, 12), func(s *storage.Schedule) { s.Repeat = false })
	items, err := f.store.PlaylistItems(t.Context(), show)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.SavePosition(t.Context(), f.stream.ID, show,
		storage.PlaylistPosition{ItemID: items[1].ID, Position: 1}); err != nil {
		t.Fatal(err)
	}
	fd := f.feeder()
	fd.at = monday(10, 0)
	expect(t, f.run(fd, 2), "c d")
	fd = f.feeder() // the run survives a restart
	fd.at = monday(10, 40)
	expect(t, f.run(fd, 4), "a b x x")
}

// A schedule moved to later the same day, or given another playlist, runs anew.
func TestMovedScheduleStartsOver(t *testing.T) {
	f := newFixture(t)
	f.useBase(f.list("base", false, f.titles(20*time.Minute, "x")))
	s := f.schedule(f.list("show", false, f.titles(20*time.Minute, "a", "b")), hours(10, 11),
		func(s *storage.Schedule) { s.FromStart, s.Repeat = true, false })
	fd := f.feeder()
	fd.at = monday(10, 0)
	expect(t, f.run(fd, 3), "a b x")

	update := func() {
		t.Helper()
		if err := f.store.UpdateSchedule(t.Context(), s); err != nil {
			t.Fatal(err)
		}
		changed(fd)
		fd.drop()
	}
	s.TimeWindow = hours(18, 19)
	update()
	fd.at = monday(18, 0)
	expect(t, f.run(fd, 3), "a b x")

	s.PlaylistID = f.list("other", false, f.titles(20*time.Minute, "c", "d"))
	update()
	fd.at = monday(18, 0)
	expect(t, f.run(fd, 3), "c d x")
}

func TestScheduleAndBaseShareTheirPlace(t *testing.T) {
	f := newFixture(t)
	list := f.list("both", false, f.titles(30*time.Minute, "a", "b", "c", "d"))
	f.useBase(list)
	f.schedule(list, hours(10, 11))
	fd := f.feeder()
	fd.at = monday(9, 30)
	expect(t, f.run(fd, 4), "a b c d")
}

// A title is chosen for when it will start, not for when it is prepared.
func TestChosenForItsStart(t *testing.T) {
	f := newFixture(t)
	f.useBase(f.list("base", false, f.titles(30*time.Minute, "x", "y")))
	f.schedule(f.list("show", false, f.titles(20*time.Minute, "a", "b")), hours(10, 11))
	fd := f.feeder()
	fd.at = monday(9, 45)
	f.start(fd)
	if next := f.prepare(fd); next == nil || next.meta.info.Title != "a" {
		t.Fatalf("prepared %v for 10:15", next)
	}
	// A schedule added while the title plays counts for the next one.
	f.schedule(f.list("special", false, f.titles(20*time.Minute, "s")), hours(10, 11),
		func(s *storage.Schedule) { s.Priority = 90 })
	changed(fd)
	if next := f.prepare(fd); next == nil || next.meta.info.Title != "s" {
		t.Fatalf("prepared %v after the change", next)
	}
}

func TestInsertsBetweenSongs(t *testing.T) {
	f := newFixture(t)
	f.useBase(f.list("base", false, f.titles(3*time.Minute, "s")))
	jingles := f.list("jingles", false, f.titles(time.Minute, "j1", "j2", "j3"))
	f.inserted(jingles, monday(10, 0), storage.Insert{EverySongs: num(2), Count: 2})
	fd := f.feeder()
	fd.at = monday(10, 0)
	expect(t, f.run(fd, 10), "s s j1 j2 s s j3 j1 s s")
}

// An insert with nothing to play neither blocks another one nor makes the
// AutoDJ choose without end.
func TestEmptyInsert(t *testing.T) {
	f := newFixture(t)
	f.useBase(f.list("base", false, f.titles(3*time.Minute, "s")))
	f.inserted(f.list("none", false, nil), monday(10, 0), storage.Insert{EverySongs: num(1), Priority: 90})
	f.inserted(f.list("jingles", false, f.titles(time.Minute, "j")), monday(10, 0), storage.Insert{EverySongs: num(1)})
	fd := f.feeder()
	fd.at = monday(10, 0)
	expect(t, f.run(fd, 4), "s j s j")

	f.start(fd)
	first := f.prepare(fd)
	if first == nil || f.prepare(fd) != first {
		t.Error("chosen again although nothing changed")
	}
}

// An insert that is due all the time runs once between two titles.
func TestInsertAlwaysDue(t *testing.T) {
	f := newFixture(t)
	f.useBase(f.list("base", false, f.titles(5*time.Minute, "s")))
	f.inserted(f.list("jingles", false, f.titles(2*time.Minute, "j")), monday(10, 0),
		storage.Insert{EveryMinutes: num(1)})
	fd := f.feeder()
	fd.at = monday(10, 0)
	expect(t, f.run(fd, 5), "s j s j s")

	// With nothing else to play it goes on.
	f.useBase(f.list("empty", false, nil))
	changed(fd)
	fd.drop()
	expect(t, f.run(fd, 2), "j j")
}

func TestFixedMinuteRunsOnce(t *testing.T) {
	f := newFixture(t)
	f.useBase(f.list("base", false, f.titles(10*time.Minute, "s")))
	f.inserted(f.list("news", false, f.titles(time.Minute, "n")), monday(9, 50),
		storage.Insert{AtMinutes: []int{0, 30}})
	fd := f.feeder()
	fd.at = monday(9, 55)
	expect(t, f.run(fd, 1), "s")
	p := f.start(fd) // at 10:05
	expect(t, p.meta.info.Title, "n")
	f.report(fd, stream.TrackEnded, p, time.Second) // skipped
	expect(t, f.run(fd, 4), "s s s n")
}

func TestInsertsSurviveARestart(t *testing.T) {
	f := newFixture(t)
	f.useBase(f.list("base", false, f.titles(3*time.Minute, "s")))
	f.inserted(f.list("jingles", false, f.titles(time.Minute, "j1", "j2")), monday(10, 0),
		storage.Insert{EverySongs: num(3)})
	fd := f.feeder()
	fd.at = monday(10, 0)
	expect(t, f.run(fd, 2), "s s")
	fd = f.feeder()
	fd.at = monday(10, 6)
	expect(t, f.run(fd, 2), "s j1")
	fd = f.feeder()
	fd.at = monday(10, 10)
	expect(t, f.run(fd, 4), "s s s j2")
}

func TestDJDropsWhatIsDue(t *testing.T) {
	f := newFixture(t)
	f.useBase(f.list("base", false, f.titles(3*time.Minute, "s")))
	f.inserted(f.list("jingles", false, f.titles(time.Minute, "j")), monday(10, 0), storage.Insert{EverySongs: num(1)})
	fd := f.feeder()
	fd.at = monday(10, 0)
	f.start(fd)
	if next := f.prepare(fd); next == nil || next.meta.info.Title != "j" {
		t.Fatalf("prepared %v", next)
	}
	// Also when the DJ comes in while nothing plays.
	fd.Report(stream.Event{Kind: stream.DJTookOver, At: fd.at})
	fd.at = monday(11, 0)
	expect(t, f.run(fd, 3), "s j s")
}

// brokenFiles cannot open the titles whose path begins with "broken".
type brokenFiles struct{ files }

func (b brokenFiles) Open(ctx context.Context, m storage.Media) (*os.File, func(), error) {
	if strings.HasPrefix(m.Path, "broken") {
		return nil, nil, errors.New("broken")
	}
	return b.files.Open(ctx, m)
}

// Files that do not open are passed over, and the pause they cause ends with
// the first title that does.
func TestBrokenFilesAreNoObstacle(t *testing.T) {
	f := newFixture(t)
	f.service.o.Files = brokenFiles{f.service.o.Files.(files)}
	media := f.titles(10*time.Second, "broken1", "broken2", "broken3", "broken4", "a", "b")
	f.useBase(f.list("base", false, media))
	fd := f.feeder()
	f.start(fd)
	if next := f.prepare(fd); next == nil || next.meta.info.Title != "b" {
		t.Fatalf("after the short title: %v", next)
	}
}

// A title can start before the one before it is recorded as started.
func TestShortTitlesAreAllLogged(t *testing.T) {
	f := newFixture(t)
	// A playlist of one title follows itself.
	f.useBase(f.list("base", false, f.titles(time.Second, "a")))
	fd := f.feeder()
	first, second := f.take(fd), f.take(fd)
	if first.meta.info.PlaybackID == second.meta.info.PlaybackID {
		t.Fatal("two starts with one identifier")
	}
	for _, p := range []*prepared{first, second} {
		f.report(fd, stream.TrackStarted, p, 0)
		f.report(fd, stream.TrackEnded, p, time.Second)
	}
	entries := f.log()
	if len(entries) != 2 || entries[0].PlayedMS != 1000 || entries[1].PlayedMS != 1000 {
		t.Errorf("log: %+v", entries)
	}
}

// The maximum wait ends a title whose programme is over, and only that one.
func TestMaximumWait(t *testing.T) {
	setup := func(t *testing.T) (*fixture, *driven, *[]uuid.UUID) {
		f := newFixture(t)
		f.stream.MaxWaitSeconds = num(60)
		f.useBase(f.list("base", false, f.titles(30*time.Minute, "x", "y")))
		fd := f.feeder()
		fd.at = monday(9, 50)
		cuts := &[]uuid.UUID{}
		fd.cutTitle = func(playback uuid.UUID) bool {
			*cuts = append(*cuts, playback)
			return true
		}
		return f, fd, cuts
	}
	at := func(f *fixture, fd *driven, hour, minute int) {
		fd.at = monday(hour, minute)
		f.prepare(fd)
	}
	show := func(f *fixture) uuid.UUID { return f.list("show", false, f.titles(20*time.Minute, "a")) }

	t.Run("cuts after the wait", func(t *testing.T) {
		f, fd, cuts := setup(t)
		f.schedule(show(f), hours(10, 11))
		p := f.start(fd)
		f.prepare(fd)
		at(f, fd, 10, 0)
		if len(*cuts) != 0 {
			t.Fatal("cut at once")
		}
		// An unrelated change does not start the wait over, nor end it.
		changed(fd)
		at(f, fd, 10, 1)
		at(f, fd, 10, 2)
		if !slices.Equal(*cuts, []uuid.UUID{p.meta.info.PlaybackID}) {
			t.Errorf("cuts %v", *cuts)
		}
	})

	t.Run("cuts when an insert comes first", func(t *testing.T) {
		f, fd, cuts := setup(t)
		f.schedule(show(f), hours(10, 11))
		f.inserted(f.list("news", false, f.titles(time.Minute, "n")), monday(9, 50), storage.Insert{AtMinutes: []int{0}})
		f.start(fd)
		f.prepare(fd)
		at(f, fd, 10, 0)
		at(f, fd, 10, 1)
		if next := f.prepare(fd); len(*cuts) != 1 || next == nil || next.meta.info.Title != "n" {
			t.Errorf("cuts %v before %v", *cuts, next)
		}
	})

	t.Run("never cuts for a change", func(t *testing.T) {
		f, fd, cuts := setup(t)
		f.start(fd)
		f.prepare(fd)
		// A new base playlist, and a schedule that applies already.
		f.useBase(show(f))
		at(f, fd, 9, 55)
		f.schedule(f.list("special", false, f.titles(time.Minute, "s")), hours(9, 11))
		changed(fd)
		at(f, fd, 9, 56)
		at(f, fd, 10, 30)
		if len(*cuts) != 0 {
			t.Errorf("cuts %v", *cuts)
		}
	})

	t.Run("not for the same playlist", func(t *testing.T) {
		f, fd, cuts := setup(t)
		f.schedule(*f.stream.BasePlaylistID, hours(10, 11))
		f.start(fd)
		f.prepare(fd)
		at(f, fd, 10, 0)
		at(f, fd, 10, 5)
		if len(*cuts) != 0 {
			t.Errorf("cuts %v", *cuts)
		}
	})

	t.Run("never an insert", func(t *testing.T) {
		f, fd, cuts := setup(t)
		f.schedule(show(f), hours(10, 11))
		f.inserted(f.list("long", false, f.titles(30*time.Minute, "l")), monday(9, 0), storage.Insert{AtMinutes: []int{0, 30}})
		p := f.start(fd)
		if p.meta.info.Title != "l" {
			t.Fatalf("started %s", p.meta.info.Title)
		}
		f.prepare(fd)
		at(f, fd, 10, 0)
		at(f, fd, 10, 5)
		if len(*cuts) != 0 {
			t.Errorf("cuts %v", *cuts)
		}
	})
}
