// Package stream runs the streams: it owns their ports, mixes the audio,
// manages the DJ of each stream and feeds the listeners.
package stream

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

var (
	// ErrStopped means the stream is not running (any more).
	ErrStopped = errors.New("stream is not running")
	// ErrEncoderLimit means no further encoder may be started.
	ErrEncoderLimit = errors.New("encoder limit reached")
	// ErrVariantLimit means the address listens to too many variants already.
	ErrVariantLimit = errors.New("too many variants for one address")
	// ErrListenerLimit means no further listener may connect.
	ErrListenerLimit = errors.New("listener limit reached")
)

// Endpoint is a server bound to one port of a running stream. Close closes the
// port and all connections and returns when they are gone.
type Endpoint interface{ Close() }

// Factory serves a port of a stream on an already open listener.
type Factory func(s *Stream, l net.Listener) Endpoint

// Codecs starts the converters; tests replace them.
type Codecs struct {
	Decoder func(format string) (audio.Codec, error)
	Encoder func(v audio.Variant) (audio.Codec, error)
}

// Options configure an Engine.
type Options struct {
	Store  *storage.Store
	Hub    *utils.Hub
	Lang   i18n.Lang
	Logger *slog.Logger
	// Bind is the address of all stream ports; empty means all interfaces.
	Bind string
	// Settings returns the current global settings.
	Settings func() storage.Settings
	// DJ and Listener serve the two ports of each stream.
	DJ       Factory
	Listener Factory
	// Codecs defaults to ffmpeg.
	Codecs Codecs
	// AutoDJ supplies titles; nil leaves streams without DJ silent.
	AutoDJ AutoDJ
	// EncoderIdle is how long an encoder runs without listeners.
	EncoderIdle time.Duration
}

// Engine manages all running streams.
type Engine struct {
	o Options

	mu      sync.Mutex
	entries map[uuid.UUID]*entry
	closed  bool
	// blocks holds DJs that were disconnected by the API.
	blocks map[blockKey]time.Time
	// listeners counts all connections, byIP those of one address.
	listeners int
	byIP      map[string]int

	encoders atomic.Int64
}

type blockKey struct{ stream, dj uuid.UUID }

// Block keeps a DJ out of a stream for a while.
type Block struct {
	DJ    uuid.UUID
	Until time.Time
}

// entry is the lifecycle of one stream; mu makes start, stop and changes of the
// same stream happen one after the other.
type entry struct {
	mu        sync.Mutex
	run       atomic.Pointer[Stream]
	lastError atomic.Pointer[failure]
}

// failure says why a stream does not run.
type failure struct {
	message string
	// code and details are for programs; the codes are those of the API.
	code    string
	details map[string]any
}

// New creates an engine without running streams.
func New(o Options) *Engine {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Lang == "" {
		o.Lang = i18n.Default
	}
	if o.Codecs.Decoder == nil {
		o.Codecs.Decoder = audio.NewDecoder
	}
	if o.Codecs.Encoder == nil {
		o.Codecs.Encoder = audio.NewEncoder
	}
	if o.EncoderIdle <= 0 {
		o.EncoderIdle = 30 * time.Second
	}
	return &Engine{
		o:       o,
		entries: map[uuid.UUID]*entry{},
		blocks:  map[blockKey]time.Time{},
		byIP:    map[string]int{},
	}
}

func (e *Engine) entry(id uuid.UUID) *entry {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.entries[id] == nil {
		e.entries[id] = &entry{}
	}
	return e.entries[id]
}

func (e *Engine) running(id uuid.UUID) *Stream {
	e.mu.Lock()
	en := e.entries[id]
	e.mu.Unlock()
	if en == nil {
		return nil
	}
	return en.run.Load()
}

func (e *Engine) allRunning() []*Stream {
	e.mu.Lock()
	defer e.mu.Unlock()
	var streams []*Stream
	for _, en := range e.entries {
		if s := en.run.Load(); s != nil {
			streams = append(streams, s)
		}
	}
	return streams
}

// Start opens the ports of a stream and runs it. persist records that the
// stream is meant to run; if it fails, the ports are closed again. A running
// stream is left as it is.
func (e *Engine) Start(ctx context.Context, st storage.Stream, persist func() error) error {
	en := e.entry(st.ID)
	en.mu.Lock()
	defer en.mu.Unlock()
	return e.start(ctx, en, st, persist)
}

// Restart stops a running stream and starts it with the stored configuration.
func (e *Engine) Restart(ctx context.Context, st storage.Stream, persist func() error) error {
	en := e.entry(st.ID)
	en.mu.Lock()
	defer en.mu.Unlock()
	e.stop(en)
	return e.start(ctx, en, st, persist)
}

func (e *Engine) start(ctx context.Context, en *entry, st storage.Stream, persist func() error) error {
	e.mu.Lock()
	closed := e.closed
	e.mu.Unlock()
	if closed {
		return ErrStopped
	}
	if en.run.Load() != nil {
		return persist()
	}

	dj, listener, err := e.listen(st)
	if err != nil {
		e.failed(en, st.ID, err)
		return err
	}
	if err := persist(); err != nil {
		_ = dj.Close()
		_ = listener.Close()
		// After a restart the stream is down now; say why.
		e.failed(en, st.ID, err)
		return err
	}
	s := newStream(e, st)
	if e.o.AutoDJ != nil {
		s.feeder = e.o.AutoDJ.Attach(s)
	}
	go s.loop()
	if e.o.DJ != nil {
		s.endpoints = append(s.endpoints, e.o.DJ(s, dj))
	} else {
		s.listeners = append(s.listeners, dj)
	}
	if e.o.Listener != nil {
		s.endpoints = append(s.endpoints, e.o.Listener(s, listener))
	} else {
		s.listeners = append(s.listeners, listener)
	}
	en.lastError.Store(nil)
	en.run.Store(s)

	e.o.Logger.Info(e.o.Lang.T(i18n.LogStreamStarted), "stream", st.ID, "dj_port", st.DJPort, "listener_port", st.ListenerPort)
	e.publish(st.ID, "stream.state", map[string]any{"state": "running"})
	return nil
}

// listen opens both ports or none.
func (e *Engine) listen(st storage.Stream) (dj, listener net.Listener, err error) {
	open := func(port int) (net.Listener, error) {
		l, err := net.Listen("tcp", net.JoinHostPort(e.o.Bind, strconv.Itoa(port)))
		if err != nil {
			return nil, i18n.NewError(storage.ErrPortInUse, i18n.ErrPortInUse, port).With(map[string]any{"port": port})
		}
		return l, nil
	}
	if dj, err = open(st.DJPort); err != nil {
		return nil, nil, err
	}
	if listener, err = open(st.ListenerPort); err != nil {
		_ = dj.Close()
		return nil, nil, err
	}
	return dj, listener, nil
}

// failed remembers why a stream does not run; after a restart of the server
// nobody listens for events yet.
func (e *Engine) failed(en *entry, id uuid.UUID, err error) {
	// Other errors may name internals; they only go to the log.
	why := &failure{message: e.o.Lang.T(i18n.ErrInternal), code: "internal"}
	var known *i18n.Error
	if errors.As(err, &known) {
		why.message = e.o.Lang.T(known.Key, known.Args...)
		if errors.Is(known, storage.ErrPortInUse) {
			why.code, why.details = "port_in_use", known.Details
		}
	}
	en.lastError.Store(why)
	e.o.Logger.Error(e.o.Lang.T(i18n.LogStreamFailed), "stream", id, "error", err)
	data := map[string]any{"code": "start_failed", "message": why.message, "error_code": why.code}
	if why.details != nil {
		data["details"] = why.details
	}
	e.publish(id, "error", data)
}

// Stop records that the stream shall not run and stops it.
func (e *Engine) Stop(id uuid.UUID, persist func() error) error {
	en := e.entry(id)
	en.mu.Lock()
	defer en.mu.Unlock()
	if err := persist(); err != nil {
		return err
	}
	en.lastError.Store(nil)
	e.stop(en)
	return nil
}

// stop shuts a running stream down; the entry must be locked.
func (e *Engine) stop(en *entry) {
	s := en.run.Load()
	if s == nil {
		return
	}
	s.shutdown()
	en.run.Store(nil)
	e.o.Logger.Info(e.o.Lang.T(i18n.LogStreamStopped), "stream", s.ID)
	e.publish(s.ID, "stream.state", map[string]any{"state": "stopped"})
}

// Restore starts all streams that were running before.
func (e *Engine) Restore(ctx context.Context) error {
	streams, err := e.o.Store.ListStreams(ctx, nil)
	if err != nil {
		return err
	}
	for _, st := range streams {
		if st.Enabled {
			// A failure is recorded for this stream; the others still start.
			_ = e.Start(ctx, st, func() error { return nil })
		}
	}
	return nil
}

// Close stops all streams without changing whether they are meant to run.
func (e *Engine) Close() {
	e.mu.Lock()
	e.closed = true
	entries := make([]*entry, 0, len(e.entries))
	for _, en := range e.entries {
		entries = append(entries, en)
	}
	e.mu.Unlock()
	var wg sync.WaitGroup
	for _, en := range entries {
		wg.Go(func() {
			en.mu.Lock()
			defer en.mu.Unlock()
			e.stop(en)
		})
	}
	wg.Wait()
}

// detached keeps applying a committed change after the request that made it was
// cancelled, e.g. because the client went away.
func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}

// Reconcile applies the stored configuration after a change or deletion.
func (e *Engine) Reconcile(ctx context.Context, id uuid.UUID) {
	ctx, cancel := detached(ctx)
	defer cancel()
	en := e.entry(id)
	en.mu.Lock()
	defer en.mu.Unlock()
	s := en.run.Load()
	if s == nil {
		return
	}
	st, err := e.o.Store.GetStream(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		e.stop(en)
		return
	}
	if err != nil {
		e.o.Logger.Error(e.o.Lang.T(i18n.LogStreamFailed), "stream", id, "error", err)
		return
	}
	s.call(func() { s.configure(st) })
	s.recheckDJ(ctx)
}

// ReconcileDJs disconnects DJs that lost their permission.
func (e *Engine) ReconcileDJs(ctx context.Context) {
	ctx, cancel := detached(ctx)
	defer cancel()
	for _, s := range e.allRunning() {
		s.recheckDJ(ctx)
	}
}

// RestartRequired reports whether a running stream uses other ports than the
// stored ones.
func (e *Engine) RestartRequired(st storage.Stream) bool {
	s := e.running(st.ID)
	return s != nil && (s.djPort != st.DJPort || s.listenerPort != st.ListenerPort)
}

// HoldsPort reports whether the running stream has the port open.
func (e *Engine) HoldsPort(id uuid.UUID, port int) bool {
	s := e.running(id)
	return s != nil && (s.djPort == port || s.listenerPort == port)
}

// Status describes a stream, running or not.
func (e *Engine) Status(st storage.Stream) Status {
	e.mu.Lock()
	en := e.entries[st.ID]
	e.mu.Unlock()
	if en == nil {
		return Status{Program: ProgramOffline, DJ: DJStatus{State: DJNone}}
	}
	if s := en.run.Load(); s != nil {
		return *s.status.Load()
	}
	status := Status{Program: ProgramOffline, DJ: DJStatus{State: DJNone}}
	if why := en.lastError.Load(); why != nil {
		status.LastError, status.LastErrorCode, status.LastErrorDetails = why.message, why.code, why.details
	}
	return status
}

// Skip is Stream.Skip for a running stream.
func (e *Engine) Skip(id uuid.UUID, playback *uuid.UUID) error {
	if s := e.running(id); s != nil {
		return s.Skip(playback)
	}
	return ErrNothing
}

// OnAir is Stream.OnAir for a running stream.
func (e *Engine) OnAir(id uuid.UUID, dj *uuid.UUID) error {
	if s := e.running(id); s != nil {
		return s.OnAir(dj)
	}
	return ErrNothing
}

// Disconnect is Stream.Disconnect for a running stream.
func (e *Engine) Disconnect(id uuid.UUID, dj *uuid.UUID, state *DJState, block time.Duration) error {
	if s := e.running(id); s != nil {
		return s.Disconnect(dj, state, block)
	}
	return ErrNothing
}

func (e *Engine) block(stream, dj uuid.UUID, d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	for k, until := range e.blocks {
		if now.After(until) {
			delete(e.blocks, k)
		}
	}
	if d > 0 {
		e.blocks[blockKey{stream, dj}] = now.Add(d)
	}
}

func (e *Engine) blocked(stream, dj uuid.UUID) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return time.Now().Before(e.blocks[blockKey{stream, dj}])
}

// Blocks returns the running blocks of a stream, the next to end first.
func (e *Engine) Blocks(stream uuid.UUID) []Block {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := time.Now()
	blocks := []Block{}
	for k, until := range e.blocks {
		if k.stream == stream && now.Before(until) {
			blocks = append(blocks, Block{DJ: k.dj, Until: until})
		}
	}
	slices.SortFunc(blocks, func(a, b Block) int {
		return cmp.Or(a.Until.Compare(b.Until), bytes.Compare(a.DJ[:], b.DJ[:]))
	})
	return blocks
}

// Unblock lifts a block; false if none is running.
func (e *Engine) Unblock(stream, dj uuid.UUID) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	key := blockKey{stream, dj}
	running := time.Now().Before(e.blocks[key])
	delete(e.blocks, key)
	return running
}

// AcquireListener counts a connection against the limits. The returned function
// releases it.
func (e *Engine) AcquireListener(ip string) (release func(), err error) {
	settings := e.o.Settings()
	ip = utils.AddressBucket(ip)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.listeners >= settings.MaxListeners || e.byIP[ip] >= settings.MaxListenersPerIP {
		return nil, ErrListenerLimit
	}
	e.listeners++
	e.byIP[ip]++
	return sync.OnceFunc(func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.listeners--
		if e.byIP[ip]--; e.byIP[ip] <= 0 {
			delete(e.byIP, ip)
		}
	}), nil
}

func (e *Engine) publish(id uuid.UUID, eventType string, data map[string]any) {
	e.o.Hub.Publish(utils.Event{Type: eventType, StreamID: &id, Data: data})
}
