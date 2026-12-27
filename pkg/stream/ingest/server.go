package ingest

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/Daries-info/Tonveil/pkg/api/auth"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const (
	helloTimeout = 10 * time.Second
	helloLimit   = 4 * 1024
	messageLimit = 64 * 1024
	pingEvery    = 10 * time.Second
	writeTimeout = 10 * time.Second
	// Not yet logged in, across all ports: maxPending connections, of them
	// pendingPerAddress from one address, each for at most loginTimeout.
	maxPending        = 256
	pendingPerAddress = 8
	loginTimeout      = 30 * time.Second
	// maxPerPort connections per DJ port, maxPerAddress of them from one
	// address. The total leaves room for every pending one, so a port is never
	// full before the gate chooses who has to go.
	maxPerPort    = maxPending + 64
	maxPerAddress = 8
	// Password checks are expensive on purpose: few at once, a short queue, of
	// which one address gets only a part.
	parallelChecks    = 2
	waitingChecks     = 10
	waitingPerAddress = 4
)

// Options configure the DJ ports.
type Options struct {
	Store    *storage.Store
	Certs    *utils.CertHolder
	Lang     i18n.Lang
	Logger   *slog.Logger
	Settings func() storage.Settings
}

// Ingest serves the DJ ports of all streams.
type Ingest struct {
	o       Options
	limiter *auth.Limiter
	gate    *gate
	checks  chan struct{}

	mu      sync.Mutex
	waiting int
	queued  map[string]int

	// dummy is checked for unknown names, so they take as long as known ones.
	dummy string
}

// New prepares the DJ ports.
func New(o Options) (*Ingest, error) {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	dummy, err := auth.HashPassword("no account has this password")
	if err != nil {
		return nil, err
	}
	return &Ingest{
		o: o,
		limiter: auth.NewLimiter(func() (int, time.Duration) {
			s := o.Settings()
			return s.AuthFailureLimit, time.Duration(s.AuthFailureWindowSeconds) * time.Second
		}),
		gate:   newGate(maxPending, pendingPerAddress, loginTimeout),
		checks: make(chan struct{}, parallelChecks),
		queued: map[string]int{},
		dummy:  dummy,
	}, nil
}

// gatedKey is the key of the gated connection in the context of a request.
type gatedKey struct{}

// port is the server of one DJ port.
type port struct {
	in     *Ingest
	stream *stream.Stream
	server *http.Server

	mu     sync.Mutex
	closed bool
	conns  map[*websocket.Conn]struct{}
	work   sync.WaitGroup
}

// Serve accepts DJs of a stream on the listener; it is a stream.Factory.
func (in *Ingest) Serve(s *stream.Stream, l net.Listener) stream.Endpoint {
	p := &port{in: in, stream: s, conns: map[*websocket.Conn]struct{}{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Path, p.handle)
	config := in.o.Certs.TLSConfig()
	config.NextProtos = []string{"http/1.1"}
	p.server = &http.Server{
		Handler:           mux,
		TLSConfig:         config,
		ReadHeaderTimeout: helloTimeout,
		IdleTimeout:       helloTimeout,
		MaxHeaderBytes:    8 * 1024,
		// WebSocket upgrades need HTTP/1.1.
		TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){},
		// Handshake errors carry client addresses; only log them on debug.
		ErrorLog: slog.NewLogLogger(in.o.Logger.Handler(), slog.LevelDebug),
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			if secured, ok := c.(*tls.Conn); ok {
				if conn, ok := secured.NetConn().(*gated); ok {
					return context.WithValue(ctx, gatedKey{}, conn)
				}
			}
			return ctx
		},
	}
	// One request per connection: none waits for a next one.
	p.server.SetKeepAlivesEnabled(false)
	go func() { _ = p.server.ServeTLS(in.gate.listen(limit(l, maxPerPort, maxPerAddress)), "", "") }()
	return p
}

// Close closes the port. DJs were already told why by the stream.
func (p *port) Close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	_ = p.server.Close()

	finished := make(chan struct{})
	go func() { p.work.Wait(); close(finished) }()
	select {
	case <-finished:
		return
	case <-time.After(2 * time.Second):
	}
	p.mu.Lock()
	for c := range p.conns {
		_ = c.CloseNow()
	}
	p.mu.Unlock()
	<-finished
}

func (p *port) track(c *websocket.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	p.conns[c] = struct{}{}
	p.work.Add(1)
	return true
}

func (p *port) untrack(c *websocket.Conn) {
	p.mu.Lock()
	delete(p.conns, c)
	p.mu.Unlock()
	p.work.Done()
}

func (p *port) handle(w http.ResponseWriter, r *http.Request) {
	in := p.in
	conn, ok := r.Context().Value(gatedKey{}).(*gated)
	if !ok {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{Subprotocol}})
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	if !p.track(c) {
		return
	}
	defer p.untrack(c)
	if c.Subprotocol() != Subprotocol {
		_ = c.Close(websocket.StatusPolicyViolation, "subprotocol "+Subprotocol+" required")
		return
	}

	// Not r.Context(): it does not end for hijacked connections.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	c.SetReadLimit(helloLimit)
	hello, code := readHello(ctx, c)
	if code != "" {
		p.refuse(c, code)
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	dj, code, err := in.authenticate(ctx, conn, p.stream, host, hello)
	if err != nil {
		in.o.Logger.Error(in.o.Lang.T(i18n.LogRequestFailed), "stream", p.stream.ID, "error", err)
		_ = c.Close(websocket.StatusInternalError, "")
		return
	}
	if code != "" {
		p.refuse(c, code)
		return
	}
	// Logged in, unless the place was given away and the connection closed.
	if !in.gate.leave(conn) {
		return
	}
	session, err := p.stream.Login(ctx, dj)
	if err != nil {
		var refused stream.Code
		if !errors.As(err, &refused) {
			refused = stream.CodeStreamStopped
		}
		p.refuse(c, refused)
		return
	}
	c.SetReadLimit(messageLimit)
	in.o.Logger.Info(in.o.Lang.T(i18n.LogDJConnected), "stream", p.stream.ID, "dj", dj.ID)
	signedOff := p.run(ctx, c, session, hello.Format)
	in.o.Logger.Info(in.o.Lang.T(i18n.LogDJLeft), "stream", p.stream.ID, "dj", dj.ID, "signed_off", signedOff)
}

// refuse tells the client why and closes.
func (p *port) refuse(c *websocket.Conn, code stream.Code) {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	_ = wsjson.Write(ctx, c, ServerMessage{Type: TypeError, Code: string(code), Message: p.in.o.Lang.T(code.Text())})
	_ = c.Close(websocket.StatusPolicyViolation, string(code))
}

func readHello(ctx context.Context, c *websocket.Conn) (Hello, stream.Code) {
	ctx, cancel := context.WithTimeout(ctx, helloTimeout)
	defer cancel()
	var hello Hello
	if err := wsjson.Read(ctx, c, &hello); err != nil || hello.Type != TypeHello {
		return hello, stream.CodeBadMessage
	}
	return hello, ""
}

// enqueue takes a place in the queue of password checks.
func (in *Ingest) enqueue(bucket string) bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.waiting >= waitingChecks || in.queued[bucket] >= waitingPerAddress {
		return false
	}
	in.waiting++
	in.queued[bucket]++
	return true
}

func (in *Ingest) dequeue(bucket string) {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.waiting--
	if in.queued[bucket]--; in.queued[bucket] == 0 {
		delete(in.queued, bucket)
	}
}

// authenticate checks name, password and permission for the stream.
func (in *Ingest) authenticate(ctx context.Context, conn *gated, s *stream.Stream, addr string, hello Hello) (storage.DJ, stream.Code, error) {
	var none storage.DJ
	if blocked, _ := in.limiter.Blocked(addr); blocked {
		return none, stream.CodeRateLimited, nil
	}
	bucket := utils.AddressBucket(addr)
	if !in.enqueue(bucket) {
		return none, stream.CodeRateLimited, nil
	}
	defer in.dequeue(bucket)
	// Not to be given away while the password is checked.
	if !in.gate.check(conn, true) {
		return none, stream.CodeRateLimited, nil
	}
	defer in.gate.check(conn, false)
	select {
	case in.checks <- struct{}{}:
		defer func() { <-in.checks }()
	case <-time.After(helloTimeout):
		return none, stream.CodeRateLimited, nil
	}
	// Others may have failed while this one was waiting.
	if blocked, _ := in.limiter.Blocked(addr); blocked {
		return none, stream.CodeRateLimited, nil
	}

	dj, err := in.o.Store.DJByUsername(ctx, hello.Username)
	unknown := errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalid)
	if err != nil && !unknown {
		return none, "", err
	}
	hash := dj.PasswordHash
	if unknown {
		hash = in.dummy
	}
	ok, err := auth.VerifyPassword(hello.Password, hash)
	if err != nil {
		return none, "", err
	}
	switch {
	case unknown || !ok:
		in.limiter.Fail(addr)
		return none, stream.CodeAuthFailed, nil
	case !dj.Enabled || !contains(dj, s):
		return none, stream.CodeNotAllowed, nil
	case !validFormat(hello.Format):
		return none, stream.CodeUnsupportedFormat, nil
	}
	return dj, "", nil
}
