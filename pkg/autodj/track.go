package autodj

import (
	"io"
	"math"
	"sync"

	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
)

// readAhead is how much audio of a title is decoded before it is needed, so a
// running title survives a hiccup of its source.
const readAhead = 10 * audio.Rate

// track is a title being decoded. The producer goroutine fills the queue, the
// loop of the stream empties it.
type track struct {
	info stream.TrackInfo
	gain float32

	mu     sync.Mutex
	room   sync.Cond
	chunks [][]float32
	offset int // samples already taken of chunks[0]
	frames int // buffered
	eof    bool
	closed bool
	total  int // frames ever queued

	decoder audio.File
	done    chan struct{}
}

// cut describes which part of the decoded audio plays.
type cut struct {
	skip   int // frames before the start
	length int // frames to play, or < 0 for all
}

// newTrack decodes in the background. release runs when the decoder is gone.
func newTrack(info stream.TrackInfo, gain float32, decoder audio.File, c cut, release func()) *track {
	t := &track{info: info, gain: gain, decoder: decoder, done: make(chan struct{})}
	t.room.L = &t.mu
	go t.produce(c, release)
	return t
}

func (t *track) produce(c cut, release func()) {
	defer close(t.done)
	defer release()
	buf := make([]byte, 32*1024)
	rest, left := 0, c.length
	for left != 0 {
		n, err := t.decoder.Read(buf[rest:])
		n += rest
		whole := n - n%audio.FrameBytes
		samples := audio.DecodeF32LE(make([]float32, 0, whole/4), buf[:whole])
		rest = copy(buf, buf[whole:n])

		drop := min(c.skip, len(samples)/audio.Channels)
		c.skip -= drop
		samples = samples[drop*audio.Channels:]
		if left >= 0 {
			samples = samples[:min(len(samples), left*audio.Channels)]
			left -= len(samples) / audio.Channels
		}
		if t.gain != 1 {
			for i := range samples {
				samples[i] *= t.gain
			}
		}
		if !t.push(samples) || err != nil {
			if err != nil && err != io.EOF {
				t.decoder.Kill()
			}
			break
		}
	}
	t.decoder.Kill()
	_ = t.decoder.Wait()
	t.mu.Lock()
	t.eof = true
	t.mu.Unlock()
}

// push queues audio, waiting while enough is buffered; false once closed.
func (t *track) push(samples []float32) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for t.frames >= readAhead && !t.closed {
		t.room.Wait()
	}
	if t.closed {
		return false
	}
	if len(samples) > 0 {
		t.chunks = append(t.chunks, samples)
		t.frames += len(samples) / audio.Channels
		t.total += len(samples) / audio.Channels
	}
	return true
}

// ready reports whether playback can start; failed that nothing ever came.
func (t *track) ready() (ready, failed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.frames >= audio.BlockFrames || (t.eof && t.total > 0), t.eof && t.total == 0
}

func (t *track) Info() stream.TrackInfo { return t.info }

// Left is what is still to be read; final once the decoder is through.
func (t *track) Left() (int, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.frames, t.eof
}

func (t *track) Read(out []float32) (int, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	want, got := len(out)-len(out)%audio.Channels, 0
	for got < want && len(t.chunks) > 0 {
		n := copy(out[got:want], t.chunks[0][t.offset:])
		got, t.offset = got+n, t.offset+n
		if t.offset == len(t.chunks[0]) {
			t.chunks, t.offset = t.chunks[1:], 0
		}
	}
	t.frames -= got / audio.Channels
	t.room.Signal()
	return got / audio.Channels, t.eof && t.frames == 0
}

// Close ends the decoder; it does not wait, the loop must never block.
func (t *track) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	t.closed = true
	t.chunks, t.frames = nil, 0
	t.room.Broadcast()
	t.decoder.Kill()
}

// gainFor is the factor that brings a title to the wanted loudness, without
// raising its peak over full scale and by at most 12 dB.
func gainFor(target int, loudness, peak *float64) float32 {
	if loudness == nil {
		return 1
	}
	db := math.Min(12, float64(target)-*loudness)
	if peak != nil && db > 0 {
		db = math.Min(db, math.Max(0, -*peak))
	}
	return float32(math.Pow(10, db/20))
}
