package audio

import (
	"math"
	"sync"
	"time"
)

const (
	// maxCorrection limits how far playback speed may deviate (0.5 %).
	maxCorrection = 0.005
	// smoothing is the weight of the current fill level per block; it averages
	// over about two seconds, so bursts do not change the speed.
	smoothing = 0.01
	// headroom is what may pile up above the target before old audio is cut,
	// e.g. when a stalled connection delivers its backlog at once.
	headroom = 1500 * time.Millisecond
)

// JitterBuffer evens out the arrival of audio from a remote source. The clock
// of that source never matches ours exactly, so it is read slightly faster or
// slower to keep the fill level at the target.
type JitterBuffer struct {
	mu      sync.Mutex
	data    []float32 // interleaved; data[head:] is still to be played
	head    int
	phase   float64 // position between two frames, 0..1
	target  int     // frames
	limit   int     // frames
	average float64
	playing bool
	closed  bool
}

// NewJitterBuffer creates a buffer that starts playing once target is filled.
func NewJitterBuffer(target time.Duration) *JitterBuffer {
	frames := Frames(target)
	return &JitterBuffer{target: frames, limit: frames + Frames(headroom)}
}

func (b *JitterBuffer) frames() int { return (len(b.data) - b.head) / Channels }

// Write appends interleaved samples.
func (b *JitterBuffer) Write(samples []float32) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	// Keep the frames before head that the filter still looks at.
	if keep := b.head - filterTaps/2*Channels; keep > len(b.data)/2 {
		b.data = b.data[:copy(b.data, b.data[keep:])]
		b.head -= keep
	}
	b.data = append(b.data, samples[:len(samples)-len(samples)%Channels]...)
	if b.frames() > b.limit {
		b.head = len(b.data) - b.target*Channels
		b.average = float64(b.target)
		b.phase = 0
	}
}

// Read fills out with the next audio; missing audio becomes silence. It
// reports whether out contains audio of the source.
func (b *JitterBuffer) Read(out []float32) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	clear(out)
	frames := b.frames()
	if !b.playing {
		if frames < b.target && !(b.closed && frames > 0) {
			return false
		}
		b.playing = true
		b.average = float64(frames)
		b.phase = 0
	}

	ratio := 1.0
	// Once the input has ended, the fill level only falls; keep the speed.
	if !b.closed {
		b.average += smoothing * (float64(frames) - b.average)
		ratio += math.Max(-maxCorrection, math.Min(maxCorrection,
			maxCorrection*(b.average-float64(b.target))/float64(b.target)))
	}

	// The filter needs some frames after the position; while more input can
	// come, stop before they are missing.
	usable := frames
	if !b.closed {
		usable -= filterTaps / 2
	}
	want := len(out) / Channels
	produced := 0
	for i := range want {
		x := b.phase + float64(i)*ratio
		k := int(x)
		if k >= usable {
			break
		}
		b.interpolate(out[i*Channels:(i+1)*Channels], k, float32(x-float64(k)))
		produced++
	}

	if produced < want {
		// Ran empty: fill up to the target again before continuing.
		b.data, b.head, b.phase, b.playing = b.data[:0], 0, 0, false
		return produced > 0
	}
	end := b.phase + float64(want)*ratio
	used := min(int(end), frames)
	b.head += used * Channels
	b.phase = end - float64(used)
	return true
}

// interpolate computes the frame at position head+k+frac. It works on local
// copies, which is faster, also under the race detector.
func (b *JitterBuffer) interpolate(out []float32, k int, frac float32) {
	position := frac * filterPhases
	phase := min(int(position), filterPhases-1)
	blend := position - float32(phase)
	low, high := filter[phase], filter[phase+1]

	var window [filterTaps * Channels]float32
	first := b.head + (k-(filterTaps/2-1))*Channels
	if first >= 0 && first+len(window) <= len(b.data) {
		copy(window[:], b.data[first:])
	} else {
		// Before the first and after the last frame the edge is repeated.
		last := len(b.data) - Channels
		for t := range filterTaps {
			at := min(max(first+t*Channels, 0), last)
			window[t*Channels], window[t*Channels+1] = b.data[at], b.data[at+1]
		}
	}
	var left, right float32
	for t := range filterTaps {
		w := low[t] + blend*(high[t]-low[t])
		left += w * window[t*Channels]
		right += w * window[t*Channels+1]
	}
	out[0], out[1] = left, right
}

// Fill is the playing time currently buffered.
func (b *JitterBuffer) Fill() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return Duration(b.frames())
}

// Delay is how long audio written now takes until it is read.
func (b *JitterBuffer) Delay() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	// Before playback starts, it waits for the target to be reached.
	if !b.playing {
		return Duration(max(b.target, b.frames()))
	}
	return Duration(b.frames())
}

// Target is the fill level playback aims for.
func (b *JitterBuffer) Target() time.Duration { return Duration(b.target) }

// Ready reports whether enough audio is buffered to start.
func (b *JitterBuffer) Ready() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.frames() >= b.target || (b.closed && b.frames() > 0)
}

// CloseInput ends the input; what is buffered is still played.
func (b *JitterBuffer) CloseInput() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
}

// Drained reports whether the input has ended and everything was played.
func (b *JitterBuffer) Drained() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed && b.frames() == 0
}
