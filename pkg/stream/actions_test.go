package stream

// The control actions act only on what the caller meant.

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func answer(t *testing.T, action string, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Errorf("%s: %v, want %v", action, got, want)
	}
}

func TestExpectedActions(t *testing.T) {
	live, waiting, stalled := DJLive, DJWaiting, DJStalled

	simulated("skip names the title", t, func(t *testing.T) {
		r := newRig(t)
		r.add(time.Minute, time.Minute, time.Minute)
		r.run(time.Second)
		first, second, none := titleID(1), titleID(2), uuid.Nil
		answer(t, "the next title", r.s.Skip(&second), ErrChanged)
		answer(t, "no title at all", r.s.Skip(&none), ErrChanged)
		r.run(time.Second)
		if r.taken() != 1 {
			t.Fatalf("%d titles taken after refused skips", r.taken())
		}
		answer(t, "the title on air", r.s.Skip(&first), nil)
		r.run(400 * time.Millisecond)
		answer(t, "the title before", r.s.Skip(&first), ErrChanged)
		r.run(400 * time.Millisecond)
		if r.taken() != 2 {
			t.Errorf("%d titles taken", r.taken())
		}
	})

	simulated("nothing to act on", t, func(t *testing.T) {
		r := newRig(t)
		title := titleID(1)
		answer(t, "skip", r.s.Skip(&title), ErrNothing)
		answer(t, "on air", r.s.OnAir(&anna.ID), ErrNothing)
		answer(t, "disconnect", r.s.Disconnect(&anna.ID, &live, 0), ErrNothing)
	})

	simulated("names the waiting DJ", t, func(t *testing.T) {
		r := newRig(t)
		r.add(time.Minute, time.Minute)
		r.run(time.Second)
		session := r.login(anna)
		answer(t, "another DJ", r.s.OnAir(&bert.ID), ErrChanged)
		answer(t, "disconnect another DJ", r.s.Disconnect(&bert.ID, nil, 0), ErrChanged)
		answer(t, "disconnect one on air", r.s.Disconnect(&anna.ID, &live, 0), ErrChanged)
		r.expect(DJWaiting, ProgramAutoDJ)
		answer(t, "the waiting DJ", r.s.OnAir(&anna.ID), nil)
		r.run(1100 * time.Millisecond)
		r.expect(DJLive, ProgramDJ)
		answer(t, "a DJ on air", r.s.OnAir(&anna.ID), ErrNothing)
		answer(t, "disconnect one who waits", r.s.Disconnect(&anna.ID, &waiting, 0), ErrChanged)
		delete(r.sending, session)
		answer(t, "disconnect", r.s.Disconnect(&anna.ID, &live, 0), nil)
		r.expect(DJNone, ProgramSilence)
	})

	simulated("a DJ who was on air stays one", t, func(t *testing.T) {
		r := newRig(t)
		session := r.login(anna)
		r.run(2 * time.Second)
		r.add(time.Minute, time.Minute)
		r.sending[session] = false
		r.run(3 * time.Second)
		r.expect(DJStalled, ProgramAutoDJ)
		answer(t, "disconnect a waiting DJ", r.s.Disconnect(&anna.ID, &waiting, 0), ErrChanged)
		delete(r.sending, session)
		// Seen as live, stalled meanwhile.
		answer(t, "disconnect", r.s.Disconnect(&anna.ID, &live, 0), nil)
		r.expect(DJNone, ProgramAutoDJ)
	})

	simulated("a DJ who is back is not cut off", t, func(t *testing.T) {
		r := newRig(t)
		session := r.login(anna)
		r.run(2 * time.Second)
		r.add(time.Minute, time.Minute)
		grace := DJGrace
		r.drop(session, false)
		r.run(2 * time.Second)
		r.expect(DJGrace, ProgramAutoDJ)
		session = r.login(anna)
		r.run(time.Second)
		r.expect(DJStalled, ProgramAutoDJ)
		answer(t, "on air again later", r.s.OnAir(nil), nil)
		r.run(1100 * time.Millisecond)
		r.expect(DJLive, ProgramDJ)
		answer(t, "seen as stalled", r.s.Disconnect(&anna.ID, &stalled, 0), ErrChanged)
		answer(t, "seen as gone", r.s.Disconnect(&anna.ID, &grace, 0), ErrChanged)
		r.expect(DJLive, ProgramDJ)
		delete(r.sending, session)
		answer(t, "seen as live", r.s.Disconnect(&anna.ID, &live, 0), nil)
	})

	simulated("the stream is gone", t, func(t *testing.T) {
		r := newRig(t)
		r.add(time.Minute)
		r.run(time.Second)
		r.stop()
		answer(t, "skip", r.s.Skip(nil), ErrNothing)
		answer(t, "on air", r.s.OnAir(nil), ErrNothing)
		answer(t, "disconnect", r.s.Disconnect(nil, &stalled, 0), ErrNothing)
	})
}

// A skipped title is over, whatever a DJ does while it fades out.
func TestSkipDuringATakeover(t *testing.T) {
	// back lets Anna lose the connection and return: she is stalled and a
	// title is on air, which her return would only pause.
	back := func(r *rig) *Session {
		first := r.login(anna)
		r.run(2 * time.Second)
		r.add(time.Minute, time.Minute)
		r.drop(first, false)
		r.run(2 * time.Second)
		session := r.login(anna)
		r.expect(DJStalled, ProgramAutoDJ)
		r.run(time.Second)
		return session
	}
	waits := func(r *rig) *Session {
		r.add(time.Minute, time.Minute)
		r.run(time.Second)
		session := r.login(anna)
		r.run(time.Second)
		return session
	}
	takeover := func(r *rig, skipFirst bool) {
		if skipFirst {
			answer(r.t, "skip", r.s.Skip(nil), nil)
			answer(r.t, "on air", r.s.OnAir(nil), nil)
		} else {
			answer(r.t, "on air", r.s.OnAir(nil), nil)
			r.run(200 * time.Millisecond)
			answer(r.t, "skip", r.s.Skip(nil), nil)
		}
	}
	for name, skipFirst := range map[string]bool{"skip then on air": true, "on air then skip": false} {
		simulated("a stalled DJ returns, "+name, t, func(t *testing.T) {
			r := newRig(t)
			session := back(r)
			takeover(r, skipFirst)
			r.run(1100 * time.Millisecond)
			r.expect(DJLive, ProgramDJ)
			if !r.closed(0) {
				t.Error("the skipped title is only paused")
			}
			// The next dropout plays the next title, not the skipped one.
			r.drop(session, false)
			r.run(2 * time.Second)
			r.expect(DJGrace, ProgramAutoDJ)
			if r.taken() != 2 {
				t.Errorf("%d titles taken: %s", r.taken(), r.segments(0))
			}
		})
	}
	for name, before := range map[string]func(*rig) *Session{"waiting": waits, "stalled": back} {
		simulated("the "+name+" DJ leaves", t, func(t *testing.T) {
			r := newRig(t)
			session := before(r)
			takeover(r, false)
			r.drop(session, false)
			r.run(1100 * time.Millisecond)
			if !r.closed(0) || r.taken() != 2 {
				t.Errorf("the skipped title went on, %d titles taken: %s", r.taken(), r.segments(0))
			}
			if r.s.Status().Program != ProgramAutoDJ {
				t.Errorf("program %s", r.s.Status().Program)
			}
		})
	}
}

// A DJ who is connected again but not yet on air is still cut off.
func TestDisconnectWhileComingBack(t *testing.T) {
	grace := DJGrace
	simulated("seen as gone, stalled now", t, func(t *testing.T) {
		r := newRig(t)
		session := r.login(anna)
		r.run(2 * time.Second)
		r.add(time.Minute, time.Minute)
		r.drop(session, false)
		r.run(2 * time.Second)
		r.expect(DJGrace, ProgramAutoDJ)
		session = r.login(anna)
		r.run(time.Second)
		r.expect(DJStalled, ProgramAutoDJ)
		delete(r.sending, session)
		answer(t, "disconnect", r.s.Disconnect(&anna.ID, &grace, 0), nil)
		r.expect(DJNone, ProgramAutoDJ)
	})
}
