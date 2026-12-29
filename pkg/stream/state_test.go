package stream

// The table of states of the DJ place, checked block by block with a simulated
// clock. Titles are positive constants, the DJ sends a negative one, so every
// frame on air tells where it came from.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/utils"
)

type fakeTrack struct {
	number, left, total int
	closed              bool
	// noBlend marks a jingle; the length is known once finalAt frames are
	// left, always if that is 0.
	noBlend bool
	finalAt int
}

func (t *fakeTrack) Info() TrackInfo {
	name := fmt.Sprintf("title %d", t.number)
	return TrackInfo{
		PlaybackID: titleID(t.number), Title: name, Display: name, Duration: audio.Duration(t.total), Blend: !t.noBlend,
	}
}

func (t *fakeTrack) Read(out []float32) (int, bool) {
	n := min(len(out)/audio.Channels, t.left)
	for i := range n * audio.Channels {
		out[i] = float32(t.number) / 10
	}
	t.left -= n
	return n, t.left == 0
}

func (t *fakeTrack) Left() (int, bool) { return t.left, t.finalAt == 0 || t.left <= t.finalAt }
func (t *fakeTrack) Close()            { t.closed = true }

// titleID is the playback identifier of the title with this number.
func titleID(number int) uuid.UUID { return uuid.UUID{15: byte(number)} }

type fakeFeeder struct {
	tracks []*fakeTrack
	taken  int
	events []Event
}

func (f *fakeFeeder) Take(accept func(TrackInfo) bool) Track {
	if f.taken == len(f.tracks) || (accept != nil && !accept(f.tracks[f.taken].Info())) {
		return nil
	}
	f.taken++
	return f.tracks[f.taken-1]
}

func (f *fakeFeeder) Next() (TrackInfo, bool) {
	if f.taken == len(f.tracks) {
		return TrackInfo{}, false
	}
	return f.tracks[f.taken].Info(), true
}

func (f *fakeFeeder) Report(e Event) { f.events = append(f.events, e) }
func (f *fakeFeeder) Close()         {}

// add queues titles of the given lengths.
func (f *fakeFeeder) add(lengths ...time.Duration) {
	for _, d := range lengths {
		n := audio.Frames(d)
		f.tracks = append(f.tracks, &fakeTrack{number: len(f.tracks) + 1, left: n, total: n})
	}
}

type rig struct {
	t      *testing.T
	s      *Stream
	feeder *fakeFeeder
	// sending are the connections that deliver audio.
	sending map[*Session]bool
	out     []float32 // left channel of everything on air
	// stop ends the stream; the end of the test calls it too.
	stop func()
}

var (
	anna = storage.DJ{ID: uuid.New(), DisplayName: "Anna"}
	bert = storage.DJ{ID: uuid.New(), DisplayName: "Bert"}
)

const grace = 20 * time.Second

// newRig runs a stream inside the bubble of the test.
func newRig(t *testing.T, change ...func(*storage.Stream)) *rig {
	t.Helper()
	e := New(Options{
		Hub:      utils.NewHub(),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Settings: func() storage.Settings { return storage.Settings{} },
	})
	st := storage.Stream{
		ID: uuid.New(), Name: "radio", AutoDJEnabled: true,
		GraceSeconds: int(grace / time.Second), DJBufferMS: 500,
	}
	for _, c := range change {
		c(&st)
	}
	r := &rig{t: t, s: newStream(e, st), feeder: &fakeFeeder{}, sending: map[*Session]bool{}}
	r.s.feeder = r.feeder
	go r.s.loop()
	r.stop = sync.OnceFunc(r.s.shutdown)
	t.Cleanup(r.stop)
	// Act between two blocks, never at the same moment.
	time.Sleep(audio.BlockDuration / 2)
	synctest.Wait()
	return r
}

// run lets time pass, block by block.
func (r *rig) run(d time.Duration) {
	signal := make([]float32, audio.BlockSamples)
	for i := range signal {
		signal[i] = -0.5
	}
	for range int(d / audio.BlockDuration) {
		for session, on := range r.sending {
			if on {
				if err := session.Write(signal); err != nil {
					r.t.Fatal(err)
				}
			}
		}
		time.Sleep(audio.BlockDuration)
		synctest.Wait()
		r.s.call(func() {
			block := r.s.history[len(r.s.history)-1]
			for i := 0; i < len(block); i += audio.Channels {
				r.out = append(r.out, block[i])
			}
		})
	}
}

// The feeder belongs to the loop of the stream; the test reaches it through
// these.
func (r *rig) add(lengths ...time.Duration) {
	r.s.call(func() { r.feeder.add(lengths...) })
}

func (r *rig) taken() (n int) {
	r.s.call(func() { n = r.feeder.taken })
	return n
}

func (r *rig) events() (events []Event) {
	r.s.call(func() { events = slices.Clone(r.feeder.events) })
	return events
}

func (r *rig) closed(i int) (closed bool) {
	r.s.call(func() { closed = r.feeder.tracks[i].closed })
	return closed
}

// login connects a DJ that sends audio from now on.
func (r *rig) login(dj storage.DJ) *Session {
	r.t.Helper()
	session, err := r.s.Login(context.Background(), dj)
	if err != nil {
		r.t.Fatal(err)
	}
	r.sending[session] = true
	return session
}

func (r *rig) drop(session *Session, signedOff bool) {
	delete(r.sending, session)
	session.Leave(signedOff)
}

func (r *rig) refused(dj storage.DJ, want Code) {
	r.t.Helper()
	if _, err := r.s.Login(context.Background(), dj); !errors.Is(err, want) {
		r.t.Errorf("login: %v, want %s", err, want)
	}
}

func (r *rig) expect(state DJState, program Program) {
	r.t.Helper()
	status := r.s.Status()
	if status.DJ.State != state || status.Program != program {
		r.t.Errorf("state %s, program %s; want %s, %s", status.DJ.State, status.Program, state, program)
	}
}

func kind(v float32) string {
	switch {
	case v < -0.0002:
		return "dj"
	case v > 0.0002:
		return "title"
	}
	return "silence"
}

// segments describes what was on air from the given frame on, as runs of the
// same origin.
func (r *rig) segments(from int) string {
	var out []string
	name, n := "", 0
	flush := func() {
		if n > 0 {
			out = append(out, fmt.Sprintf("%s:%d", name, n))
		}
	}
	for _, v := range r.out[from:] {
		current := kind(v)
		if current == "title" {
			current = fmt.Sprintf("t%d", int(math.Round(float64(v)*10)))
		}
		if current != name {
			flush()
			name, n = current, 0
		}
		n++
	}
	flush()
	return strings.Join(out, " ")
}

// gap reports silence between the first and the last sound from a frame on.
// The very end of a fade is not counted.
func (r *rig) gap(from int) bool {
	quiet, heard := 0, false
	for _, v := range r.out[from:] {
		switch {
		case kind(v) == "silence":
			quiet++
		case heard && quiet > 240:
			return true
		default:
			quiet, heard = 0, true
		}
	}
	return false
}

func simulated(name string, t *testing.T, fn func(t *testing.T)) {
	t.Run(name, func(t *testing.T) { synctest.Test(t, fn) })
}

func TestTitlesFollowWithoutGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		// None of the lengths fills whole blocks.
		lengths := []int{10_000, 7_777, 961, 5_001}
		r.s.call(func() {
			for i, n := range lengths {
				r.feeder.tracks = append(r.feeder.tracks, &fakeTrack{number: i + 1, left: n, total: n})
			}
		})
		r.run(time.Second)
		got := r.segments(0)
		want := "t1:10000 t2:7777 t3:961 t4:5001 silence:"
		if !strings.HasPrefix(got, want) {
			t.Errorf("on air: %s, want %s…", got, want)
		}
		var started, ended int
		for _, e := range r.events() {
			switch e.Kind {
			case TrackStarted:
				started++
			case TrackEnded:
				ended++
				if e.Played != e.Track.Duration {
					t.Errorf("%s: played %s of %s", e.Track.Title, e.Played, e.Track.Duration)
				}
			}
		}
		if started != 4 || ended != 4 {
			t.Errorf("%d started, %d ended", started, ended)
		}
		for i := range lengths {
			if !r.closed(i) {
				t.Errorf("title %d not closed", i+1)
			}
		}
	})
}

// A title that ends exactly with a block leaves no moment without one: a DJ
// logging in then still waits and the title can be skipped.
func TestNoMomentBetweenTitles(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.add(time.Second, time.Minute)
		ended := func() bool {
			return slices.ContainsFunc(r.events(), func(e Event) bool { return e.Kind == TrackEnded })
		}
		for range 100 {
			r.run(audio.BlockDuration)
			r.expect(DJNone, ProgramAutoDJ)
			if ended() {
				break
			}
		}
		if !ended() {
			t.Fatal("the title did not end")
		}
		if r.s.Skip(nil) != nil {
			t.Error("no title to skip")
		}
		r.login(anna)
		r.expect(DJWaiting, ProgramAutoDJ)
	})
}

func TestDJStates(t *testing.T) {
	simulated("connects during silence", t, func(t *testing.T) {
		r := newRig(t)
		r.login(anna)
		r.expect(DJLive, ProgramDJ)
		// The AutoDJ learns of the DJ although no title was on air.
		if !slices.ContainsFunc(r.events(), func(e Event) bool { return e.Kind == DJTookOver }) {
			t.Error("the DJ was not reported")
		}
		r.refused(bert, CodeStreamBusy)
		r.run(time.Second)
		if got := r.segments(0); !strings.Contains(got, "dj:") || r.gap(0) {
			t.Errorf("on air: %s", got)
		}
	})

	simulated("waits for the end of the title", t, func(t *testing.T) {
		r := newRig(t)
		r.add(5*time.Second, time.Minute)
		r.run(time.Second)
		r.login(anna)
		r.expect(DJWaiting, ProgramAutoDJ)
		if left := time.Until(r.s.Status().DJ.OnAirAt); left < 3*time.Second || left > 5*time.Second {
			t.Errorf("on air in %s", left)
		}
		r.refused(bert, CodeStreamBusy)
		r.run(5 * time.Second)
		r.expect(DJLive, ProgramDJ)
		// The DJ follows the title without a single frame between.
		if got := r.segments(0); !strings.HasPrefix(got, "t1:240000 dj:") || r.gap(0) || r.taken() != 1 {
			t.Errorf("on air: %s, %d titles taken", got, r.taken())
		}
		var kinds []EventKind
		for _, e := range r.events() {
			kinds = append(kinds, e.Kind)
		}
		if want := []EventKind{TrackStarted, TrackEnded, DJTookOver, DJTitle}; !slices.Equal(kinds, want) {
			t.Errorf("events %v, want %v", kinds, want)
		}
	})

	simulated("sends only shortly after the end of the title", t, func(t *testing.T) {
		r := newRig(t)
		r.add(3*time.Second, time.Minute)
		r.run(time.Second)
		session := r.login(anna)
		r.sending[session] = false
		r.run(3 * time.Second)
		r.expect(DJWaiting, ProgramAutoDJ)
		r.sending[session] = true
		r.run(3 * time.Second)
		r.expect(DJLive, ProgramDJ)
		if r.taken() != 2 || r.gap(0) {
			t.Errorf("on air: %s", r.segments(0))
		}
	})

	simulated("sends too late and waits for the next end", t, func(t *testing.T) {
		r := newRig(t)
		r.add(3*time.Second, 12*time.Second)
		r.run(time.Second)
		session := r.login(anna)
		r.sending[session] = false
		r.run(9 * time.Second)
		r.sending[session] = true
		r.run(time.Second)
		r.expect(DJWaiting, ProgramAutoDJ)
		r.run(6 * time.Second)
		r.expect(DJLive, ProgramDJ)
	})

	simulated("is put on air at once", t, func(t *testing.T) {
		r := newRig(t)
		r.add(time.Minute)
		r.run(time.Second)
		r.login(anna)
		r.run(time.Second)
		if r.s.OnAir(nil) != nil {
			t.Fatal("no waiting DJ")
		}
		r.run(1100 * time.Millisecond)
		r.expect(DJLive, ProgramDJ)
		if r.gap(0) || !r.closed(0) {
			t.Errorf("on air: %s", r.segments(0))
		}
		if r.s.OnAir(nil) == nil {
			t.Error("a DJ on air is not waiting")
		}
	})

	simulated("waits no longer than allowed", t, func(t *testing.T) {
		wait := 2
		r := newRig(t, func(st *storage.Stream) { st.MaxWaitSeconds = &wait })
		r.add(time.Minute)
		r.run(time.Second)
		r.login(anna)
		r.run(1500 * time.Millisecond)
		r.expect(DJWaiting, ProgramAutoDJ)
		r.run(1700 * time.Millisecond)
		r.expect(DJLive, ProgramDJ)
	})

	simulated("skip ends the title for a waiting DJ", t, func(t *testing.T) {
		r := newRig(t)
		r.add(time.Minute, time.Minute)
		r.run(time.Second)
		r.login(anna)
		r.run(time.Second)
		if r.s.Skip(nil) != nil {
			t.Fatal("no title")
		}
		r.run(400 * time.Millisecond)
		r.expect(DJLive, ProgramDJ)
		if r.taken() != 1 || r.gap(0) {
			t.Errorf("on air: %s", r.segments(0))
		}
	})

	simulated("skip goes to the next title", t, func(t *testing.T) {
		r := newRig(t)
		r.add(time.Minute, time.Minute)
		r.run(time.Second)
		r.s.Skip(nil)
		r.run(400 * time.Millisecond)
		r.expect(DJNone, ProgramAutoDJ)
		if r.taken() != 2 || r.gap(0) {
			t.Errorf("on air: %s", r.segments(0))
		}
	})

	simulated("a waiting DJ leaves", t, func(t *testing.T) {
		r := newRig(t)
		r.add(time.Minute, time.Minute)
		r.run(time.Second)
		r.drop(r.login(anna), false)
		r.expect(DJNone, ProgramAutoDJ)
		// The place is free and no title was used up.
		r.login(bert)
		r.expect(DJWaiting, ProgramAutoDJ)
		if r.taken() != 1 {
			t.Errorf("%d titles taken", r.taken())
		}
	})

	simulated("logs in again while waiting", t, func(t *testing.T) {
		r := newRig(t)
		r.add(5 * time.Second)
		r.run(time.Second)
		first := r.login(anna)
		delete(r.sending, first)
		second := r.login(anna)
		select {
		case <-first.Kicked():
			if first.Code() != CodeReplaced {
				t.Errorf("code %s", first.Code())
			}
		default:
			t.Error("the old connection is still there")
		}
		r.expect(DJWaiting, ProgramAutoDJ)
		if second.Initial().State != DJWaiting {
			t.Errorf("told %s", second.Initial().State)
		}
	})

	simulated("signs off", t, func(t *testing.T) {
		r := newRig(t)
		session := r.login(anna)
		r.run(2 * time.Second)
		r.add(time.Minute)
		r.run(time.Second)
		r.expect(DJLive, ProgramDJ)
		start := len(r.out)
		r.drop(session, true)
		r.run(time.Second)
		r.expect(DJNone, ProgramAutoDJ)
		// The rest of the buffer plays, then the title, without a gap.
		if got := r.segments(start); !strings.HasPrefix(got, "dj:") || !strings.Contains(got, "t1:") || r.gap(start) {
			t.Errorf("on air: %s", got)
		}
		r.login(bert)
	})

	simulated("loses the connection and comes back", t, func(t *testing.T) {
		r := newRig(t)
		session := r.login(anna)
		r.run(2 * time.Second)
		r.add(time.Minute, time.Minute)
		start := len(r.out)
		r.drop(session, false)
		r.run(2 * time.Second)
		r.expect(DJGrace, ProgramAutoDJ)
		if r.gap(start) {
			t.Errorf("on air: %s", r.segments(start))
		}
		r.refused(bert, CodeSlotReserved)
		if r.s.OnAir(nil) == nil {
			t.Error("nobody is connected")
		}

		// Flapping does not use up titles: the same one goes on.
		for range 3 {
			session = r.login(anna)
			r.expect(DJStalled, ProgramAutoDJ)
			r.run(2 * time.Second)
			r.expect(DJStalled, ProgramAutoDJ)
			r.run(3 * time.Second)
			r.expect(DJLive, ProgramDJ)
			r.drop(session, false)
			r.run(2 * time.Second)
			r.expect(DJGrace, ProgramAutoDJ)
		}
		if r.taken() != 1 || r.gap(start) {
			t.Errorf("%d titles taken, on air: %s", r.taken(), r.segments(start))
		}
		started := 0
		for _, e := range r.events() {
			if e.Kind == TrackStarted {
				started++
			}
		}
		if started != 1 {
			t.Errorf("the title was reported as started %d times", started)
		}
	})

	simulated("does not come back in time", t, func(t *testing.T) {
		r := newRig(t)
		session := r.login(anna)
		r.run(2 * time.Second)
		r.add(2 * time.Minute)
		r.drop(session, false)
		r.run(grace + time.Second)
		r.expect(DJNone, ProgramAutoDJ)
		r.login(bert)
		r.expect(DJWaiting, ProgramAutoDJ)
	})

	simulated("stalls and recovers", t, func(t *testing.T) {
		r := newRig(t)
		session := r.login(anna)
		r.run(2 * time.Second)
		r.add(time.Minute)
		start := len(r.out)
		r.sending[session] = false
		r.run(2 * time.Second)
		r.expect(DJStalled, ProgramAutoDJ)
		if r.gap(start) {
			t.Errorf("on air: %s", r.segments(start))
		}
		r.refused(bert, CodeStreamBusy)
		r.sending[session] = true
		r.run(5 * time.Second)
		r.expect(DJLive, ProgramDJ)
	})

	simulated("stalls for too long", t, func(t *testing.T) {
		r := newRig(t)
		session := r.login(anna)
		r.run(2 * time.Second)
		r.add(time.Minute)
		r.sending[session] = false
		r.run(grace + time.Second)
		r.expect(DJNone, ProgramAutoDJ)
		select {
		case <-session.Kicked():
			if session.Code() != CodeNoAudio {
				t.Errorf("code %s", session.Code())
			}
		default:
			t.Error("still connected")
		}
		// A lost connection later must not reserve the place again.
		r.drop(session, false)
		r.expect(DJNone, ProgramAutoDJ)
	})

	simulated("never sends", t, func(t *testing.T) {
		r := newRig(t)
		session := r.login(anna)
		r.sending[session] = false
		r.run(grace + time.Second)
		r.expect(DJNone, ProgramSilence)
		if session.Code() != CodeNoAudio {
			t.Errorf("code %s", session.Code())
		}
	})

	simulated("stays on air when there is nothing else", t, func(t *testing.T) {
		r := newRig(t)
		session := r.login(anna)
		r.run(2 * time.Second)
		r.sending[session] = false
		r.run(5 * time.Second)
		r.expect(DJLive, ProgramDJ)
		r.sending[session] = true
		r.run(time.Second)
		if got := r.segments(len(r.out) - 960); got != "dj:960" {
			t.Errorf("after the gap: %s", got)
		}
	})

	simulated("is disconnected by the API", t, func(t *testing.T) {
		r := newRig(t)
		session := r.login(anna)
		r.run(2 * time.Second)
		r.add(time.Minute)
		start := len(r.out)
		r.s.call(func() { r.s.kickSlot(CodeBlocked, time.Minute) })
		delete(r.sending, session)
		r.run(time.Second)
		// No grace period, and the title starts at once.
		r.expect(DJNone, ProgramAutoDJ)
		if got := r.segments(start); !strings.HasPrefix(got, "t1:") {
			t.Errorf("on air: %s", got)
		}
		r.refused(anna, CodeBlocked)
		r.login(bert)
	})

	simulated("is disconnected while waiting", t, func(t *testing.T) {
		r := newRig(t)
		r.add(time.Minute, time.Minute)
		r.run(time.Second)
		session := r.login(anna)
		r.s.call(func() { r.s.kickSlot(CodeBlocked, 0) })
		delete(r.sending, session)
		r.run(time.Second)
		r.expect(DJNone, ProgramAutoDJ)
		if r.taken() != 1 || r.gap(0) {
			t.Errorf("the title was interrupted: %s", r.segments(0))
		}
	})
}

// A short grace period does not cut off a DJ whose buffer is still filling, and
// one who sends nothing has the buffer and ten seconds.
func TestShortGrace(t *testing.T) {
	for _, c := range []struct{ grace, buffer int }{{1, 2000}, {2, 5000}, {0, 2000}} {
		simulated(fmt.Sprintf("grace %d s, buffer %d ms", c.grace, c.buffer), t, func(t *testing.T) {
			change := func(st *storage.Stream) { st.GraceSeconds, st.DJBufferMS = c.grace, c.buffer }
			r := newRig(t, change)
			session := r.login(anna)
			r.run(20 * time.Second)
			r.expect(DJLive, ProgramDJ)
			r.drop(session, true)
			r.run(10 * time.Second)

			session = r.login(anna)
			r.sending[session] = false
			limit := time.Duration(c.buffer)*time.Millisecond + minNoAudio
			r.run(limit - time.Second)
			r.expect(DJLive, ProgramDJ)
			r.run(2 * time.Second)
			r.expect(DJNone, ProgramSilence)
			if session.Code() != CodeNoAudio {
				t.Errorf("code %s", session.Code())
			}
		})
	}
}

// The play history learns when a DJ is off air, and not earlier: a new
// connection of the same DJ goes on with the entry.
func TestDJEnded(t *testing.T) {
	// recorded are the events about the DJ, with the names of the DJs.
	recorded := func(r *rig) string {
		var out []string
		for _, e := range r.events() {
			switch e.Kind {
			case DJTitle:
				out = append(out, e.DJName)
			case DJEnded:
				out = append(out, "off")
			}
		}
		return strings.Join(out, " ")
	}
	check := func(t *testing.T, r *rig, want string) {
		t.Helper()
		if got := recorded(r); got != want {
			t.Errorf("recorded %q, want %q", got, want)
		}
	}
	// Both DJs send the same title.
	start := func(r *rig, dj storage.DJ) *Session {
		session := r.login(dj)
		session.Title("song")
		r.run(2 * time.Second)
		return session
	}

	simulated("lost connection in silence", t, func(t *testing.T) {
		r := newRig(t)
		r.drop(start(r, anna), false)
		r.run(3 * time.Second)
		r.expect(DJGrace, ProgramSilence)
		check(t, r, "Anna off")
		start(r, anna)
		check(t, r, "Anna off Anna")
	})

	simulated("new connection while the old one plays", t, func(t *testing.T) {
		r := newRig(t)
		old := start(r, anna)
		delete(r.sending, old)
		start(r, anna)
		check(t, r, "Anna")
	})

	simulated("another DJ while the first still plays", t, func(t *testing.T) {
		r := newRig(t)
		r.drop(start(r, anna), true)
		start(r, bert)
		check(t, r, "Anna off Bert")
	})

	simulated("the stream stops after a sign-off", t, func(t *testing.T) {
		r := newRig(t)
		r.drop(start(r, anna), true)
		// The buffered audio still plays.
		r.stop()
		if !slices.ContainsFunc(r.feeder.events, func(e Event) bool { return e.Kind == DJEnded }) {
			t.Error("the DJ was not reported off air")
		}
	})

	simulated("the stream stops", t, func(t *testing.T) {
		r := newRig(t)
		start(r, anna)
		r.stop()
		var kinds []EventKind
		for _, e := range r.feeder.events {
			kinds = append(kinds, e.Kind)
		}
		if !slices.Contains(kinds, DJEnded) {
			t.Errorf("events %v", kinds)
		}
	})
}
