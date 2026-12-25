package stream

import (
	"sync"
	"time"

	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const (
	// ringFrames keeps about 12 s; a listener further behind is disconnected.
	ringFrames = 512
	// queueBlocks is the input queue of an encoder, about 5 s.
	queueBlocks = 256
	// restartDelay is the pause before a crashed encoder is started again.
	restartDelay = time.Second
	// prerollFrames are the MP3 frames a new listener gets at once.
	prerollFrames = int(preroll * audio.Rate / time.Second / audio.SamplesPerMP3Frame)
)

// encoder is the one MP3 encoder of a bitrate, shared by its listeners. The
// fields are owned by the stream loop.
type encoder struct {
	kbit      int
	ring      *audio.Ring
	run       *encoderRun // nil while waiting for the restart
	listeners int
	idleSince time.Time
}

// encoderRun is one ffmpeg process.
type encoderRun struct {
	codec audio.Codec
	queue chan []float32
	stop  sync.Once
}

func (r *encoderRun) end(kill bool) {
	r.stop.Do(func() {
		close(r.queue)
		if kill {
			r.codec.Kill()
		}
	})
}

// feed queues a block without ever blocking; false if the encoder is stuck.
func (e *encoder) feed(block []float32) bool {
	if e.run == nil {
		return true
	}
	select {
	case e.run.queue <- block:
		return true
	default:
		return false
	}
}

func (e *encoder) kill() {
	if e.run != nil {
		e.run.codec.Kill()
	}
}

// startRun starts ffmpeg for enc and feeds it the recent history, so listeners
// get audio at once. Must run in the loop.
func (s *Stream) startRun(enc *encoder) error {
	codec, err := s.engine.o.Codecs.Encoder(enc.kbit)
	if err != nil {
		return err
	}
	run := &encoderRun{codec: codec, queue: make(chan []float32, queueBlocks)}
	first := s.pos - int64(len(s.history))*audio.BlockFrames
	for _, block := range s.history {
		run.queue <- block
	}
	enc.run = run

	var writer sync.WaitGroup
	writer.Add(1)
	s.work.Add(2)
	go func() {
		defer s.work.Done()
		defer writer.Done()
		var buf []byte
		for block := range run.queue {
			buf = audio.AppendF32LE(buf[:0], block)
			if _, err := run.codec.Write(buf); err != nil {
				run.codec.Kill()
				break
			}
		}
		_ = run.codec.CloseWrite()
	}()
	go func() {
		defer s.work.Done()
		splitter := audio.NewMP3Splitter(enc.kbit)
		data := make([]byte, 32*1024)
		frames := int64(0)
		for {
			n, err := run.codec.Read(data)
			for _, frame := range splitter.Push(data[:n]) {
				title := s.timeline.At(first + frames*audio.SamplesPerMP3Frame)
				enc.ring.Append(audio.Frame{Data: frame, Title: title})
				frames++
			}
			if err != nil {
				break
			}
		}
		run.codec.Kill()
		// The queue may still be open; ending it lets the writer finish.
		ended := s.call(func() { s.encoderEnded(enc, run) })
		if !ended {
			run.end(true)
		}
		writer.Wait()
		_ = run.codec.Wait()
	}()
	return nil
}

// encoderEnded handles the exit of a run. An exit that was not asked for is a
// crash: listeners stay connected and ffmpeg is started again.
func (s *Stream) encoderEnded(enc *encoder, run *encoderRun) {
	run.end(true)
	if s.encoders[enc.kbit] != enc || enc.run != run {
		return
	}
	enc.run = nil
	s.engine.o.Logger.Error(s.engine.o.Lang.T(i18n.LogEncoderFailed), "stream", s.ID, "bitrate", enc.kbit)
	s.engine.publish(s.ID, "error", map[string]any{"code": "encoder_failed", "bitrate": enc.kbit})
	s.restartLater(enc)
}

func (s *Stream) restartLater(enc *encoder) {
	s.work.Go(func() {
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(restartDelay):
		}
		s.call(func() {
			if s.stopping || s.encoders[enc.kbit] != enc || enc.run != nil {
				return
			}
			if err := s.startRun(enc); err != nil {
				s.engine.o.Logger.Error(s.engine.o.Lang.T(i18n.LogEncoderFailed), "stream", s.ID, "bitrate", enc.kbit, "error", err)
				s.restartLater(enc)
			}
		})
	})
}

// removeEncoder ends an encoder; its listeners are disconnected.
func (s *Stream) removeEncoder(kbit int) {
	enc := s.encoders[kbit]
	delete(s.encoders, kbit)
	s.engine.encoders.Add(-1)
	if enc.run != nil {
		enc.run.end(true)
	}
	enc.ring.Close()
}

// NewDecoder starts the converter for the audio of a DJ.
func (s *Stream) NewDecoder(format string) (audio.Codec, error) {
	return s.engine.o.Codecs.Decoder(format)
}

// Subscription is one listener of one bitrate.
type Subscription struct {
	Ring   *audio.Ring
	Cursor uint64
	// Close ends the subscription.
	Close func()
}

// Subscribe adds a listener and starts the encoder if it is not running.
func (s *Stream) Subscribe(kbit int) (*Subscription, error) {
	var sub *Subscription
	var result error
	ok := s.call(func() {
		if s.stopping {
			result = ErrStopped
			return
		}
		enc := s.encoders[kbit]
		if enc == nil {
			if s.engine.encoders.Add(1) > int64(s.engine.o.Settings().MaxEncoders) {
				s.engine.encoders.Add(-1)
				result = ErrEncoderLimit
				return
			}
			enc = &encoder{kbit: kbit, ring: audio.NewRing(ringFrames)}
			if err := s.startRun(enc); err != nil {
				s.engine.encoders.Add(-1)
				s.engine.o.Logger.Error(s.engine.o.Lang.T(i18n.LogEncoderFailed), "stream", s.ID, "bitrate", kbit, "error", err)
				result = err
				return
			}
			s.encoders[kbit] = enc
		}
		enc.listeners++
		s.audience++
		sub = &Subscription{Ring: enc.ring, Cursor: enc.ring.Cursor(prerollFrames)}
		sub.Close = sync.OnceFunc(func() {
			s.call(func() {
				s.audience--
				if enc.listeners--; enc.listeners == 0 {
					enc.idleSince = time.Now()
				}
			})
		})
	})
	if !ok {
		return nil, ErrStopped
	}
	return sub, result
}
