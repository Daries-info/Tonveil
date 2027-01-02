package stream

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestLiftBlock(t *testing.T) {
	simulated("a blocked DJ is let in again", t, func(t *testing.T) {
		r := newRig(t)
		r.login(anna)
		r.run(time.Second)
		answer(t, "disconnect", r.s.Disconnect(nil, nil, time.Hour), nil)
		r.refused(anna, CodeBlocked)
		e := r.s.engine
		if blocks := e.Blocks(r.s.ID); len(blocks) != 1 || blocks[0].DJ != anna.ID {
			t.Errorf("blocks %v", blocks)
		}
		if e.Unblock(uuid.New(), anna.ID) || !e.Unblock(r.s.ID, anna.ID) || e.Unblock(r.s.ID, anna.ID) {
			t.Error("only the block of this stream is lifted, and only once")
		}
		if blocks := e.Blocks(r.s.ID); len(blocks) != 0 {
			t.Errorf("blocks %v", blocks)
		}
		r.login(anna)
	})

	simulated("a block ends", t, func(t *testing.T) {
		r := newRig(t)
		r.login(anna)
		r.run(time.Second)
		answer(t, "disconnect", r.s.Disconnect(nil, nil, time.Minute), nil)
		r.run(time.Minute)
		if blocks := r.s.engine.Blocks(r.s.ID); len(blocks) != 0 || r.s.engine.Unblock(r.s.ID, anna.ID) {
			t.Errorf("blocks %v", blocks)
		}
	})
}
