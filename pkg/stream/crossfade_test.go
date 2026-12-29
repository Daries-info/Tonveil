package stream

import (
	"math"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
)

func blending(ms int) func(*storage.Stream) {
	return func(st *storage.Stream) { st.CrossfadeMS = ms }
}

func (r *rig) change(i int, fn func(*fakeTrack)) {
	r.s.call(func() { fn(r.feeder.tracks[i]) })
}

// level checks the sample at a time on air.
func (r *rig) level(at time.Duration, want float64) {
	r.t.Helper()
	i := audio.Frames(at)
	if i >= len(r.out) {
		r.t.Fatalf("nothing on air at %s", at)
	}
	if got := float64(r.out[i]); math.Abs(got-want) > 0.001 {
		r.t.Errorf("at %s: %.4f, want %.4f", at, got, want)
	}
}

// eight seconds is long enough for every setting used here.
const long = 8 * time.Second

func TestCrossfade(t *testing.T) {
	simulated("both titles sound for the set time", t, func(t *testing.T) {
		r := newRig(t, blending(3000))
		r.add(long, long)
		r.run(15 * time.Second)
		half := math.Sqrt2 / 2
		r.level(5*time.Second-time.Millisecond, 0.1)
		r.level(6500*time.Millisecond, 0.1*half+0.2*half)
		r.level(7*time.Second, 0.1*math.Cos(math.Pi/3)+0.2*math.Sin(math.Pi/3))
		r.level(8*time.Second, 0.2)
		// The second title began three seconds early.
		if got := r.segments(audio.Frames(8 * time.Second)); got[:len("t2:240000 silence")] != "t2:240000 silence" {
			t.Errorf("then %s", got)
		}
		events := r.events()
		var order []EventKind
		for _, e := range events {
			order = append(order, e.Kind)
		}
		want := []EventKind{TrackStarted, TrackEnded, TrackStarted, TrackEnded}
		if len(order) != len(want) || order[0] != want[0] || order[1] != want[1] || order[2] != want[2] {
			t.Fatalf("events %v", order)
		}
		// Both count as played in full.
		if events[1].Played != long || events[3].Played != long {
			t.Errorf("played %s and %s", events[1].Played, events[3].Played)
		}
		if !r.closed(0) || !r.closed(1) {
			t.Error("not closed")
		}
	})

	simulated("is as long as half of the shorter title at most", t, func(t *testing.T) {
		r := newRig(t, blending(5000))
		r.add(long, 4*time.Second)
		r.run(11 * time.Second)
		r.level(6*time.Second-time.Millisecond, 0.1)
		r.level(7*time.Second, 0.3*math.Sqrt2/2)
		r.level(8*time.Second, 0.2)
	})

	simulated("waits for the end to be known", t, func(t *testing.T) {
		r := newRig(t, blending(3000))
		r.add(long, long)
		r.change(0, func(track *fakeTrack) { track.finalAt = audio.Frames(time.Second) })
		r.run(9 * time.Second)
		r.level(7*time.Second-time.Millisecond, 0.1)
		r.level(7500*time.Millisecond, 0.3*math.Sqrt2/2)
	})

	// Without a crossfade the titles follow as before.
	for name, c := range map[string]struct {
		setting int
		second  time.Duration
		change  func(*rig)
	}{
		"switched off":      {0, long, func(*rig) {}},
		"after a jingle":    {3000, long, func(r *rig) { r.change(0, func(t *fakeTrack) { t.noBlend = true }) }},
		"before a jingle":   {3000, long, func(r *rig) { r.change(1, func(t *fakeTrack) { t.noBlend = true }) }},
		"a very short next": {3000, 800 * time.Millisecond, func(*rig) {}},
	} {
		simulated(name, t, func(t *testing.T) {
			r := newRig(t, blending(c.setting))
			r.add(long, c.second)
			c.change(r)
			r.run(long + c.second + time.Second)
			r.level(long-time.Millisecond, 0.1)
			r.level(long, 0.2)
			r.level(long+c.second-time.Millisecond, 0.2)
		})
	}

	simulated("not for a title that is not ready", t, func(t *testing.T) {
		r := newRig(t, blending(3000))
		r.add(long)
		r.run(long + time.Second)
		r.level(long-time.Millisecond, 0.1)
		r.level(long, 0)
	})

	simulated("not while a DJ waits", t, func(t *testing.T) {
		r := newRig(t, blending(3000))
		r.add(long, long)
		r.run(time.Second)
		r.login(anna)
		r.run(long)
		r.expect(DJLive, ProgramDJ)
		r.level(long-time.Millisecond, 0.1)
		if r.taken() != 1 {
			t.Errorf("%d titles taken", r.taken())
		}
	})

	simulated("a DJ who comes during it waits for the next title", t, func(t *testing.T) {
		r := newRig(t, blending(3000))
		r.add(long, long, long)
		r.run(6 * time.Second)
		r.login(anna)
		r.expect(DJWaiting, ProgramAutoDJ)
		r.run(3 * time.Second)
		r.level(8500*time.Millisecond, 0.2)
		r.run(5 * time.Second)
		r.expect(DJLive, ProgramDJ)
		if r.taken() != 2 || r.gap(0) {
			t.Errorf("%d titles taken", r.taken())
		}
	})

	simulated("skip ends both", t, func(t *testing.T) {
		r := newRig(t, blending(3000))
		r.add(long, long, long)
		r.run(6 * time.Second)
		r.s.Skip(nil)
		r.run(time.Second)
		r.level(6600*time.Millisecond, 0.3)
		if !r.closed(0) || !r.closed(1) || r.gap(0) {
			t.Errorf("on air: %s", r.segments(audio.Frames(6*time.Second)))
		}
	})

	simulated("a DJ takes over during it", t, func(t *testing.T) {
		wait := 1
		r := newRig(t, blending(5000), func(st *storage.Stream) { st.MaxWaitSeconds = &wait })
		r.add(12*time.Second, 12*time.Second)
		r.run(8 * time.Second)
		r.login(anna)
		r.run(3 * time.Second)
		r.expect(DJLive, ProgramDJ)
		if !r.closed(0) || !r.closed(1) || r.gap(0) {
			t.Errorf("on air: %s", r.segments(audio.Frames(10*time.Second)))
		}
	})

	simulated("a stalled DJ comes back during it", t, func(t *testing.T) {
		r := newRig(t, blending(3000))
		session := r.login(anna)
		r.run(2 * time.Second)
		r.add(long, long)
		// The titles step in once the audio of the DJ is used up.
		r.sending[session] = false
		for r.taken() == 0 {
			r.run(audio.BlockDuration)
		}
		r.run(3 * time.Second)
		r.sending[session] = true
		r.run(5 * time.Second)
		r.expect(DJLive, ProgramDJ)
		if !r.closed(0) || r.closed(1) || r.taken() != 2 {
			t.Fatalf("titles closed: %v %v, %d taken", r.closed(0), r.closed(1), r.taken())
		}
		// The title that had just begun goes on at the next dropout.
		r.sending[session] = false
		r.run(2 * time.Second)
		r.expect(DJStalled, ProgramAutoDJ)
		if status := r.s.Status(); status.Track == nil || status.Track.Title != "title 2" || r.taken() != 2 {
			t.Errorf("on air: %+v, %d taken", status.Track, r.taken())
		}
	})

	simulated("the stream stops during it", t, func(t *testing.T) {
		r := newRig(t, blending(3000))
		r.add(long, long)
		r.run(6 * time.Second)
		r.stop()
		synctest.Wait()
		if !r.feeder.tracks[0].closed || !r.feeder.tracks[1].closed {
			t.Error("not closed")
		}
	})
}

func TestCut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.add(time.Minute, time.Minute)
		r.run(time.Second)
		if r.s.Cut(titleID(2)) {
			t.Error("cut a title that is not on air")
		}
		if !r.s.Cut(titleID(1)) {
			t.Fatal("not cut")
		}
		if r.s.Cut(titleID(1)) {
			t.Error("cut twice")
		}
		r.run(1200 * time.Millisecond)
		r.level(1500*time.Millisecond, 0.05)
		r.level(2100*time.Millisecond, 0.2)
		if r.taken() != 2 || r.gap(0) {
			t.Errorf("on air: %s", r.segments(0))
		}
	})
}
