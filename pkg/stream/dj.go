package stream

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// Code is a fixed error code of the DJ protocol.
type Code string

const (
	CodeAuthFailed        Code = "auth_failed"
	CodeNotAllowed        Code = "not_allowed"
	CodeStreamBusy        Code = "stream_busy"
	CodeSlotReserved      Code = "slot_reserved"
	CodeBlocked           Code = "blocked"
	CodeRateLimited       Code = "rate_limited"
	CodeBadMessage        Code = "bad_message"
	CodeUnsupportedFormat Code = "unsupported_format"
	CodeTooFast           Code = "too_fast"
	CodeReplaced          Code = "replaced"
	CodeDecoderFailed     Code = "decoder_failed"
	CodeStreamStopped     Code = "stream_stopped"
	// CodeNoAudio ends a connection that sent no audio for too long.
	CodeNoAudio Code = "no_audio"
)

var codeTexts = map[Code]i18n.Key{
	CodeAuthFailed:        i18n.DJAuthFailed,
	CodeNotAllowed:        i18n.DJNotAllowed,
	CodeStreamBusy:        i18n.DJStreamBusy,
	CodeSlotReserved:      i18n.DJSlotReserved,
	CodeBlocked:           i18n.DJBlocked,
	CodeRateLimited:       i18n.DJRateLimited,
	CodeBadMessage:        i18n.DJBadMessage,
	CodeUnsupportedFormat: i18n.DJUnsupportedFormat,
	CodeTooFast:           i18n.DJTooFast,
	CodeReplaced:          i18n.DJReplaced,
	CodeDecoderFailed:     i18n.DJDecoderFailed,
	CodeStreamStopped:     i18n.DJStreamStopped,
	CodeNoAudio:           i18n.DJNoAudio,
}

// Text is the message of a code.
func (c Code) Text() i18n.Key { return codeTexts[c] }

// Error makes a code usable as an error.
func (c Code) Error() string { return i18n.EN.T(c.Text()) }

// Notice is something the DJ is told.
type Notice struct {
	Type   string // "buffer" or "state"
	FillMS int
	// State and OnAirIn belong to "state".
	State   DJState
	OnAirIn time.Duration
}

const (
	// maxTitle is the longest title a DJ may set, in bytes.
	maxTitle = 500
	// A DJ may be this much audio ahead of real time, e.g. after a stall.
	rateBurst = 15 * time.Second
	// rateTolerance allows for clocks that run a little fast.
	rateTolerance = 1.05
)

type slot struct {
	dj      storage.DJ
	state   DJState
	session *Session
	until   time.Time // end of the grace period

	lastAudio time.Time // last block with audio of the session
	stable    int       // blocks with audio in a row
	// waitUntil ends the wait at the latest; late is how long a waiting DJ may
	// still cut into the title after the awaited end.
	waitUntil time.Time
	late      time.Time
}

// Session is one connection of a DJ.
type Session struct {
	stream *Stream
	dj     storage.DJ
	buffer *audio.JitterBuffer

	notices chan Notice
	// states holds the latest state the DJ was not told yet.
	states chan Notice
	kicked chan struct{}
	code   Code
	once   sync.Once
	// initial is the state at login.
	initial Notice

	// owned by the loop: the title sent before this session feeds the program
	title string

	// rate limit, used only by the goroutine calling Write
	budget time.Duration
	last   time.Time
}

// Notices delivers information for the DJ.
func (d *Session) Notices() <-chan Notice { return d.notices }

// States delivers changes of the state; only the latest one is kept.
func (d *Session) States() <-chan Notice { return d.states }

// Initial is the state right after the login.
func (d *Session) Initial() Notice { return d.initial }

// Kicked is closed when the server ends the session; then Code tells why.
func (d *Session) Kicked() <-chan struct{} { return d.kicked }

// Code is the reason after Kicked was closed.
func (d *Session) Code() Code { return d.code }

// Buffer is the configured length of the jitter buffer.
func (d *Session) Buffer() time.Duration { return d.buffer.Target() }

func (d *Session) kick(code Code) {
	d.once.Do(func() {
		d.code = code
		close(d.kicked)
	})
}

func (d *Session) send(n Notice) {
	select {
	case d.notices <- n:
	default:
	}
}

// sendState replaces an unread state with the newer one. Loop only.
func (d *Session) sendState(n Notice) {
	select {
	case <-d.states:
	default:
	}
	select {
	case d.states <- n:
	default:
	}
}

// Write adds decoded audio. It fails with CodeTooFast when the DJ sends much
// faster than the audio plays.
func (d *Session) Write(samples []float32) error {
	now := time.Now()
	d.budget = min(rateBurst, d.budget+time.Duration(float64(now.Sub(d.last))*rateTolerance))
	d.last = now
	d.budget -= audio.Duration(len(samples) / audio.Channels)
	if d.budget < 0 {
		return CodeTooFast
	}
	d.buffer.Write(samples)
	return nil
}

// Title sets the current title. It applies when the audio sent with it plays.
func (d *Session) Title(title string) {
	if len(title) > maxTitle {
		title = title[:maxTitle]
	}
	title = cleanTitle(title)
	s := d.stream
	s.call(func() {
		d.title = title
		if s.source == d {
			s.timeline.Set(s.pos+int64(audio.Frames(d.buffer.Delay())), d.shownTitle())
		}
	})
}

func cleanTitle(title string) string {
	out := []rune{}
	for _, r := range title {
		if r >= ' ' && r != 0x7f && r != '\ufffd' {
			out = append(out, r)
		}
	}
	return string(out)
}

// shownTitle falls back to the display name and the stream name; the user name
// is never shown to listeners.
func (d *Session) shownTitle() string {
	switch {
	case d.title != "":
		return d.title
	case d.dj.DisplayName != "":
		return d.dj.DisplayName
	}
	return d.stream.Config().Name
}

// Login gives the DJ place of the stream to dj. The caller has checked the
// password. Errors are of type Code.
func (s *Stream) Login(ctx context.Context, dj storage.DJ) (*Session, error) {
	d := &Session{
		stream:  s,
		dj:      dj,
		notices: make(chan Notice, 4),
		states:  make(chan Notice, 1),
		kicked:  make(chan struct{}),
		budget:  rateBurst,
		last:    time.Now(),
	}
	var result error
	ok := s.call(func() {
		switch {
		case s.stopping:
			result = CodeStreamStopped
		case s.engine.blocked(s.ID, dj.ID):
			result = CodeBlocked
		case s.slot != nil && s.slot.dj.ID != dj.ID && s.slot.state != DJGrace:
			result = CodeStreamBusy
		case s.slot != nil && s.slot.dj.ID != dj.ID:
			result = CodeSlotReserved
		default:
			s.take(d)
		}
	})
	if !ok {
		return nil, CodeStreamStopped
	}
	if result != nil {
		return nil, result
	}
	// The permission may have changed while the password was checked. A change
	// committed later is caught by ReconcileDJs, which now sees the session.
	if !s.allowed(ctx, dj) {
		s.call(func() {
			if s.slot != nil && s.slot.session == d {
				s.kickSlot(CodeNotAllowed, 0)
			}
		})
		return nil, CodeNotAllowed
	}
	return d, nil
}

// take puts the session into the DJ place, replacing an own older one. A new
// DJ waits while a title plays.
func (s *Stream) take(d *Session) {
	d.buffer = audio.NewJitterBuffer(time.Duration(s.Config().DJBufferMS) * time.Millisecond)
	old := s.slot
	if old != nil && old.session != nil {
		// The old audio plays out while the new buffer fills up.
		old.session.kick(CodeReplaced)
		old.session.buffer.CloseInput()
	}
	now := time.Now()
	s.slot = &slot{dj: d.dj, state: DJLive, session: d, lastAudio: now}
	switch {
	case s.source != nil:
		// Audio of a DJ is still on air; the new connection follows it.
		s.pending = d
	case old != nil && old.state == DJWaiting:
		s.slot.state, s.slot.waitUntil, s.slot.late = DJWaiting, old.waitUntil, old.late
	case old != nil && (old.state == DJStalled || old.state == DJGrace) && s.cur != nil:
		// Back on air once the audio is stable again.
		s.slot.state = DJStalled
	case old == nil && s.cur != nil:
		s.slot.state = DJWaiting
		if wait := s.Config().MaxWaitSeconds; wait != nil {
			s.slot.waitUntil = now.Add(time.Duration(*wait) * time.Second)
		}
	default:
		s.switchSource(d)
		s.pending = nil
	}
	d.initial = Notice{Type: "state", State: s.slot.state}
	if s.slot.state == DJWaiting {
		d.initial.OnAirIn = s.onAirIn()
	}
	s.publishDJ()
}

func (s *Stream) switchSource(d *Session) {
	// A new source is silent until its buffer is filled.
	delay := max(0, d.buffer.Target()-d.buffer.Fill())
	if s.source != nil {
		delay = 0
	}
	s.source = d
	s.playing, s.silent = false, false
	s.dropTail()
	s.timeline.Set(s.pos+int64(audio.Frames(delay)), d.shownTitle())
	s.report(Event{Kind: DJTookOver})
}

// Leave ends the session. After a sign-off, or while it was only waiting, the
// place is free; after a lost connection it stays reserved for the grace
// period. Buffered audio still plays.
func (d *Session) Leave(signedOff bool) {
	d.buffer.CloseInput()
	s := d.stream
	s.call(func() {
		if s.slot == nil || s.slot.session != d {
			return // replaced or kicked
		}
		grace := time.Duration(s.Config().GraceSeconds) * time.Second
		if signedOff || grace <= 0 || s.slot.state == DJWaiting {
			s.releaseSlot()
		} else {
			s.slot.state, s.slot.session, s.slot.until = DJGrace, nil, time.Now().Add(grace)
			if s.fade.after == fadeTakeover {
				s.fade = fade{}
			}
		}
		s.publishDJ()
	})
}

// kickSlot removes the DJ at once: no grace period, buffered audio is dropped.
// A title on air plays on.
func (s *Stream) kickSlot(code Code, block time.Duration) bool {
	if s.slot == nil {
		return false
	}
	s.engine.block(s.ID, s.slot.dj.ID, block)
	if d := s.slot.session; d != nil {
		d.kick(code)
		d.buffer.CloseInput()
	}
	if s.source != nil || s.pending != nil {
		s.source, s.pending = nil, nil
		if s.cur == nil {
			s.timeline.Set(s.pos, s.Config().Name)
		}
	}
	s.releaseSlot()
	s.publishDJ()
	return true
}

// allowed reads whether the account may still send to this stream.
func (s *Stream) allowed(ctx context.Context, dj storage.DJ) bool {
	if s.engine.o.Store == nil {
		return true
	}
	current, err := s.engine.o.Store.GetDJ(ctx, dj.ID)
	return err == nil && current.Enabled && slices.Contains(current.StreamIDs, s.ID)
}

// recheckDJ disconnects the DJ if the permission is gone and takes over a new
// display name.
func (s *Stream) recheckDJ(ctx context.Context) {
	if s.engine.o.Store == nil {
		return
	}
	status := s.Status()
	if status.DJ.State == DJNone {
		return
	}
	current, err := s.engine.o.Store.GetDJ(ctx, status.DJ.ID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		s.engine.o.Logger.Error(s.engine.o.Lang.T(i18n.LogStreamFailed), "stream", s.ID, "error", err)
		return
	}
	revoked := err != nil || !current.Enabled || !slices.Contains(current.StreamIDs, s.ID)
	s.call(func() {
		if s.slot == nil || s.slot.dj.ID != status.DJ.ID {
			return
		}
		if revoked {
			s.kickSlot(CodeNotAllowed, 0)
			return
		}
		renamed := s.slot.dj.DisplayName != current.DisplayName
		s.slot.dj = current
		if d := s.slot.session; d != nil {
			d.dj = current
			if s.source == d && renamed {
				s.timeline.Set(s.pos, d.shownTitle())
			}
		}
	})
}

// notifyDJ tells the connected DJ the current state.
func (s *Stream) notifyDJ() {
	if s.slot == nil || s.slot.session == nil {
		return
	}
	n := Notice{Type: "state", State: s.slot.state}
	if s.slot.state == DJWaiting {
		n.OnAirIn = s.onAirIn()
	}
	s.slot.session.sendState(n)
}

// publishDJ reports a change of the DJ place.
func (s *Stream) publishDJ() {
	s.notifyDJ()
	data := map[string]any{"state": DJNone}
	if s.slot != nil {
		data["state"] = s.slot.state
		data["dj_id"] = s.slot.dj.ID
		data["display_name"] = s.slot.dj.DisplayName
		if s.slot.state == DJGrace {
			data["grace_until"] = s.slot.until.UTC()
		}
	}
	s.engine.publish(s.ID, "dj.state", data)
}
