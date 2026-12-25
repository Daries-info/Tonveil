package ingest

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// noAudioTimeout: ffmpeg waits forever for something usable in data of the
// wrong format, so the first audio has to appear within this time.
const noAudioTimeout = 5 * time.Second

// queueLimit is how much undecoded audio may wait; over 20 s even as PCM.
const queueLimit = 4 << 20

func contains(dj storage.DJ, s *stream.Stream) bool { return slices.Contains(dj.StreamIDs, s.ID) }

func validFormat(format string) bool { return audio.ValidFormat(format) }

// receiver is one logged in connection. Reading the socket never waits for
// ffmpeg: audio goes through a queue, so pings are always answered.
type receiver struct {
	port    *port
	conn    *websocket.Conn
	session *stream.Session

	queue  chan []byte
	queued atomic.Int64

	// The first failure or kick ends the connection.
	once    sync.Once
	ended   chan struct{}
	code    stream.Code
	decoded atomic.Bool
	// closing is set once the server closes the decoder input itself.
	closing atomic.Bool
}

func (r *receiver) end(code stream.Code) {
	r.once.Do(func() {
		r.code = code
		close(r.ended)
	})
}

// reason is why the server ends the connection, if it does.
func (r *receiver) reason() stream.Code {
	select {
	case <-r.ended:
		return r.code
	default:
		return ""
	}
}

// run serves a session until it ends and reports whether the DJ signed off.
func (p *port) run(ctx context.Context, c *websocket.Conn, session *stream.Session, format string) (signedOff bool) {
	r := &receiver{port: p, conn: c, session: session, queue: make(chan []byte, 1024), ended: make(chan struct{})}

	var codec audio.Codec
	if format != audio.FormatPCM {
		var err error
		if codec, err = p.stream.NewDecoder(format); err != nil {
			p.in.o.Logger.Error(p.in.o.Lang.T(i18n.LogDecoderFailed), "stream", p.stream.ID, "error", err)
			session.Leave(false)
			p.refuse(c, stream.CodeDecoderFailed)
			return false
		}
	}

	config := p.stream.Config()
	initial := session.Initial()
	welcome := ServerMessage{
		Type: TypeWelcome, Stream: config.Name, State: string(initial.State),
		BufferMS: int(session.Buffer().Milliseconds()), GraceSeconds: config.GraceSeconds,
	}
	if initial.State == stream.DJWaiting {
		ms := int(initial.OnAirIn.Milliseconds())
		welcome.OnAirInMS = &ms
	}
	writeCtx, cancel := context.WithTimeout(ctx, writeTimeout)
	err := wsjson.Write(writeCtx, c, welcome)
	cancel()
	if err != nil {
		r.end("")
	}

	var audioDone sync.WaitGroup
	if codec != nil {
		audioDone.Add(2)
		go func() { defer audioDone.Done(); r.feed(codec) }()
		go func() { defer audioDone.Done(); r.receive(codec) }()
	} else {
		audioDone.Add(1)
		go func() { defer audioDone.Done(); r.receivePCM() }()
	}

	// The supervisor tells the DJ why the server ends the connection, which
	// also ends the read loop below.
	var supervisor sync.WaitGroup
	gone := make(chan struct{})
	supervisor.Add(1)
	go func() { defer supervisor.Done(); r.supervise(ctx, gone) }()

	signedOff = r.read(ctx)

	r.closing.Store(true)
	close(r.queue)
	if codec != nil {
		// A stuck decoder must not keep the connection open.
		timer := time.AfterFunc(5*time.Second, codec.Kill)
		defer timer.Stop()
	}
	audioDone.Wait()
	// A client that never sent usable audio does not keep the place.
	free := signedOff || (r.reason() == stream.CodeUnsupportedFormat && !r.decoded.Load())
	session.Leave(free)
	close(gone)
	supervisor.Wait()
	if codec != nil {
		codec.Kill()
		_ = codec.Wait()
	}
	if signedOff {
		_ = c.Close(websocket.StatusNormalClosure, "")
	}
	return signedOff
}

// read handles the messages of the DJ until the connection ends.
func (r *receiver) read(ctx context.Context) (signedOff bool) {
	var watchdog *time.Timer
	defer func() {
		if watchdog != nil {
			watchdog.Stop()
		}
	}()
	for {
		kind, data, err := r.conn.Read(ctx)
		if err != nil {
			return false
		}
		select {
		case <-r.ended:
			continue // wait for the close answer of the client
		default:
		}
		if kind == websocket.MessageBinary {
			if watchdog == nil {
				watchdog = time.AfterFunc(noAudioTimeout, func() {
					if !r.decoded.Load() {
						r.end(stream.CodeUnsupportedFormat)
					}
				})
			}
			if r.queued.Add(int64(len(data))) > queueLimit {
				r.end(stream.CodeTooFast)
				continue
			}
			select {
			case r.queue <- data:
			default:
				r.end(stream.CodeTooFast)
			}
			continue
		}
		var message ClientMessage
		if err := json.Unmarshal(data, &message); err != nil {
			r.end(stream.CodeBadMessage)
			continue
		}
		switch message.Type {
		case TypeTitle:
			r.session.Title(message.Title)
		case TypeBye:
			return true
		default:
			r.end(stream.CodeBadMessage)
		}
	}
}

// supervise sends notices and pings and closes the connection on a failure.
func (r *receiver) supervise(ctx context.Context, gone <-chan struct{}) {
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		select {
		case <-gone:
			return
		case <-r.session.Kicked():
			r.end(r.session.Code())
		case <-r.ended:
			if r.code != "" {
				r.port.refuse(r.conn, r.code)
			} else {
				_ = r.conn.CloseNow()
			}
			return
		case n := <-r.session.Notices():
			writeCtx, cancel := context.WithTimeout(ctx, writeTimeout)
			_ = wsjson.Write(writeCtx, r.conn, ServerMessage{Type: n.Type, FillMS: &n.FillMS})
			cancel()
		case n := <-r.session.States():
			message := ServerMessage{Type: TypeState, State: string(n.State)}
			if n.State == stream.DJWaiting {
				ms := int(n.OnAirIn.Milliseconds())
				message.OnAirInMS = &ms
			}
			writeCtx, cancel := context.WithTimeout(ctx, writeTimeout)
			_ = wsjson.Write(writeCtx, r.conn, message)
			cancel()
		case <-ping.C:
			pingCtx, cancel := context.WithTimeout(ctx, pingEvery)
			err := r.conn.Ping(pingCtx)
			cancel()
			if err != nil {
				_ = r.conn.CloseNow()
			}
		}
	}
}

// feed passes the received audio to the decoder.
func (r *receiver) feed(codec audio.Codec) {
	for data := range r.queue {
		r.queued.Add(-int64(len(data)))
		if _, err := codec.Write(data); err != nil {
			break
		}
	}
	_ = codec.CloseWrite()
	for range r.queue { // keep the queue empty after a failure
	}
}

// receive moves the decoded audio into the jitter buffer.
func (r *receiver) receive(codec audio.Codec) {
	buf := make([]byte, 32*1024)
	var samples []float32
	rest := 0
	for {
		n, err := codec.Read(buf[rest:])
		n += rest
		whole := n - n%audio.FrameBytes
		if whole > 0 {
			r.decoded.Store(true)
			samples = audio.DecodeF32LE(samples[:0], buf[:whole])
			if werr := r.session.Write(samples); werr != nil {
				r.end(stream.CodeTooFast)
				codec.Kill()
				return
			}
		}
		rest = copy(buf, buf[whole:n])
		if err != nil {
			break
		}
	}
	// ffmpeg ending while the DJ is still sending is a failure.
	select {
	case <-r.ended:
	default:
		r.decoderEnded()
	}
}

func (r *receiver) decoderEnded() {
	// The input may just have been closed because the DJ left.
	if r.closing.Load() {
		return
	}
	if r.decoded.Load() {
		r.end(stream.CodeDecoderFailed)
	} else {
		r.end(stream.CodeUnsupportedFormat)
	}
}

// receivePCM handles raw s16le input, which needs no decoder.
func (r *receiver) receivePCM() {
	var samples []float32
	var rest []byte
	for data := range r.queue {
		r.queued.Add(-int64(len(data)))
		rest = append(rest, data...)
		whole := len(rest) - len(rest)%(2*audio.Channels)
		samples = audio.DecodeS16LE(samples[:0], rest[:whole])
		rest = rest[:copy(rest, rest[whole:])]
		if len(samples) == 0 {
			continue
		}
		r.decoded.Store(true)
		if err := r.session.Write(samples); err != nil {
			r.end(stream.CodeTooFast)
			break
		}
	}
	for range r.queue {
	}
}
