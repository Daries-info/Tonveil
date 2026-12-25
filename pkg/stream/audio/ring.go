package audio

import (
	"errors"
	"sync"
)

var (
	// ErrLagged means the reader was too slow and lost frames.
	ErrLagged = errors.New("reader fell behind")
	// ErrClosed means no more frames will come.
	ErrClosed = errors.New("ring closed")
)

// wakeEvery bundles this many frames before readers are woken, so thousands of
// listeners do not wake up for every single frame.
const wakeEvery = 4

// Frame is one encoded frame with the title that belongs to it.
type Frame struct {
	Data  []byte
	Title string
}

// Ring holds the newest frames of one encoder, shared by all its listeners.
// Each listener keeps its own cursor.
type Ring struct {
	mu      sync.Mutex
	frames  []Frame
	next    uint64 // number of frames ever appended
	pending int
	wake    chan struct{}
	closed  bool
}

// NewRing keeps up to size frames.
func NewRing(size int) *Ring {
	return &Ring{frames: make([]Frame, size), wake: make(chan struct{})}
}

// Append adds a frame and drops the oldest one if the ring is full.
func (r *Ring) Append(f Frame) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.frames[r.next%uint64(len(r.frames))] = f
	r.next++
	if r.pending++; r.pending >= wakeEvery {
		r.pending = 0
		close(r.wake)
		r.wake = make(chan struct{})
	}
}

// Cursor returns the position "back" frames before the newest one.
func (r *Ring) Cursor(back int) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	back = min(back, len(r.frames))
	if uint64(back) > r.next {
		return 0
	}
	return r.next - uint64(back)
}

// Read appends the frames from cursor on to dst. Without new frames it returns
// a channel that is closed when it is worth reading again.
func (r *Ring) Read(cursor uint64, dst []Frame) ([]Frame, uint64, <-chan struct{}, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.next-cursor > uint64(len(r.frames)) {
		return dst, cursor, nil, ErrLagged
	}
	if cursor == r.next {
		if r.closed {
			return dst, cursor, nil, ErrClosed
		}
		return dst, cursor, r.wake, nil
	}
	for ; cursor < r.next; cursor++ {
		dst = append(dst, r.frames[cursor%uint64(len(r.frames))])
	}
	return dst, cursor, nil, nil
}

// Close wakes all readers; they get the remaining frames and then ErrClosed.
func (r *Ring) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		close(r.wake)
	}
}
