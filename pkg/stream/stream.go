package stream

import (
	"context"
	"errors"
	"math"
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
	ProgramAutoDJ  Program = "autodj"
)

// DJState is the state of the DJ place of a stream.
type DJState string

const (
	DJNone DJState = "none"
	// DJLive is on air.
	DJLive DJState = "live"
	// DJWaiting waits for the end of the title.
	DJWaiting DJState = "waiting"
	// DJStalled is connected but sends no audio; something else plays.
	DJStalled DJState = "stalled"
	// DJGrace lost the connection; the place is reserved.
	DJGrace DJState = "grace"
)

// Errors of the control actions.
var (
	// ErrNothing says that there is nothing the action could apply to.
	ErrNothing = errors.New("nothing to act on")
	// ErrChanged says that there is something else than the caller expected.
	ErrChanged = errors.New("not what was expected")
)

// DJStatus describes who holds the DJ place.
type DJStatus struct {
	State       DJState
	ID          uuid.UUID
	DisplayName string
	// GraceUntil is set in the state grace.
	GraceUntil time.Time
	// OnAirAt is when a waiting DJ is expected to go on air.
	OnAirAt time.Time
}

// VariantStatus is one running encoder.
type VariantStatus struct {
	Variant   audio.Variant
	Listeners int
}

// TrackStatus is a title on air.
type TrackStatus struct {
	TrackInfo
	Position time.Duration
}

// Status is a snapshot of a stream.
type Status struct {
	Running   bool
	Program   Program
	DJ        DJStatus
	Title     string
	Listeners int
	LastError string
	// LastErrorCode and LastErrorDetails are LastError for programs.
	LastErrorCode    string
	LastErrorDetails map[string]any
	// Variants are the running encoders.
	Variants []VariantStatus
	// Track is the title on air, Next the prepared one.
	Track *TrackStatus
	Next  *TrackInfo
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
	// takeoverFade ends a title when a DJ takes over, skipFade when it is skipped.
	takeoverFade = audio.Rate
	skipFade     = audio.Rate * 3 / 10
	// stableBlocks of continuous audio bring a stalled DJ back on air.
	stableBlocks = int(3 * time.Second / audio.BlockDuration)
	// minBlend is the shortest crossfade; below it titles just follow.
	minBlend = audio.Rate / 2
	// lateEntry is how long after the end of a title a waiting DJ may still
	// cut into the next one.
	lateEntry = 5 * time.Second
	// minNoAudio is the shortest time a DJ may send nothing.
	minNoAudio = 10 * time.Second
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
	// feeder is set before the loop starts; nil without AutoDJ.
	feeder Feeder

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
	encoders map[audio.Variant]*encoder
	// variants counts per address the listeners of variants other than the
	// default one.
	variants map[string]map[audio.Variant]int
	slot     *slot
	source   *Session // feeds the program
	pending  *Session // takes over once its buffer is filled
	playing  bool     // the source delivered audio and has not run empty since

	// cur is the title on air, paused one that was interrupted by the return
	// of a stalled DJ and continues at the next dropout.
	cur, paused *onAir
	// tail is the end of the title before cur while they are crossfaded.
	tail   *tail
	fade   fade
	silent bool // silence has been reported

	audience     int
	sentAudience int
	lastCount    time.Time
	lastFill     time.Time
	title        string
	// recorded is the DJ of the last DJTitle, until they are off air.
	recorded uuid.UUID
}

type onAir struct {
	track    Track
	info     TrackInfo
	played   int64 // frames
	reported time.Time
	// skipped says that the title must not go on, whatever interrupts its end.
	skipped bool
}

func (o *onAir) position() time.Duration { return audio.Duration(int(o.played)) }

// tail is the sound of a title that left the air and still blends into the
// next one.
type tail struct {
	track       Track
	left, total int // frames
}

// fade lets the title on air die away and then does what follows.
type fade struct {
	left, total int
	after       fadeAction
}

type fadeAction int

const (
	fadeNone fadeAction = iota
	// fadeTakeover puts the DJ of the slot on air.
	fadeTakeover
	// fadeSkip goes to the next title.
	fadeSkip
)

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
		encoders:     map[audio.Variant]*encoder{},
		variants:     map[string]map[audio.Variant]int{},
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
			if skipped := due - maxCatchUp - blocks; skipped > 0 {
				s.engine.o.Logger.Warn(s.engine.o.Lang.T(i18n.LogStreamLate), "stream", s.ID,
					"skipped", time.Duration(skipped)*audio.BlockDuration)
				blocks += skipped
			}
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
	filled, dj, djFrames := s.readDJ(block, now)
	s.checkSlot(now)
	if s.source == nil && s.pending == nil && !s.stopping {
		s.playTracks(block, filled, dj, djFrames, now)
	}
	s.watchWaiting(djFrames, now)

	if len(s.history) == prerollBlocks {
		s.history = append(s.history[:0], s.history[1:]...)
	}
	s.history = append(s.history, block)
	for v, enc := range s.encoders {
		if !enc.feed(block) {
			s.engine.o.Logger.Error(s.engine.o.Lang.T(i18n.LogEncoderFailed), "stream", s.ID, "variant", v.String(), "error", "input queue full")
			enc.kill()
		}
		if enc.listeners == 0 && now.Sub(enc.idleSince) >= s.engine.o.EncoderIdle {
			s.removeEncoder(v)
		}
	}
	s.pos += audio.BlockFrames

	s.announceTitle(now)
	s.reportProgress(now)
	if s.audience != s.sentAudience && now.Sub(s.lastCount) >= countEvery {
		s.sentAudience, s.lastCount = s.audience, now
		s.engine.publish(s.ID, "listeners.count", map[string]any{"count": s.audience})
	}
	if s.slot != nil && s.slot.session != nil && now.Sub(s.lastFill) >= fillEvery {
		s.lastFill = now
		s.slot.session.send(Notice{Type: "buffer", FillMS: int(s.slot.session.buffer.Fill().Milliseconds())})
	}
}

// readDJ reads the source into block and the connection of the DJ place, if it
// is off air, into dj: reading it keeps its signal fresh. filled is how much of
// block holds audio of the source.
func (s *Stream) readDJ(block []float32, now time.Time) (filled int, dj []float32, djFrames int) {
	var session *Session
	if s.slot != nil {
		session = s.slot.session
	}
	if session != nil && session != s.source && session != s.pending {
		dj = make([]float32, audio.BlockSamples)
		djFrames = session.buffer.Read(dj)
	}
	if s.source != nil {
		source := s.source
		filled = source.buffer.Read(block)
		if source == session {
			dj, djFrames = block, filled
		}
		switch {
		case source.buffer.Drained():
			s.source = nil
			if s.pending == nil {
				s.timeline.Set(s.pos+int64(filled), s.Config().Name)
			}
		case filled < audio.BlockFrames && source == session && s.slot.state == DJLive:
			s.dropout(filled, now)
		}
		s.playing = filled == audio.BlockFrames
	}
	if session != nil {
		if djFrames > 0 {
			s.slot.lastAudio = now
			s.slot.stable++
		} else {
			s.slot.stable = 0
		}
	}
	return filled, dj, djFrames
}

// dropout handles a DJ on air whose audio ran out.
func (s *Stream) dropout(filled int, now time.Time) {
	session := s.source
	// A new source is silent until its buffer is filled.
	if !s.playing && now.Sub(s.slot.lastAudio) <= session.buffer.Target()+2*time.Second {
		return
	}
	if s.paused == nil && !s.canPlay() {
		// Without titles the DJ stays on air; report the gap once.
		if s.playing {
			s.publishNoProgram()
		}
		return
	}
	s.slot.state, s.slot.stable = DJStalled, 0
	s.source = nil
	s.publishDJ()
}

// canPlay reports whether the AutoDJ has a title ready.
func (s *Stream) canPlay() bool {
	if s.feeder == nil {
		return false
	}
	_, ready := s.feeder.Next()
	return ready
}

// checkSlot ends places that timed out.
func (s *Stream) checkSlot(now time.Time) {
	slot := s.slot
	if slot == nil {
		return
	}
	switch {
	case slot.state == DJGrace && !now.Before(slot.until):
		s.releaseSlot()
		s.publishDJ()
	case slot.session != nil && now.Sub(slot.lastAudio) >= s.noAudioAfter(slot.session):
		s.kickSlot(CodeNoAudio, 0)
	case slot.state == DJWaiting && !slot.waitUntil.IsZero() && !now.Before(slot.waitUntil):
		s.takeover()
	}
}

// noAudioAfter is how long a DJ may send nothing: the grace period, but never
// so short that one whose buffer is still filling gets cut off.
func (s *Stream) noAudioAfter(d *Session) time.Duration {
	return max(time.Duration(s.Config().GraceSeconds)*time.Second, d.buffer.Target()+minNoAudio)
}

// releaseSlot frees the DJ place and everything that belonged to it.
func (s *Stream) releaseSlot() {
	s.slot = nil
	s.dropPaused()
	s.cancelTakeover()
}

// cancelTakeover stops the end of the title for a DJ who is gone. A title that
// was skipped meanwhile goes on fading out.
func (s *Stream) cancelTakeover() {
	switch {
	case s.fade.after != fadeTakeover:
	case s.cur != nil && s.cur.skipped:
		s.fade.after = fadeSkip
	default:
		s.fade = fade{}
	}
}

// takeover ends the title on air and puts the DJ of the place on air.
func (s *Stream) takeover() {
	if s.slot == nil || s.slot.session == nil || s.fade.after == fadeTakeover {
		return
	}
	if s.cur == nil {
		s.goLive(0)
		return
	}
	s.fade = fade{left: takeoverFade, total: takeoverFade, after: fadeTakeover}
}

// goLive makes the connection of the DJ place the source; its audio starts
// after offset frames of the current block.
func (s *Stream) goLive(offset int) {
	d := s.slot.session
	s.slot.state, s.slot.waitUntil, s.slot.late = DJLive, time.Time{}, time.Time{}
	s.source, s.pending, s.playing = d, nil, false
	s.silent = false
	s.dropTail()
	delay := 0
	if !d.buffer.Ready() && d.buffer.Fill() < d.buffer.Target() && s.slot.stable == 0 {
		delay = int(audio.Frames(d.buffer.Target() - d.buffer.Fill()))
	}
	s.timeline.Set(s.pos+int64(offset+delay), d.shownTitle())
	s.report(Event{Kind: DJTookOver})
	s.publishDJ()
}

// playTracks fills block from offset on with titles. dj holds what the waiting
// or stalled DJ sent for this block.
func (s *Stream) playTracks(block []float32, offset int, dj []float32, djFrames int, now time.Time) {
	for offset < audio.BlockFrames {
		if s.cur == nil {
			if !s.startTrack(offset, now) {
				break
			}
		}
		s.crossfade(offset, now)
		cur := s.cur
		part := block[offset*audio.Channels:]
		n, done := cur.track.Read(part)
		read := n
		if s.tail != nil {
			n = s.blend(part, n)
		}
		if s.fade.left > 0 {
			n, done = s.applyFade(part, n, done)
		}
		offset += n
		cur.played += int64(min(read, n))
		if !done {
			// Either the block is full or the decoder is behind.
			break
		}
		action := s.fade.after
		s.fade = fade{}
		if action == fadeTakeover && s.slot != nil && s.slot.session != nil {
			if (s.slot.state == DJStalled || s.slot.state == DJGrace) && !cur.skipped {
				s.dropTail()
				s.paused, s.cur = cur, nil
			} else {
				s.endTrack(now)
			}
			s.goLive(offset)
			return
		}
		s.endTrack(now)
		if s.slot != nil && s.slot.state == DJWaiting {
			if djFrames > 0 {
				// The waiting DJ follows without a gap.
				if offset < audio.BlockFrames && dj != nil {
					copy(block[offset*audio.Channels:], dj[offset*audio.Channels:])
				}
				s.goLive(offset)
				return
			}
			s.slot.late = now.Add(lateEntry)
			s.notifyDJ()
		}
	}
	// A title ended exactly with the block: put the next one on air now, so no
	// command or status between two ticks sees an empty stream.
	if s.cur == nil && offset == audio.BlockFrames {
		s.startTrack(offset, now.Add(audio.BlockDuration))
	}
	// Nothing to play: a DJ in the place goes on air as soon as there is audio.
	// A title that ended with the block leaves no room to tell; the next tick
	// does.
	if s.cur == nil && offset < audio.BlockFrames {
		switch {
		case s.slot != nil && s.slot.session != nil && s.slot.state != DJLive &&
			(s.slot.state == DJWaiting || djFrames > 0):
			if dj != nil {
				copy(block[offset*audio.Channels:], dj[offset*audio.Channels:])
			}
			s.goLive(offset)
		case !s.silent && (s.slot == nil || s.slot.state != DJLive):
			s.silent = true
			s.timeline.Set(s.pos+int64(offset), s.Config().Name)
			// With an AutoDJ the feeder reports why nothing plays.
			if s.feeder == nil || !s.Config().AutoDJEnabled {
				s.publishNoProgram()
			}
		}
	}
}

// crossfade puts the next title on air while the one on air still plays out,
// if the stream crossfades and both titles allow it. A waiting DJ follows the
// title without one.
func (s *Stream) crossfade(offset int, now time.Time) {
	cur := s.cur
	setting := audio.Frames(time.Duration(s.Config().CrossfadeMS) * time.Millisecond)
	if setting <= 0 || s.tail != nil || s.fade.left != 0 || s.feeder == nil || !cur.info.Blend ||
		(s.slot != nil && s.slot.state == DJWaiting) {
		return
	}
	// The end has to be known; a title is decoded well before it.
	rest, final := cur.track.Left()
	if !final || rest < minBlend || rest > min(setting, audio.Frames(cur.info.Duration)/2) {
		return
	}
	next := s.feeder.Take(func(info TrackInfo) bool {
		return info.Blend && rest <= audio.Frames(info.Duration)/2
	})
	if next == nil {
		return
	}
	// The title leaves the air now; what is still to be heard of it counts.
	s.report(Event{Kind: TrackEnded, Track: cur.info, Played: cur.position() + audio.Duration(rest), At: now})
	s.tail = &tail{track: cur.track, left: rest, total: rest}
	s.cur = &onAir{track: next, info: next.Info(), reported: now}
	s.timeline.Set(s.pos+int64(offset), s.shownTitle(s.cur.info))
	s.report(Event{Kind: TrackStarted, Track: s.cur.info, At: now})
}

// blend mixes the tail into part, of which the title on air filled n frames,
// with equal power. It returns how many frames of part carry sound.
func (s *Stream) blend(part []float32, n int) int {
	t := s.tail
	want := min(t.left, len(part)/audio.Channels)
	old := make([]float32, want*audio.Channels)
	got, done := t.track.Read(old)
	for i := range want {
		x := float64(t.total-t.left+i) / float64(t.total) * math.Pi / 2
		in, out := float32(math.Sin(x)), float32(math.Cos(x))
		for c := range audio.Channels {
			j := i*audio.Channels + c
			v := part[j] * in
			if i < got {
				v += old[j] * out
			}
			part[j] = max(-1, min(1, v))
		}
	}
	t.left -= want
	if t.left == 0 || done {
		s.dropTail()
	}
	return max(n, want)
}

func (s *Stream) dropTail() {
	if s.tail != nil {
		s.tail.track.Close()
		s.tail = nil
	}
}

// startTrack puts the next title on air at offset of the current block.
func (s *Stream) startTrack(offset int, now time.Time) bool {
	resumed := s.paused != nil
	if resumed {
		s.cur, s.paused = s.paused, nil
	} else {
		if s.feeder == nil {
			return false
		}
		track := s.feeder.Take(nil)
		if track == nil {
			return false
		}
		s.cur = &onAir{track: track, info: track.Info(), reported: now}
	}
	s.silent = false
	s.timeline.Set(s.pos+int64(offset), s.shownTitle(s.cur.info))
	if !resumed {
		s.report(Event{Kind: TrackStarted, Track: s.cur.info, At: now})
	}
	return true
}

func (s *Stream) shownTitle(info TrackInfo) string {
	if info.Display != "" {
		return info.Display
	}
	return s.Config().Name
}

func (s *Stream) endTrack(now time.Time) {
	s.dropTail()
	if s.cur == nil {
		return
	}
	s.report(Event{Kind: TrackEnded, Track: s.cur.info, Played: s.cur.position(), At: now})
	s.cur.track.Close()
	s.cur = nil
}

func (s *Stream) dropPaused() {
	if s.paused == nil {
		return
	}
	s.report(Event{Kind: TrackEnded, Track: s.paused.info, Played: s.paused.position()})
	s.paused.track.Close()
	s.paused = nil
}

// applyFade lowers the volume and ends the title when nothing is left of it.
func (s *Stream) applyFade(part []float32, n int, done bool) (int, bool) {
	for i := range n {
		if s.fade.left == 0 {
			clear(part[i*audio.Channels:])
			return i, true
		}
		gain := float32(s.fade.left) / float32(s.fade.total)
		part[i*audio.Channels] *= gain
		part[i*audio.Channels+1] *= gain
		s.fade.left--
	}
	if s.fade.left == 0 {
		return n, true
	}
	return n, done
}

// watchWaiting brings a stalled DJ back, and lets a late waiting DJ cut in.
func (s *Stream) watchWaiting(djFrames int, now time.Time) {
	slot := s.slot
	if slot == nil || slot.session == nil || s.cur == nil {
		return
	}
	switch {
	case slot.state == DJStalled && slot.stable >= stableBlocks:
		s.takeover()
	case slot.state == DJWaiting && !slot.late.IsZero():
		if now.After(slot.late) {
			slot.late = time.Time{}
		} else if djFrames > 0 {
			s.takeover()
		}
	}
}

func (s *Stream) announceTitle(now time.Time) {
	s.endRecorded(now)
	title := s.timeline.At(s.pos)
	changed := title != s.title
	if changed {
		s.title = title
		s.engine.publish(s.ID, "title.changed", map[string]any{"title": title})
	}
	// A DJ who is new on air is recorded even if the title reads as before.
	if s.source != nil && (changed || s.recorded == uuid.Nil && title == s.source.shownTitle()) {
		s.recorded = s.source.dj.ID
		s.report(Event{Kind: DJTitle, Title: title, DJName: s.source.dj.DisplayName, At: now})
	}
}

// endRecorded reports that the recorded DJ is off air, once none of their
// connections feeds the program or is about to.
func (s *Stream) endRecorded(now time.Time) {
	if s.recorded == uuid.Nil {
		return
	}
	for _, d := range []*Session{s.source, s.pending} {
		if d != nil && d.dj.ID == s.recorded {
			return
		}
	}
	s.recorded = uuid.Nil
	s.report(Event{Kind: DJEnded, At: now})
}

func (s *Stream) reportProgress(now time.Time) {
	if s.cur != nil && now.Sub(s.cur.reported) >= progressEvery {
		s.cur.reported = now
		s.report(Event{Kind: TrackProgress, Track: s.cur.info, Played: s.cur.position(), At: now})
	}
}

func (s *Stream) report(e Event) {
	if s.feeder == nil {
		return
	}
	if e.At.IsZero() {
		e.At = time.Now()
	}
	s.feeder.Report(e)
}

// snapshot publishes the state for readers outside the loop.
func (s *Stream) snapshot() {
	status := Status{Running: !s.stopping, Program: ProgramSilence, DJ: DJStatus{State: DJNone}, Title: s.title, Listeners: s.audience}
	if s.cur != nil {
		status.Program = ProgramAutoDJ
		status.Track = &TrackStatus{TrackInfo: s.cur.info, Position: s.cur.info.Offset + s.cur.position()}
	}
	if s.source != nil || (s.slot != nil && s.slot.state == DJLive) {
		status.Program = ProgramDJ
	}
	if s.slot != nil {
		status.DJ = DJStatus{State: s.slot.state, ID: s.slot.dj.ID, DisplayName: s.slot.dj.DisplayName}
		switch s.slot.state {
		case DJGrace:
			status.DJ.GraceUntil = s.slot.until
		case DJWaiting:
			status.DJ.OnAirAt = time.Now().Add(s.onAirIn())
		}
	}
	status.Variants = s.variantStatus()
	if s.feeder != nil {
		if next, ok := s.feeder.Next(); ok {
			status.Next = &next
		}
	}
	s.status.Store(&status)
}

// onAirIn estimates how long a waiting DJ still waits.
func (s *Stream) onAirIn() time.Duration {
	if s.cur == nil {
		return 0
	}
	left := max(0, s.cur.info.Duration-s.cur.info.Offset-s.cur.position())
	if s.fade.after == fadeTakeover {
		left = audio.Duration(s.fade.left)
	}
	if s.slot != nil && !s.slot.waitUntil.IsZero() {
		left = min(left, max(0, time.Until(s.slot.waitUntil))+audio.Duration(takeoverFade))
	}
	return left
}

// configure applies a changed configuration.
func (s *Stream) configure(st storage.Stream) {
	old := s.Config()
	s.config.Store(&st)
	for _, enc := range s.encoders {
		enc.setTitles(st.OpusTitles)
	}
	if old.Name != st.Name && s.source == nil && (s.cur == nil || s.cur.info.Display == "") {
		s.timeline.Set(s.pos, st.Name)
	}
}

func (s *Stream) publishNoProgram() {
	s.engine.publish(s.ID, "error", map[string]any{
		"code": "no_program", "message": s.engine.o.Lang.T(i18n.EventNoProgram),
	})
}

// shutdown ends the stream: first the DJ and the listeners, then the ports and
// their connections, last the loop, the encoders and the AutoDJ.
func (s *Stream) shutdown() {
	s.call(func() {
		s.stopping = true
		if s.cur != nil {
			s.report(Event{Kind: StreamStopping, Track: s.cur.info, Played: s.cur.position()})
		}
		s.dropPaused()
		s.dropTail()
		s.kickSlot(CodeStreamStopped, 0)
		// After a sign-off there is no place left to kick, but its audio may
		// still be on air.
		s.source, s.pending = nil, nil
		s.endRecorded(time.Now())
		for v := range s.encoders {
			s.removeEncoder(v)
		}
		if s.cur != nil {
			s.cur.track.Close()
			s.cur = nil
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
	if s.feeder != nil {
		s.feeder.Close()
	}
}

// Done is closed when the stream is shutting down.
func (s *Stream) Done() <-chan struct{} { return s.ctx.Done() }

// Context ends when the stream stops.
func (s *Stream) Context() context.Context { return s.ctx }

// Skip fades out the title on air. playback, unless nil, is the title the
// caller means. It returns ErrNothing if none plays, ErrChanged if another one
// does.
func (s *Stream) Skip(playback *uuid.UUID) error {
	err := ErrNothing // stays if the stream ends before
	s.call(func() {
		switch {
		case s.cur == nil || s.stopping:
		case playback != nil && *playback != s.cur.info.PlaybackID:
			err = ErrChanged
		default:
			err = nil
			s.cur.skipped = true
			if s.fade.left == 0 {
				s.fade = fade{left: skipFade, total: skipFade, after: fadeSkip}
			}
		}
	})
	return err
}

// Cut fades this start of a title out and goes on with the next one; false if
// it is not on air any more.
func (s *Stream) Cut(playback uuid.UUID) bool {
	cut := false
	s.call(func() {
		if s.stopping || s.cur == nil || s.cur.info.PlaybackID != playback || s.fade.left != 0 {
			return
		}
		cut = true
		s.fade = fade{left: takeoverFade, total: takeoverFade, after: fadeSkip}
	})
	return cut
}

// OnAir puts a waiting or stalled DJ on air at once. dj, unless nil, is the DJ
// the caller means. It returns ErrNothing if none waits, ErrChanged if another
// DJ holds the place.
func (s *Stream) OnAir(dj *uuid.UUID) error {
	err := ErrNothing
	s.call(func() {
		switch {
		case s.slot == nil || s.stopping:
		case dj != nil && *dj != s.slot.dj.ID:
			err = ErrChanged
		case s.slot.session != nil && s.slot.state != DJLive:
			err = nil
			s.takeover()
		}
	})
	return err
}

// Disconnect removes the DJ, including a reserved place, and keeps that DJ out
// for the given time. dj and state, unless nil, are whom the caller means; of
// the state counts whether the DJ waits to go on air, and whether one seen as
// stalled or gone is on air again. It returns
// ErrNothing without a DJ, ErrChanged if it is not the one meant.
func (s *Stream) Disconnect(dj *uuid.UUID, state *DJState, block time.Duration) error {
	err := ErrNothing
	s.call(func() {
		switch {
		case s.slot == nil:
		case dj != nil && *dj != s.slot.dj.ID,
			state != nil && (*state == DJWaiting) != (s.slot.state == DJWaiting),
			state != nil && (*state == DJStalled || *state == DJGrace) && s.slot.state == DJLive:
			err = ErrChanged
		case s.kickSlot(CodeBlocked, block):
			err = nil
		}
	})
	return err
}
