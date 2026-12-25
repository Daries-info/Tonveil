package stream

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// Program is what a stream currently plays.
type Program string

const (
	ProgramOffline Program = "offline"
	ProgramSilence Program = "silence"
	ProgramDJ      Program = "dj"
)

// DJState is the state of the DJ place of a stream.
type DJState string

const (
	DJNone  DJState = "none"
	DJLive  DJState = "live"
	DJGrace DJState = "grace"
)

// DJStatus describes who holds the DJ place.
type DJStatus struct {
	State       DJState
	ID          uuid.UUID
	DisplayName string
	// GraceUntil is set in the state grace.
	GraceUntil time.Time
}

// Status is a snapshot of a stream.
type Status struct {
	Running   bool
	Program   Program
	DJ        DJStatus
	Title     string
	Listeners int
	LastError string
}

const (
	// preroll is sent at once to a new listener, so playback starts quickly.
	preroll       = 1500 * time.Millisecond
	prerollBlocks = int(preroll / audio.BlockDuration)
	// maxCatchUp bounds how many blocks are produced at once after a stall.
	maxCatchUp = 25
	// countEvery throttles the listener count events.
	countEvery = 5 * time.Second
	// fillEvery is how often a DJ learns the buffer level.
	fillEvery = 2 * time.Second
)

// Stream is a running stream. All fields below "owned by loop" are touched only
// by the goroutine running loop; others use call.
type Stream struct {
	ID     uuid.UUID
	engine *Engine

	djPort, listenerPort int
	// endpoints and listeners are set by the engine while it holds the entry.
	endpoints []Endpoint
	listeners []net.Listener

	config atomic.Pointer[storage.Stream]
	status atomic.Pointer[Status]

	commands chan func()
	quit     chan struct{}
	done     chan struct{}
	// work counts the goroutines of the encoders.
	work sync.WaitGroup
	// ctx ends when the stream stops.
	ctx    context.Context
	cancel context.CancelFunc

	timeline audio.Timeline

	// owned by loop
	stopping bool
	pos      int64 // frames played since the start
	history  [][]float32
	encoders map[int]*encoder
	slot     *slot
	source   *Session // feeds the program
	pending  *Session // takes over once its buffer is filled
	playing  bool     // the source delivered audio and has not run empty since

	audience     int
	sentAudience int
	lastCount    time.Time
	lastFill     time.Time
	title        string
}

func newStream(e *Engine, st storage.Stream) *Stream {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Stream{
		ID:           st.ID,
		engine:       e,
		djPort:       st.DJPort,
		listenerPort: st.ListenerPort,
		commands:     make(chan func()),
		quit:         make(chan struct{}),
		done:         make(chan struct{}),
		ctx:          ctx,
		cancel:       cancel,
		encoders:     map[int]*encoder{},
		title:        st.Name,
	}
	s.config.Store(&st)
	s.timeline.Set(0, st.Name)
	s.snapshot()
	return s
}

// Config is the current stored configuration.
func (s *Stream) Config() storage.Stream { return *s.config.Load() }

// Status is the current snapshot.
func (s *Stream) Status() Status { return *s.status.Load() }

// Engine is the engine that runs the stream.
func (s *Stream) Engine() *Engine { return s.engine }

// call runs fn inside the loop and waits for it; false if the stream ended.
// fn must not call call.
func (s *Stream) call(fn func()) bool {
	finished := make(chan struct{})
	select {
	case s.commands <- func() { fn(); s.snapshot(); close(finished) }:
	case <-s.done:
		return false
	}
	<-finished
	return true
}

// loop is the only goroutine that changes the state. It produces one block of
// audio every 20 ms, measured from the start so no error adds up.
func (s *Stream) loop() {
	defer close(s.done)
	start := time.Now()
	blocks := int64(0)
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-s.quit:
			return
		case fn := <-s.commands:
			fn()
		case now := <-timer.C:
			due := int64(now.Sub(start) / audio.BlockDuration)
			// After a long stall skip the gap instead of producing a burst.
			blocks = max(blocks, due-maxCatchUp)
			for ; blocks <= due; blocks++ {
				s.tick(now)
			}
			s.snapshot()
			timer.Reset(time.Until(start.Add(time.Duration(blocks) * audio.BlockDuration)))
		}
	}
}

// tick produces the next block and does the timed work.
func (s *Stream) tick(now time.Time) {
	// A new connection takes over once it has audio, so the old one plays out.
	if s.pending != nil && (s.source == nil || s.pending.buffer.Ready()) {
		s.switchSource(s.pending)
		s.pending = nil
	}

	block := make([]float32, audio.BlockSamples)
	if s.source != nil {
		played := s.source.buffer.Read(block)
		// A live DJ who stops delivering leaves silence behind; report it once.
		if stalled := s.playing && !played && s.slot != nil && s.slot.session == s.source; stalled {
			s.publishNoProgram()
		}
		s.playing = played
		if s.source.buffer.Drained() {
			s.source = nil
			s.timeline.Set(s.pos+audio.BlockFrames, s.Config().Name)
			s.announceSilence()
		}
	}

	if len(s.history) == prerollBlocks {
		s.history = append(s.history[:0], s.history[1:]...)
	}
	s.history = append(s.history, block)
	for kbit, enc := range s.encoders {
		if !enc.feed(block) {
			s.engine.o.Logger.Error(s.engine.o.Lang.T(i18n.LogEncoderFailed), "stream", s.ID, "bitrate", kbit, "error", "input queue full")
			enc.kill()
		}
		if enc.listeners == 0 && now.Sub(enc.idleSince) >= s.engine.o.EncoderIdle {
			s.removeEncoder(kbit)
		}
	}
	s.pos += audio.BlockFrames

	if s.slot != nil && s.slot.state == DJGrace && !now.Before(s.slot.until) {
		s.slot = nil
		s.publishDJ()
	}
	if title := s.timeline.At(s.pos); title != s.title {
		s.title = title
		s.engine.publish(s.ID, "title.changed", map[string]any{"title": title})
	}
	if s.audience != s.sentAudience && now.Sub(s.lastCount) >= countEvery {
		s.sentAudience, s.lastCount = s.audience, now
		s.engine.publish(s.ID, "listeners.count", map[string]any{"count": s.audience})
	}
	if s.slot != nil && s.slot.session != nil && now.Sub(s.lastFill) >= fillEvery {
		s.lastFill = now
		s.slot.session.send(Notice{Type: "buffer", FillMS: int(s.slot.session.buffer.Fill().Milliseconds())})
	}
}

// snapshot publishes the state for readers outside the loop.
func (s *Stream) snapshot() {
	status := Status{Running: !s.stopping, Program: ProgramSilence, DJ: DJStatus{State: DJNone}, Title: s.title, Listeners: s.audience}
	if s.source != nil || (s.slot != nil && s.slot.state == DJLive) {
		status.Program = ProgramDJ
	}
	if s.slot != nil {
		status.DJ = DJStatus{State: s.slot.state, ID: s.slot.dj.ID, DisplayName: s.slot.dj.DisplayName}
		if s.slot.state == DJGrace {
			status.DJ.GraceUntil = s.slot.until
		}
	}
	s.status.Store(&status)
}

// configure applies a changed configuration.
func (s *Stream) configure(st storage.Stream) {
	old := s.Config()
	s.config.Store(&st)
	if old.Name != st.Name && s.source == nil {
		s.timeline.Set(s.pos, st.Name)
	}
}

// announceSilence reports that no program is running.
func (s *Stream) announceSilence() {
	if s.stopping || s.source != nil || s.pending != nil || (s.slot != nil && s.slot.state == DJLive) {
		return
	}
	s.publishNoProgram()
}

func (s *Stream) publishNoProgram() {
	s.engine.publish(s.ID, "error", map[string]any{
		"code": "no_program", "message": s.engine.o.Lang.T(i18n.EventNoProgram),
	})
}

// shutdown ends the stream: first the DJ and the listeners, then the ports and
// their connections, last the loop and the encoders.
func (s *Stream) shutdown() {
	s.call(func() {
		s.stopping = true
		s.kickSlot(CodeStreamStopped, 0)
		for kbit := range s.encoders {
			s.removeEncoder(kbit)
		}
	})
	s.cancel()
	for _, l := range s.listeners {
		_ = l.Close()
	}
	for _, endpoint := range s.endpoints {
		endpoint.Close()
	}
	close(s.quit)
	<-s.done
	s.work.Wait()
}

// Done is closed when the stream is shutting down.
func (s *Stream) Done() <-chan struct{} { return s.ctx.Done() }
