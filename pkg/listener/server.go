// Package listener serves the public port of a stream over HTTP and HTTPS on
// the same port. It never logs addresses of listeners.
package listener

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const (
	// sniffTimeout is how long a connection may take to send its first byte,
	// sniffing how many may be waiting for that at once.
	sniffTimeout = 10 * time.Second
	sniffing     = 512
	// writeTimeout ends listeners that do not take data any more.
	writeTimeout = 10 * time.Second
	// metaInterval is the number of audio bytes between two ICY titles.
	metaInterval = 16000
	// maxMeta is the largest ICY block: the length byte counts in 16 bytes.
	maxMeta = 255 * 16
	// pendingPerAddress is how many connections of one address a port keeps
	// that are not listening yet, so silent connections cannot block it.
	pendingPerAddress = 32
	// sendBuffer is the kernel buffer per connection. A larger one holds
	// minutes of audio and hides listeners that stopped reading.
	sendBuffer = 256 * 1024
)

// Counter is told what one listener gets; stats.Conn implements it.
type Counter interface {
	Sent(n int)
	Close()
}

// Options configure the listener ports.
type Options struct {
	Certs  *utils.CertHolder
	Lang   i18n.Lang
	Logger *slog.Logger
	// Count is told of every accepted listener; nil counts nothing.
	Count func(stream uuid.UUID, v audio.Variant, address, userAgent string) Counter
}

// Listeners serves the listener ports of all streams.
type Listeners struct{ o Options }

// New prepares the listener ports.
func New(o Options) *Listeners {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	return &Listeners{o: o}
}

type port struct {
	l       *Listeners
	stream  *stream.Stream
	server  *http.Server
	cancel  context.CancelFunc
	sniffer *sniffer

	mu     sync.Mutex
	closed bool
	work   sync.WaitGroup
}

// Serve answers listeners of a stream on the listener; it is a stream.Factory.
func (ls *Listeners) Serve(s *stream.Stream, l net.Listener) stream.Endpoint {
	config := ls.o.Certs.TLSConfig()
	config.NextProtos = []string{"http/1.1"}
	ctx, cancel := context.WithCancel(context.Background())
	p := &port{l: ls, stream: s, cancel: cancel, sniffer: newSniffer(l, config)}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /stream", p.tracked(p.audio))
	mux.HandleFunc("GET /status", p.tracked(p.status))
	p.server = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: sniffTimeout,
		ReadTimeout:       sniffTimeout,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 * 1024,
		// No WriteTimeout: a stream never ends. Every write has its own.
		BaseContext: func(net.Listener) context.Context { return ctx },
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			if secure, ok := c.(*tls.Conn); ok {
				c = secure.NetConn()
			}
			return context.WithValue(ctx, connKey{}, c)
		},
		ErrorLog: slog.NewLogLogger(ls.o.Logger.Handler(), slog.LevelDebug),
	}
	go func() { _ = p.server.Serve(p.sniffer) }()
	return p
}

// Close disconnects all listeners and closes the port.
func (p *port) Close() {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.cancel()
	_ = p.server.Close()
	p.sniffer.Close()
	p.work.Wait()
}

// tracked lets Close wait for the running requests.
func (p *port) tracked(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return
		}
		p.work.Add(1)
		p.mu.Unlock()
		defer p.work.Done()
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		h(w, r)
	}
}

func (p *port) status(w http.ResponseWriter, _ *http.Request) {
	status := p.stream.Status()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"name":   p.stream.Config().Name,
		"title":  status.Title,
		"on_air": status.Program != stream.ProgramSilence,
	})
}

func (p *port) refuse(w http.ResponseWriter, status int, key i18n.Key) {
	http.Error(w, p.l.o.Lang.T(key), status)
}

func (p *port) audio(w http.ResponseWriter, r *http.Request) {
	config := p.stream.Config()
	query := r.URL.Query()
	variant := stream.DefaultVariant(config)
	if v := query.Get("format"); v != "" {
		variant.Format = v
	}
	if v := query.Get("bitrate"); v != "" {
		variant.Kbit, _ = strconv.Atoi(v)
	}
	if !stream.Offers(config, variant) {
		p.refuse(w, http.StatusBadRequest, i18n.ListenerBadRequest)
		return
	}

	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	release, err := p.stream.Engine().AcquireListener(host)
	if err != nil {
		p.refuse(w, http.StatusServiceUnavailable, i18n.ListenerFull)
		return
	}
	defer release()

	wantsTitles := r.Header.Get("Icy-MetaData") == "1" && variant.Titles()
	header := w.Header()
	setHeaders := func() {
		header.Set("Content-Type", variant.ContentType())
		header.Set("Cache-Control", "no-cache, no-store")
		// Without chunking, so old players can read the stream as it is.
		header.Set("Transfer-Encoding", "identity")
		header.Set("icy-name", clean(config.Name))
		header.Set("icy-br", strconv.Itoa(variant.Kbit))
		if wantsTitles {
			header.Set("icy-metaint", strconv.Itoa(metaInterval))
		}
	}
	// HEAD must not start an encoder.
	if r.Method == http.MethodHead {
		setHeaders()
		return
	}

	sub, err := p.stream.Subscribe(variant, host)
	if err != nil {
		key := i18n.ListenerNoEncoder
		if errors.Is(err, stream.ErrVariantLimit) {
			key = i18n.ListenerVariants
		}
		p.refuse(w, http.StatusServiceUnavailable, key)
		return
	}
	defer sub.Close()
	// From now on the listener limit counts the connection.
	if c, ok := r.Context().Value(connKey{}).(*peeked); ok {
		c.settle()
	}
	setHeaders()
	w.WriteHeader(http.StatusOK)

	var out io.Writer = w
	if count := p.l.o.Count; count != nil {
		counter := count(config.ID, variant, host, r.UserAgent())
		defer counter.Close()
		out = countedWriter{w, counter}
	}
	var titles *icyWriter
	if wantsTitles {
		titles = &icyWriter{w: out, left: metaInterval}
		out = titles
	}

	controller := http.NewResponseController(w)
	cursor := sub.Cursor
	var frames []audio.Frame
	// head are the header pages that were sent last.
	var head []byte
	for {
		var wait <-chan struct{}
		frames, cursor, wait, err = sub.Ring.Read(cursor, frames[:0])
		if err != nil {
			return // too slow, or the stream has ended
		}
		if wait != nil {
			select {
			case <-wait:
				continue
			case <-r.Context().Done():
				return
			}
		}
		if err := controller.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
			return
		}
		for _, f := range frames {
			if titles != nil {
				titles.title = f.Title
			}
			if len(f.Head) > 0 && (head == nil || &head[0] != &f.Head[0]) {
				head = f.Head
				if _, err := out.Write(head); err != nil {
					return
				}
			}
			if _, err := out.Write(f.Data); err != nil {
				return
			}
		}
		if err := controller.Flush(); err != nil {
			return
		}
		// A short batch would otherwise keep the audio of the first, long one
		// for as long as the listener stays.
		clear(frames)
	}
}

// countedWriter reports the bytes that went to the listener.
type countedWriter struct {
	w       io.Writer
	counter Counter
}

func (c countedWriter) Write(data []byte) (int, error) {
	n, err := c.w.Write(data)
	c.counter.Sent(n)
	return n, err
}

// clean removes characters that must not appear in a header or a title.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

// icyWriter inserts the title every metaInterval bytes, the way internet radio
// players expect it.
type icyWriter struct {
	w     io.Writer
	left  int
	title string
	sent  string
}

func (i *icyWriter) Write(data []byte) (int, error) {
	total := len(data)
	for len(data) > 0 {
		n := min(i.left, len(data))
		if _, err := i.w.Write(data[:n]); err != nil {
			return 0, err
		}
		data = data[n:]
		if i.left -= n; i.left == 0 {
			if _, err := i.w.Write(i.meta()); err != nil {
				return 0, err
			}
			i.left = metaInterval
		}
	}
	return total, nil
}

// meta is the next block: empty while the title stays the same.
func (i *icyWriter) meta() []byte {
	if i.title == i.sent {
		return []byte{0}
	}
	i.sent = i.title
	const prefix, suffix = "StreamTitle='", "';"
	// "';" would end the title early.
	title := strings.ReplaceAll(clean(i.title), "';", "’;")
	if limit := maxMeta - len(prefix) - len(suffix); len(title) > limit {
		for limit > 0 && !utf8.RuneStart(title[limit]) {
			limit--
		}
		title = title[:limit]
	}
	text := prefix + title + suffix
	blocks := (len(text) + 15) / 16
	block := make([]byte, 1+blocks*16)
	block[0] = byte(blocks)
	copy(block[1:], text)
	return block
}

// sniffer accepts connections and recognises TLS by the first byte.
type sniffer struct {
	net.Listener
	config  *tls.Config
	conns   chan net.Conn
	waiting chan struct{}
	closed  chan struct{}
	once    sync.Once

	mu sync.Mutex
	// pending counts per address the connections that do not listen yet.
	pending map[string]int
}

func newSniffer(l net.Listener, config *tls.Config) *sniffer {
	s := &sniffer{
		Listener: l, config: config,
		conns:   make(chan net.Conn),
		waiting: make(chan struct{}, sniffing),
		closed:  make(chan struct{}),
		pending: map[string]int{},
	}
	go s.accept()
	return s
}

func (s *sniffer) accept() {
	for {
		c, err := s.Listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				s.Close()
				return
			}
			time.Sleep(100 * time.Millisecond) // e.g. out of file handles
			continue
		}
		tracked := s.track(c)
		if tracked == nil {
			_ = c.Close()
			continue
		}
		select {
		case s.waiting <- struct{}{}:
			go s.classify(tracked)
		default:
			_ = tracked.Close()
		}
	}
}

// track counts a new connection against its address; nil if the address has
// too many already.
func (s *sniffer) track(c net.Conn) *peeked {
	if tcp, ok := c.(*net.TCPConn); ok {
		_ = tcp.SetWriteBuffer(sendBuffer)
	}
	host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
	address := utils.AddressBucket(host)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending[address] >= pendingPerAddress {
		return nil
	}
	s.pending[address]++
	return &peeked{Conn: c, settle: sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.pending[address]--; s.pending[address] <= 0 {
			delete(s.pending, address)
		}
	})}
}

// classify runs per connection, so a silent client holds up nobody.
func (s *sniffer) classify(c *peeked) {
	defer func() { <-s.waiting }()
	_ = c.SetReadDeadline(time.Now().Add(sniffTimeout))
	// Only the first byte is looked at, so the smallest buffer will do.
	c.reader = bufio.NewReaderSize(c.Conn, 16)
	first, err := c.reader.Peek(1)
	if err != nil {
		_ = c.Close()
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	var conn net.Conn = c
	if first[0] == 0x16 { // TLS handshake record
		conn = tls.Server(conn, s.config)
	}
	select {
	case s.conns <- conn:
	case <-s.closed:
		_ = c.Close()
	}
}

func (s *sniffer) Accept() (net.Conn, error) {
	select {
	case c := <-s.conns:
		return c, nil
	case <-s.closed:
		return nil, net.ErrClosed
	}
}

func (s *sniffer) Close() error {
	var err error
	s.once.Do(func() {
		close(s.closed)
		err = s.Listener.Close()
	})
	return err
}

// connKey finds the connection of a request.
type connKey struct{}

// peeked returns the bytes that were already read for the detection first.
type peeked struct {
	net.Conn
	reader *bufio.Reader
	// settle ends the count as a connection that does not listen yet.
	settle func()
}

func (p *peeked) Read(b []byte) (int, error) { return p.reader.Read(b) }

func (p *peeked) Close() error {
	p.settle()
	return p.Conn.Close()
}
