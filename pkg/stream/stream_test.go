package stream_test

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/api/auth"
	"github.com/Daries-info/Tonveil/pkg/listener"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/storage/storagetest"
	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/stream/ingest"
	"github.com/Daries-info/Tonveil/pkg/utils"
)

const password = "a-long-dj-password"

type harness struct {
	t        *testing.T
	store    *storage.Store
	engine   *stream.Engine
	hub      *utils.Hub
	settings atomic.Pointer[storage.Settings]

	mu       sync.Mutex
	encoders []audio.Codec
	decoders []audio.Codec
	// opened is the stream that was started last.
	opened *stream.Stream
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func newHarness(t *testing.T) *harness {
	t.Helper()
	store, _ := storagetest.New(t)
	h := &harness{t: t, store: store, hub: utils.NewHub()}
	settings, err := store.GetSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	h.settings.Store(&settings)
	h.engine = h.newEngine()
	t.Cleanup(func() { h.engine.Close() })
	return h
}

func (h *harness) newEngine() *stream.Engine {
	certPEM, keyPEM, err := utils.SelfSigned()
	if err != nil {
		h.t.Fatal(err)
	}
	cert, err := utils.ParseCertificate(certPEM, keyPEM)
	if err != nil {
		h.t.Fatal(err)
	}
	certs := &utils.CertHolder{}
	certs.Set(cert)
	load := func() storage.Settings { return *h.settings.Load() }
	djs, err := ingest.New(ingest.Options{Store: h.store, Certs: certs, Logger: quiet, Settings: load})
	if err != nil {
		h.t.Fatal(err)
	}
	return stream.New(stream.Options{
		Store: h.store, Hub: h.hub, Logger: quiet, Bind: "127.0.0.1", Settings: load,
		DJ: func(s *stream.Stream, l net.Listener) stream.Endpoint {
			h.mu.Lock()
			h.opened = s
			h.mu.Unlock()
			return djs.Serve(s, l)
		},
		Listener: listener.New(listener.Options{Certs: certs, Logger: quiet}).Serve,
		Codecs: stream.Codecs{Decoder: func(format string) (audio.Codec, error) {
			c, err := audio.NewDecoder(format)
			if err == nil {
				h.mu.Lock()
				h.decoders = append(h.decoders, c)
				h.mu.Unlock()
			}
			return c, err
		}, Encoder: func(v audio.Variant) (audio.Codec, error) {
			c, err := audio.NewEncoder(v)
			if err == nil {
				h.mu.Lock()
				h.encoders = append(h.encoders, c)
				h.mu.Unlock()
			}
			return c, err
		}},
	})
}

func (h *harness) encoderCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.encoders)
}

func freePort(port int) bool {
	l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	_ = l.Close()
	return true
}

func (h *harness) createStream(name string, graceSeconds int) storage.Stream {
	h.t.Helper()
	var created storage.Stream
	err := h.store.InTx(h.t.Context(), func(q storage.Queries) error {
		var err error
		created, err = q.CreateStream(h.t.Context(), storage.Stream{
			Name: name, Timezone: "UTC", GraceSeconds: graceSeconds, DJBufferMS: 500, DefaultBitrate: 128,
		}, storage.PortRequest{RangeMin: 21000, RangeMax: 21999, Free: freePort})
		return err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return created
}

func (h *harness) createDJ(name, displayName string, streams ...storage.Stream) storage.DJ {
	h.t.Helper()
	hash, err := auth.HashPassword(password)
	if err != nil {
		h.t.Fatal(err)
	}
	dj, err := h.store.CreateDJ(h.t.Context(), storage.DJ{Username: name, DisplayName: displayName, PasswordHash: hash, Enabled: true})
	if err != nil {
		h.t.Fatal(err)
	}
	for _, s := range streams {
		if _, err := h.store.GrantDJ(h.t.Context(), s.ID, dj.ID); err != nil {
			h.t.Fatal(err)
		}
	}
	return dj
}

func (h *harness) start(st storage.Stream) {
	h.t.Helper()
	err := h.engine.Start(h.t.Context(), st, func() error {
		return h.store.SetStreamEnabled(context.Background(), st.ID, true)
	})
	if err != nil {
		h.t.Fatal(err)
	}
}

// ---- DJ side ----

type djConn struct {
	t        *testing.T
	c        *websocket.Conn
	first    ingest.ServerMessage
	messages chan ingest.ServerMessage
	stopTone context.CancelFunc
	toneDone chan struct{}
}

func insecure() *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, DisableKeepAlives: true}}
}

func rawDial(t *testing.T, st storage.Stream) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, fmt.Sprintf("wss://127.0.0.1:%d/live", st.DJPort),
		&websocket.DialOptions{HTTPClient: insecure(), Subprotocols: []string{ingest.Subprotocol}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	return c
}

// dial logs in and returns the connection with the answer of the server.
func dial(t *testing.T, st storage.Stream, user, pass, format string) *djConn {
	t.Helper()
	d := &djConn{t: t, c: rawDial(t, st), messages: make(chan ingest.ServerMessage, 100)}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := wsjson.Write(ctx, d.c, ingest.Hello{Type: ingest.TypeHello, Username: user, Password: pass, Format: format}); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Read(ctx, d.c, &d.first); err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(d.messages)
		for {
			var m ingest.ServerMessage
			if err := wsjson.Read(context.Background(), d.c, &m); err != nil {
				return
			}
			select {
			case d.messages <- m:
			default:
			}
		}
	}()
	return d
}

func (d *djConn) mustBeOnAir() *djConn {
	d.t.Helper()
	if d.first.Type != ingest.TypeWelcome {
		d.t.Fatalf("login refused: %+v", d.first)
	}
	return d
}

func (d *djConn) mustBeRefused(code stream.Code) {
	d.t.Helper()
	if d.first.Type != ingest.TypeError || d.first.Code != string(code) || d.first.Message == "" {
		d.t.Fatalf("got %+v, want error %s", d.first, code)
	}
}

// expectError waits for the server to end the connection with code.
func (d *djConn) expectError(code stream.Code) {
	d.t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case m, ok := <-d.messages:
			if !ok {
				d.t.Fatalf("closed without error %s", code)
			}
			if m.Type == ingest.TypeError {
				if m.Code != string(code) {
					d.t.Fatalf("error %s, want %s", m.Code, code)
				}
				return
			}
		case <-timeout:
			d.t.Fatalf("no error %s", code)
		}
	}
}

// pcm is a 20 ms block of a 440 Hz tone as s16le.
func pcm(block int, amplitude float64) []byte {
	b := make([]byte, audio.BlockFrames*4)
	for i := range audio.BlockFrames {
		v := int16(amplitude * 32767 * math.Sin(2*math.Pi*440*float64(block*audio.BlockFrames+i)/audio.Rate))
		binary.LittleEndian.PutUint16(b[i*4:], uint16(v))
		binary.LittleEndian.PutUint16(b[i*4+2:], uint16(v))
	}
	return b
}

// play sends a tone in real time until silent is called or the test ends.
func (d *djConn) play(amplitude float64) {
	ctx, cancel := context.WithCancel(context.Background())
	d.stopTone, d.toneDone = cancel, make(chan struct{})
	d.t.Cleanup(cancel)
	go func() {
		defer close(d.toneDone)
		start := time.Now()
		for block := 0; ; block++ {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(start.Add(time.Duration(block) * audio.BlockDuration))):
			}
			if d.c.Write(context.Background(), websocket.MessageBinary, pcm(block, amplitude)) != nil {
				return
			}
		}
	}()
}

func (d *djConn) quiet() {
	d.stopTone()
	<-d.toneDone
}

func (d *djConn) bye() {
	d.t.Helper()
	d.quiet()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := wsjson.Write(ctx, d.c, ingest.ClientMessage{Type: ingest.TypeBye}); err != nil {
		d.t.Fatal(err)
	}
	for range d.messages {
	}
}

// ---- listener side ----

type listening struct {
	t      *testing.T
	resp   *http.Response
	cancel context.CancelFunc
	joined time.Time

	mu   sync.Mutex
	data []byte
	err  error
}

func listen(t *testing.T, scheme string, st storage.Stream, query string, header ...string) *listening {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	url := fmt.Sprintf("%s://127.0.0.1:%d/stream%s", scheme, st.ListenerPort, query)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	l := &listening{t: t, cancel: cancel, joined: time.Now()}
	if l.resp, err = insecure().Do(req); err != nil {
		t.Fatal(err)
	}
	if l.resp.StatusCode != 200 {
		return l
	}
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := l.resp.Body.Read(buf)
			l.mu.Lock()
			l.data = append(l.data, buf[:n]...)
			l.err = err
			l.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return l
}

func (l *listening) bytes() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.data)
}

func (l *listening) ended() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err != nil
}

// levels decodes MP3 and returns the RMS of every 100 ms.
func levels(t *testing.T, mp3 []byte) []float64 {
	t.Helper()
	dec, err := audio.NewDecoder(audio.FormatMP3)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = dec.Write(mp3)
		_ = dec.CloseWrite()
	}()
	raw, err := io.ReadAll(dec)
	if err != nil {
		t.Fatal(err)
	}
	_ = dec.Wait()
	samples := audio.DecodeF32LE(nil, raw)
	const window = audio.Rate / 10 * audio.Channels
	var result []float64
	for i := 0; i+window <= len(samples); i += window {
		var sum float64
		for _, v := range samples[i : i+window] {
			sum += float64(v) * float64(v)
		}
		result = append(result, math.Sqrt(sum/window))
	}
	return result
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timeout waiting for " + what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ffmpegChildren counts the converter processes of this test.
func ffmpegChildren(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, e := range entries {
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		s := string(stat)
		fields := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
		if strings.Contains(s, "(ffmpeg)") && len(fields) > 1 && fields[1] == strconv.Itoa(os.Getpid()) {
			count++
		}
	}
	return count
}

// ---- tests ----

func TestLoginRules(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("rules", 1)
	other := h.createStream("other", 60)
	h.createDJ("anna", "Anna", st)
	h.createDJ("ben", "Ben", st)
	h.createDJ("carl", "Carl", other)
	h.start(st)

	dial(t, st, "anna", "wrong-password", "pcm").mustBeRefused(stream.CodeAuthFailed)
	dial(t, st, "nobody", password, "pcm").mustBeRefused(stream.CodeAuthFailed)
	dial(t, st, "carl", password, "pcm").mustBeRefused(stream.CodeNotAllowed)
	dial(t, st, "anna", password, "flac").mustBeRefused(stream.CodeUnsupportedFormat)

	first := dial(t, st, "Anna", password, "pcm").mustBeOnAir() // names ignore case
	dial(t, st, "ben", password, "pcm").mustBeRefused(stream.CodeStreamBusy)
	// The same DJ takes over; the old connection is told not to return.
	second := dial(t, st, "anna", password, "pcm").mustBeOnAir()
	first.expectError(stream.CodeReplaced)

	// A lost connection reserves the place until the grace period ends.
	_ = second.c.CloseNow()
	waitFor(t, "grace", func() bool { return h.engine.Status(st).DJ.State == stream.DJGrace })
	dial(t, st, "ben", password, "pcm").mustBeRefused(stream.CodeSlotReserved)
	third := dial(t, st, "anna", password, "pcm").mustBeOnAir()
	_ = third.c.CloseNow()
	waitFor(t, "the end of the grace period", func() bool { return h.engine.Status(st).DJ.State == stream.DJNone })
	ben := dial(t, st, "ben", password, "pcm").mustBeOnAir()

	// Signing off frees the place at once.
	ben.play(0.3)
	ben.bye()
	waitFor(t, "a free place", func() bool { return h.engine.Status(st).DJ.State == stream.DJNone })

	// Disconnected by the API: kept out, unless the block is zero.
	anna := dial(t, st, "anna", password, "pcm").mustBeOnAir()
	if err := h.engine.Disconnect(st.ID, nil, nil, time.Minute); err != nil {
		t.Fatal(err)
	}
	anna.expectError(stream.CodeBlocked)
	dial(t, st, "anna", password, "pcm").mustBeRefused(stream.CodeBlocked)
	ben = dial(t, st, "ben", password, "pcm").mustBeOnAir()
	h.engine.Disconnect(st.ID, nil, nil, 0)
	ben.expectError(stream.CodeBlocked)
	dial(t, st, "ben", password, "pcm").mustBeOnAir()
	h.engine.Disconnect(st.ID, nil, nil, 0)
	if h.engine.Disconnect(st.ID, nil, nil, 0) != stream.ErrNothing {
		t.Error("there was nobody left")
	}
}

func TestPermissionWithdrawn(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("revoke", 60)
	dj := h.createDJ("anna", "", st)
	h.start(st)
	conn := dial(t, st, "anna", password, "pcm").mustBeOnAir()
	if err := h.store.RevokeDJ(t.Context(), st.ID, dj.ID); err != nil {
		t.Fatal(err)
	}
	h.engine.ReconcileDJs(t.Context())
	conn.expectError(stream.CodeNotAllowed)
	if state := h.engine.Status(st).DJ.State; state != stream.DJNone {
		t.Errorf("a withdrawn DJ keeps no place: %s", state)
	}
}

// A login that was checked before the access was withdrawn must not get through.
func TestPermissionWithdrawnDuringLogin(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("race", 60)
	h.createDJ("anna", "", st)
	h.start(st)
	stale, err := h.store.DJByUsername(t.Context(), "anna")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.RevokeDJ(t.Context(), st.ID, stale.ID); err != nil {
		t.Fatal(err)
	}
	session, err := h.opened.Login(t.Context(), stale)
	if session != nil || !errors.Is(err, stream.CodeNotAllowed) {
		t.Fatalf("login with a stale permission: %v", err)
	}
	if state := h.engine.Status(st).DJ.State; state != stream.DJNone {
		t.Errorf("the place is taken: %s", state)
	}
}

func TestDecoderCrashReservesThePlace(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("decoder", 60)
	h.createDJ("anna", "", st)
	h.start(st)
	conn := dial(t, st, "anna", password, "mp3").mustBeOnAir()
	sendMP3(t, conn, 2*time.Second)
	h.mu.Lock()
	h.decoders[0].Kill()
	h.mu.Unlock()
	conn.expectError(stream.CodeDecoderFailed)
	waitFor(t, "grace", func() bool { return h.engine.Status(st).DJ.State == stream.DJGrace })
	dial(t, st, "anna", password, "mp3").mustBeOnAir()
}

// A DJ who stops delivering audio is reported; committed changes are applied
// even when the request that made them is already cancelled.
func TestStallAndCancelledRequest(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("stall", 60)
	dj := h.createDJ("anna", "", st)
	h.start(st)
	events := h.hub.Subscribe(uuid.Nil, nil)
	defer events.Cancel()
	noProgram := func() {
		t.Helper()
		timeout := time.After(10 * time.Second)
		for {
			select {
			case e := <-events.Events:
				if e.Type == "error" && e.Data["code"] == "no_program" {
					return
				}
			case <-timeout:
				t.Fatal("no error event")
			}
		}
	}

	conn := dial(t, st, "anna", password, "pcm").mustBeOnAir()
	conn.play(0.3)
	time.Sleep(1500 * time.Millisecond)
	conn.quiet() // still connected, but nothing arrives
	noProgram()
	if state := h.engine.Status(st).DJ.State; state != stream.DJLive {
		t.Errorf("the DJ is %s", state)
	}

	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := h.store.RevokeDJ(t.Context(), st.ID, dj.ID); err != nil {
		t.Fatal(err)
	}
	h.engine.ReconcileDJs(cancelled)
	conn.expectError(stream.CodeNotAllowed)
	if err := h.store.DeleteStream(t.Context(), st.ID); err != nil {
		t.Fatal(err)
	}
	h.engine.Reconcile(cancelled, st.ID)
	if h.engine.Status(st).Running {
		t.Error("a deleted stream keeps running")
	}
}

func TestBadMessagesOnlyHitTheirConnection(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("bad", 0)
	h.createDJ("anna", "", st)
	h.start(st)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	// Audio before the login, and a login that is too large.
	for _, message := range [][]byte{[]byte("\x00\x01"), []byte(`{"type":"hello","username":"` + strings.Repeat("a", 8000) + `"}`)} {
		c := rawDial(t, st)
		if err := c.Write(ctx, websocket.MessageText, message); err != nil {
			t.Fatal(err)
		}
		for {
			if _, _, err := c.Read(ctx); err != nil {
				break
			}
		}
	}

	conn := dial(t, st, "anna", password, "pcm").mustBeOnAir()
	_ = conn.c.Write(ctx, websocket.MessageText, []byte("{not json"))
	conn.expectError(stream.CodeBadMessage)

	conn = dial(t, st, "anna", password, "pcm").mustBeOnAir()
	_ = conn.c.Write(ctx, websocket.MessageBinary, make([]byte, 100_000))
	for range conn.messages {
	}

	// Much faster than real time.
	conn = dial(t, st, "anna", password, "pcm").mustBeOnAir()
	for range 200 { // 32 s of audio at once
		if conn.c.Write(ctx, websocket.MessageBinary, make([]byte, 30_720)) != nil {
			break
		}
	}
	conn.expectError(stream.CodeTooFast)

	// Data that is not the announced format.
	conn = dial(t, st, "anna", password, "ogg_opus").mustBeOnAir()
	_ = conn.c.Write(ctx, websocket.MessageBinary, []byte(strings.Repeat("this is no audio ", 500)))
	conn.expectError(stream.CodeUnsupportedFormat)

	dial(t, st, "anna", password, "pcm").mustBeOnAir()
}

// The listener stays connected while DJs come and go and hears their audio.
func TestAudioReachesListeners(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("Radio", 1)
	h.createDJ("anna", "Anna", st)
	h.createDJ("ben", "Ben", st)
	h.start(st)

	l := listen(t, "http", st, "", "Icy-MetaData", "1")
	if l.resp.Header.Get("Content-Type") != "audio/mpeg" || l.resp.Header.Get("Icy-Metaint") != "16000" ||
		l.resp.Header.Get("Icy-Name") != "Radio" || len(l.resp.TransferEncoding) != 0 && l.resp.TransferEncoding[0] == "chunked" {
		t.Errorf("headers: %v %v", l.resp.Header, l.resp.TransferEncoding)
	}
	time.Sleep(2 * time.Second) // silence

	anna := dial(t, st, "anna", password, "pcm").mustBeOnAir()
	anna.play(0.5)
	_ = wsjson.Write(t.Context(), anna.c, ingest.ClientMessage{Type: ingest.TypeTitle, Title: "First '; song"})
	time.Sleep(3 * time.Second)
	if status := h.engine.Status(st); status.Program != stream.ProgramDJ || status.Title != "First '; song" || status.Listeners != 1 {
		t.Errorf("status: %+v", status)
	}
	anna.bye()
	time.Sleep(2 * time.Second) // silence again

	ben := dial(t, st, "ben", password, "mp3").mustBeOnAir()
	sendMP3(t, ben, 3*time.Second)
	time.Sleep(2 * time.Second)
	if l.ended() {
		t.Fatal("the listener was disconnected")
	}

	mp3, titles := splitICY(t, l.bytes())
	for _, want := range []string{"Radio", "First ’; song", "Ben"} {
		if !slices.Contains(titles, want) {
			t.Errorf("title %q missing in %q", want, titles)
		}
	}
	if slices.Contains(titles, "anna") || slices.Contains(titles, "ben") {
		t.Error("user names must never reach listeners")
	}
	// Loud and quiet stretches in this order: silence, Anna, silence, Ben.
	var shape []string
	run, last := 0, ""
	for _, v := range levels(t, mp3) {
		now := "quiet"
		if v > 0.2 {
			now = "loud"
		}
		if now == last {
			run++
		} else {
			last, run = now, 1
		}
		if run == 5 && (len(shape) == 0 || shape[len(shape)-1] != now) {
			shape = append(shape, now)
		}
	}
	if got := strings.Join(shape, " "); got != "quiet loud quiet loud quiet" {
		t.Errorf("program heard: %s", got)
	}
}

// sendMP3 sends an MP3 tone of the given length at playing speed.
func sendMP3(t *testing.T, d *djConn, length time.Duration) {
	t.Helper()
	enc, err := audio.NewEncoder(audio.Variant{Format: audio.FormatMP3, Kbit: 192})
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]float32, audio.Frames(length)*audio.Channels)
	for i := range samples {
		samples[i] = float32(0.5 * math.Sin(2*math.Pi*440*float64(i/2)/audio.Rate))
	}
	go func() {
		_, _ = enc.Write(audio.AppendF32LE(nil, samples))
		_ = enc.CloseWrite()
	}()
	data, err := io.ReadAll(enc)
	if err != nil {
		t.Fatal(err)
	}
	_ = enc.Wait()
	const chunk = 2400 // 100 ms at 192 kbit/s
	start := time.Now()
	for i := 0; i*chunk < len(data); i++ {
		time.Sleep(time.Until(start.Add(time.Duration(i) * 100 * time.Millisecond)))
		if err := d.c.Write(t.Context(), websocket.MessageBinary, data[i*chunk:min(len(data), (i+1)*chunk)]); err != nil {
			t.Fatal(err)
		}
	}
}

// splitICY separates audio and titles.
func splitICY(t *testing.T, data []byte) (mp3 []byte, titles []string) {
	t.Helper()
	for len(data) > 16000 {
		mp3 = append(mp3, data[:16000]...)
		data = data[16000:]
		n := int(data[0]) * 16
		if len(data) < 1+n {
			break
		}
		if n > 0 {
			meta := strings.TrimRight(string(data[1:1+n]), "\x00")
			title, ok := strings.CutPrefix(meta, "StreamTitle='")
			title, ok2 := strings.CutSuffix(title, "';")
			if !ok || !ok2 {
				t.Fatalf("metadata %q", meta)
			}
			titles = append(titles, title)
		}
		data = data[1+n:]
	}
	return append(mp3, data...), titles
}

func TestListeners(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("many", 0)
	h.start(st)
	time.Sleep(2 * time.Second) // until there is something to send at once

	var all []*listening
	var wg sync.WaitGroup
	var mu sync.Mutex
	for range 10 {
		wg.Go(func() {
			l := listen(t, "http", st, "")
			mu.Lock()
			all = append(all, l)
			mu.Unlock()
		})
	}
	wg.Wait()
	// One that never reads its data must not slow the others down.
	slow, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(st.ListenerPort))
	if err != nil {
		t.Fatal(err)
	}
	defer slow.Close()
	_ = slow.(*net.TCPConn).SetReadBuffer(1024)
	fmt.Fprintf(slow, "GET /stream HTTP/1.1\r\nHost: x\r\n\r\n")

	time.Sleep(3 * time.Second)
	if n := h.encoderCount(); n != 1 {
		t.Errorf("%d encoders for one bitrate", n)
	}
	// 128 kbit/s: 16000 bytes per second plus 1.5 s at once.
	for i, l := range all {
		if n := len(l.bytes()); n < 55_000 || n > 85_000 {
			t.Errorf("listener %d got %d bytes after 3 s", i, n)
		}
	}
	waitFor(t, "11 listeners", func() bool { return h.engine.Status(st).Listeners == 11 })

	secure := listen(t, "https", st, "?bitrate=320")
	time.Sleep(time.Second)
	if secure.resp.TLS == nil || len(secure.bytes()) < 60_000 {
		t.Errorf("HTTPS at 320k: %d bytes", len(secure.bytes()))
	}

	for _, query := range []string{"?bitrate=64", "?format=flac", "?bitrate=abc"} {
		if l := listen(t, "http", st, query); l.resp.StatusCode != 400 {
			t.Errorf("%s: %d", query, l.resp.StatusCode)
		}
	}
	head, err := insecure().Head(fmt.Sprintf("http://127.0.0.1:%d/stream?bitrate=256", st.ListenerPort))
	if err != nil || head.StatusCode != 200 || h.encoderCount() != 2 {
		t.Errorf("HEAD must not start an encoder: %v %v, %d encoders", head.Status, err, h.encoderCount())
	}

	resp, err := insecure().Get(fmt.Sprintf("https://127.0.0.1:%d/status", st.ListenerPort))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var status map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil || status["name"] != "many" ||
		status["on_air"] != false || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("status: %v %v", status, err)
	}

	// Limits apply to new connections at once.
	settings := *h.settings.Load()
	// The default variant takes no place, so 320k is the one that counts.
	settings.MaxEncoders, settings.MaxListenersPerIP = 1, 20
	h.settings.Store(&settings)
	if l := listen(t, "http", st, "?bitrate=192"); l.resp.StatusCode != 503 {
		t.Errorf("encoder limit: %d", l.resp.StatusCode)
	}
	settings.MaxListenersPerIP = 1
	h.settings.Store(&settings)
	if l := listen(t, "http", st, ""); l.resp.StatusCode != 503 {
		t.Errorf("listener limit: %d", l.resp.StatusCode)
	}
}

func TestEncoderCrashKeepsListeners(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("crash", 0)
	h.start(st)
	l := listen(t, "http", st, "")
	waitFor(t, "audio", func() bool { return len(l.bytes()) > 0 })

	h.mu.Lock()
	h.encoders[0].Kill()
	h.mu.Unlock()
	waitFor(t, "a new encoder", func() bool { return h.encoderCount() == 2 })
	before := len(l.bytes())
	waitFor(t, "audio after the crash", func() bool { return len(l.bytes()) > before+32_000 })
	if l.ended() {
		t.Error("the listener was disconnected")
	}
}

func TestStopLeavesNothingBehind(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("clean", 60)
	h.createDJ("anna", "", st)
	// Warm up once, so lazily started goroutines do not count.
	h.start(st)
	stop := func() {
		if err := h.engine.Stop(st.ID, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	stop()
	time.Sleep(200 * time.Millisecond)
	goroutines := runtime.NumGoroutine()

	for range 3 {
		h.start(st)
		conn := dial(t, st, "anna", password, "mp3").mustBeOnAir()
		l := listen(t, "http", st, "")
		silent, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(st.ListenerPort))
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "audio", func() bool { return len(l.bytes()) > 0 })
		if ffmpegChildren(t) != 2 {
			t.Errorf("%d ffmpeg processes, want decoder and encoder", ffmpegChildren(t))
		}
		stop()
		conn.expectError(stream.CodeStreamStopped)
		waitFor(t, "the listener to be disconnected", l.ended)
		if _, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(st.DJPort)); !errors.Is(err, syscall.ECONNREFUSED) {
			t.Errorf("the DJ port is still open: %v", err)
		}
		// The connection that never sent anything ends with the sniffer timeout.
		_ = silent.Close()
		waitFor(t, "ffmpeg to end", func() bool { return ffmpegChildren(t) == 0 })
	}
	deadline := time.Now().Add(15 * time.Second)
	for runtime.NumGoroutine() > goroutines+2 {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<20)
			t.Fatalf("%d goroutines, %d before:\n%s", runtime.NumGoroutine(), goroutines, buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestRestoreAndPortConflicts(t *testing.T) {
	h := newHarness(t)
	running := h.createStream("running", 0)
	stopped := h.createStream("stopped", 0)
	busy := h.createStream("busy", 0)
	h.start(running)

	// A foreign program holds the port: the start fails, nothing is recorded.
	blocker, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(busy.ListenerPort))
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	persisted := false
	err = h.engine.Start(t.Context(), busy, func() error { persisted = true; return nil })
	if !errors.Is(err, storage.ErrPortInUse) || persisted {
		t.Fatalf("start on a busy port: %v, persisted %v", err, persisted)
	}
	if !freePort(busy.DJPort) {
		t.Error("the DJ port stayed open")
	}
	if status := h.engine.Status(busy); status.Running || status.LastError == "" || status.LastErrorCode != "port_in_use" ||
		status.LastErrorDetails["port"] != busy.ListenerPort {
		t.Errorf("status: %+v", status)
	}
	if err := h.store.SetStreamEnabled(t.Context(), busy.ID, true); err != nil {
		t.Fatal(err)
	}

	// Server restart: enabled streams come back, failures do not stop others.
	h.engine.Close()
	if !freePort(running.DJPort) {
		t.Fatal("closing the engine must close the ports")
	}
	h.engine = h.newEngine()
	if err := h.engine.Restore(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !h.engine.Status(running).Running || h.engine.Status(stopped).Running {
		t.Error("only enabled streams are restored")
	}
	if status := h.engine.Status(busy); status.Running || status.LastError == "" || status.LastErrorCode != "port_in_use" {
		t.Errorf("status of the failed stream: %+v", status)
	}

	// Changing ports takes effect with a restart.
	moved := running
	moved.DJPort = running.DJPort + 500
	if !h.engine.RestartRequired(moved) || h.engine.RestartRequired(running) {
		t.Error("restart_required")
	}
	if !h.engine.HoldsPort(running.ID, running.DJPort) || h.engine.HoldsPort(stopped.ID, running.DJPort) {
		t.Error("HoldsPort")
	}

	// Deleting a running stream stops it.
	if err := h.store.DeleteStream(t.Context(), running.ID); err != nil {
		t.Fatal(err)
	}
	h.engine.Reconcile(t.Context(), running.ID)
	if !freePort(running.ListenerPort) {
		t.Error("a deleted stream keeps its ports")
	}
}

// The time between a DJ sending a sound and a listener being able to hear it: a
// player starts at once and plays in real time, so the position of the sound in
// the received audio tells when it is played.
func TestLatency(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("latency", 0)
	if err := h.store.InTx(t.Context(), func(q storage.Queries) error {
		next := st
		next.DJBufferMS = 2000
		var err error
		st, err = q.UpdateStream(t.Context(), st, next, storage.PortRequest{})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	h.createDJ("anna", "", st)
	h.start(st)

	conn := dial(t, st, "anna", password, "pcm").mustBeOnAir()
	conn.play(0) // silence
	time.Sleep(3 * time.Second)
	l := listen(t, "http", st, "")
	time.Sleep(time.Second)
	conn.quiet()
	marked := time.Now()
	conn.play(0.5)
	time.Sleep(6 * time.Second)

	heard := -1
	for i, v := range levels(t, l.bytes()) {
		if v > 0.2 {
			heard = i
			break
		}
	}
	if heard < 0 {
		t.Fatal("the tone never arrived")
	}
	latency := l.joined.Add(time.Duration(heard) * 100 * time.Millisecond).Sub(marked)
	t.Logf("delay from DJ to listener without the player's own buffer: %v", latency.Round(100*time.Millisecond))
	if latency < 2*time.Second || latency > 4500*time.Millisecond {
		t.Errorf("delay %v, expected about 3.5 s", latency)
	}
}

// idle opens a connection to a DJ port from another loopback address and never
// says hello. It may be turned away.
func idle(t *testing.T, address string, st storage.Stream) {
	t.Helper()
	from := &http.Client{Transport: &http.Transport{
		TLSClientConfig: insecure().Transport.(*http.Transport).TLSClientConfig,
		DialContext:     (&net.Dialer{LocalAddr: &net.TCPAddr{IP: net.ParseIP(address)}}).DialContext,
	}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, fmt.Sprintf("wss://127.0.0.1:%d%s", st.DJPort, ingest.Path),
		&websocket.DialOptions{HTTPClient: from, Subprotocols: []string{ingest.Subprotocol}})
	if err == nil {
		t.Cleanup(func() { _ = c.CloseNow() })
	}
}

// Connections that never log in do not keep a DJ out, neither many from one
// address on several ports nor a full gate from many addresses.
func TestDJGetsInPastIdleConnections(t *testing.T) {
	h := newHarness(t)
	var streams []storage.Stream
	for i := range 5 {
		st := h.createStream(fmt.Sprint("radio", i), 10)
		h.createDJ(fmt.Sprint("dj", i), "", st)
		h.start(st)
		streams = append(streams, st)
	}

	// A DJ who gets in can send and sign off.
	send := func(st storage.Stream, user string) {
		t.Helper()
		c := dial(t, st, user, password, "pcm").mustBeOnAir()
		c.play(0.5)
		c.bye()
	}

	for _, st := range streams[:4] {
		for range 8 {
			idle(t, "127.0.0.2", st)
		}
	}
	send(streams[4], "dj4")

	// 32 addresses with all their places fill the gate.
	for i := range 32 {
		for range 8 {
			idle(t, fmt.Sprintf("127.0.1.%d", i+1), streams[0])
		}
	}
	send(streams[0], "dj0")
}
