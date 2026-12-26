package stream

import (
	"cmp"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const (
	// ringKeep is what a ring holds; a listener further behind is disconnected.
	ringKeep = 12 * time.Second
	// queueBlocks is the input queue of an encoder, about 5 s.
	queueBlocks = 256
	// restartDelay is the pause before a crashed encoder is started again.
	restartDelay = time.Second
	// variantsPerAddress is how many variants besides the default one an
	// address may listen to per stream, so one address cannot use up all
	// encoders.
	variantsPerAddress = 2
)

// encoder is the one encoder of a variant, shared by its listeners. The fields
// are owned by the stream loop, except those noted.
type encoder struct {
	variant audio.Variant
	ring    *audio.Ring
	// framer and titlePos belong to the goroutine that reads the current run.
	// They continue after a restart; titlePos never goes back, so a title does
	// not come again.
	framer   audio.Framer
	titlePos int64
	// counted says that it takes one of the places of max_encoders; the default
	// variant of a stream does not.
	counted   bool
	run       *encoderRun // nil while waiting for the restart
	listeners int
	idleSince time.Time
}

// setTitles tells a framer that can carry titles whether it should.
func (e *encoder) setTitles(on bool) {
	if m, ok := e.framer.(*audio.OpusMuxer); ok {
		m.SetTitles(on)
	}
}

// DefaultVariant is what a listener gets without asking, and what is always
// available.
func DefaultVariant(st storage.Stream) audio.Variant {
	return audio.Variant{Format: audio.FormatMP3, Kbit: st.DefaultBitrate}
}

// Offers reports whether listeners of the stream may choose the variant.
func Offers(st storage.Stream, v audio.Variant) bool {
	return v.Valid() && (v == DefaultVariant(st) ||
		(slices.Contains(st.ListenerFormats, v.Format) && slices.Contains(st.ListenerBitrates, v.Kbit)))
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
	codec, err := s.engine.o.Codecs.Encoder(enc.variant)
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
		splitter := audio.NewSplitter(enc.variant)
		data := make([]byte, 32*1024)
		samples := int64(0)
		for {
			n, err := run.codec.Read(data)
			for _, p := range splitter.Push(data[:n]) {
				enc.titlePos = max(enc.titlePos, first+samples)
				for _, frame := range enc.framer.Add(p, s.timeline.At(enc.titlePos)) {
					enc.ring.Append(frame)
				}
				samples += int64(p.Samples)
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
	if s.encoders[enc.variant] != enc || enc.run != run {
		return
	}
	enc.run = nil
	s.engine.o.Logger.Error(s.engine.o.Lang.T(i18n.LogEncoderFailed), "stream", s.ID, "variant", enc.variant.String())
	s.engine.publish(s.ID, "error", map[string]any{"code": "encoder_failed", "format": enc.variant.Format, "bitrate": enc.variant.Kbit})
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
			if s.stopping || s.encoders[enc.variant] != enc || enc.run != nil {
				return
			}
			if err := s.startRun(enc); err != nil {
				s.engine.o.Logger.Error(s.engine.o.Lang.T(i18n.LogEncoderFailed), "stream", s.ID, "variant", enc.variant.String(), "error", err)
				s.restartLater(enc)
			}
		})
	})
}

// removeEncoder ends an encoder; its listeners are disconnected.
func (s *Stream) removeEncoder(v audio.Variant) {
	enc := s.encoders[v]
	delete(s.encoders, v)
	if enc.counted {
		s.engine.encoders.Add(-1)
	}
	if enc.run != nil {
		enc.run.end(true)
	}
	enc.ring.Close()
}

// removeIdle ends one encoder without listeners that takes a place; false if
// there is none. Must run in the loop.
func (s *Stream) removeIdle() bool {
	for v, enc := range s.encoders {
		if enc.counted && enc.listeners == 0 {
			s.removeEncoder(v)
			return true
		}
	}
	return false
}

// evictIdle makes room for an encoder by ending an idle one of any stream.
func (e *Engine) evictIdle() bool {
	for _, s := range e.allRunning() {
		removed := false
		s.call(func() { removed = s.removeIdle() })
		if removed {
			return true
		}
	}
	return false
}

// NewDecoder starts the converter for the audio of a DJ.
func (s *Stream) NewDecoder(format string) (audio.Codec, error) {
	return s.engine.o.Codecs.Decoder(format)
}

// Subscription is one listener of one variant.
type Subscription struct {
	Ring   *audio.Ring
	Cursor uint64
	// Close ends the subscription.
	Close func()
}

// Subscribe adds a listener with this address and starts the encoder if it is
// not running.
func (s *Stream) Subscribe(v audio.Variant, address string) (*Subscription, error) {
	bucket := utils.AddressBucket(address)
	sub, err := s.subscribe(v, bucket)
	// An encoder that nobody listens to gives up its place at once. Others may
	// be faster to take it, so this is tried a few times.
	for i := 0; i < 3 && errors.Is(err, ErrEncoderLimit) && s.engine.evictIdle(); i++ {
		sub, err = s.subscribe(v, bucket)
	}
	return sub, err
}

func (s *Stream) subscribe(v audio.Variant, bucket string) (*Subscription, error) {
	var sub *Subscription
	var result error
	ok := s.call(func() {
		if s.stopping {
			result = ErrStopped
			return
		}
		extra := v != DefaultVariant(s.Config())
		if used := s.variants[bucket]; extra && used[v] == 0 && len(used) >= variantsPerAddress {
			result = ErrVariantLimit
			return
		}
		enc := s.encoders[v]
		if enc == nil {
			if extra && s.engine.encoders.Add(1) > int64(s.engine.o.Settings().MaxEncoders) {
				s.engine.encoders.Add(-1)
				result = ErrEncoderLimit
				return
			}
			enc = &encoder{variant: v, ring: v.NewRing(ringKeep), framer: audio.NewFramer(v), counted: extra}
			enc.setTitles(s.Config().OpusTitles)
			if err := s.startRun(enc); err != nil {
				if extra {
					s.engine.encoders.Add(-1)
				}
				s.engine.o.Logger.Error(s.engine.o.Lang.T(i18n.LogEncoderFailed), "stream", s.ID, "variant", v.String(), "error", err)
				result = err
				return
			}
			s.encoders[v] = enc
		}
		if extra {
			if s.variants[bucket] == nil {
				s.variants[bucket] = map[audio.Variant]int{}
			}
			s.variants[bucket][v]++
		}
		enc.listeners++
		s.audience++
		sub = &Subscription{Ring: enc.ring, Cursor: enc.ring.Cursor(v.Frames(preroll))}
		sub.Close = sync.OnceFunc(func() {
			s.call(func() {
				s.audience--
				if enc.listeners--; enc.listeners == 0 {
					enc.idleSince = time.Now()
				}
				if !extra {
					return
				}
				if s.variants[bucket][v]--; s.variants[bucket][v] <= 0 {
					delete(s.variants[bucket], v)
					if len(s.variants[bucket]) == 0 {
						delete(s.variants, bucket)
					}
				}
			})
		})
	})
	if !ok {
		return nil, ErrStopped
	}
	return sub, result
}

// variantStatus lists the running encoders.
func (s *Stream) variantStatus() []VariantStatus {
	if len(s.encoders) == 0 {
		return nil
	}
	list := make([]VariantStatus, 0, len(s.encoders))
	for v, enc := range s.encoders {
		list = append(list, VariantStatus{Variant: v, Listeners: enc.listeners})
	}
	slices.SortFunc(list, func(a, b VariantStatus) int {
		return cmp.Or(cmp.Compare(a.Variant.Format, b.Variant.Format), cmp.Compare(a.Variant.Kbit, b.Variant.Kbit))
	})
	return list
}
