package audio

import (
	"errors"
	"io"
	"math"
	"testing"
	"time"
)

func tone(frames int) []float32 {
	s := make([]float32, frames*Channels)
	for i := range frames {
		v := float32(0.5 * math.Sin(2*math.Pi*440*float64(i)/Rate))
		s[2*i], s[2*i+1] = v, v
	}
	return s
}

// A source whose clock is 200 ppm off must play for hours without running
// empty or piling up audio.
func TestJitterBufferClockDrift(t *testing.T) {
	// Plain arithmetic on one goroutine: the race detector finds nothing here
	// but makes it take minutes.
	if raceDetector {
		t.Skip("runs without -race")
	}
	const ticks = 2 * 3600 * 50 // two hours of audio
	for _, ppm := range []float64{-200, 200} {
		b := NewJitterBuffer(2 * time.Second)
		chunk := tone(SamplesPerMP3Frame) // decoders deliver whole frames
		out := make([]float32, BlockSamples)
		var due, sent float64
		gaps, started := 0, false
		var low, high time.Duration = time.Hour, 0
		for i := range ticks {
			due += BlockFrames * (1 + ppm*1e-6)
			for sent+SamplesPerMP3Frame <= due {
				b.Write(chunk)
				sent += SamplesPerMP3Frame
			}
			if b.Read(out) > 0 {
				started = true
			} else if started {
				gaps++
			}
			if i > 60*50 { // after the first minute
				low, high = min(low, b.Fill()), max(high, b.Fill())
			}
		}
		if gaps != 0 {
			t.Errorf("%+.0f ppm: %d gaps", ppm, gaps)
		}
		if low < 1500*time.Millisecond || high > 2500*time.Millisecond {
			t.Errorf("%+.0f ppm: fill level left the range: %v to %v", ppm, low, high)
		}
	}
}

func TestJitterBufferStartsAtTargetAndRefills(t *testing.T) {
	b := NewJitterBuffer(200 * time.Millisecond)
	out := make([]float32, BlockSamples)
	b.Write(tone(Frames(100 * time.Millisecond)))
	if b.Read(out) > 0 {
		t.Fatal("played before the target was reached")
	}
	b.Write(tone(Frames(100 * time.Millisecond)))
	blocks := 0
	for b.Read(out) > 0 {
		blocks++
	}
	if blocks < 9 || blocks > 11 {
		t.Fatalf("200 ms played as %d blocks", blocks)
	}
	b.Write(tone(Frames(40 * time.Millisecond)))
	if b.Read(out) > 0 {
		t.Fatal("after running empty the buffer must fill up again")
	}
}

func TestJitterBufferCutsBacklog(t *testing.T) {
	b := NewJitterBuffer(time.Second)
	b.Write(tone(Frames(10 * time.Second)))
	if got := b.Fill(); got != time.Second {
		t.Fatalf("a backlog must be cut to the target, got %v", got)
	}
}

func TestJitterBufferPlaysOutAfterClose(t *testing.T) {
	b := NewJitterBuffer(time.Second)
	b.Write(tone(Frames(100 * time.Millisecond)))
	b.CloseInput()
	out := make([]float32, BlockSamples)
	blocks := 0
	for b.Read(out) > 0 {
		blocks++
	}
	if blocks != 5 || !b.Drained() {
		t.Fatalf("blocks %d, drained %v", blocks, b.Drained())
	}
}

func TestRing(t *testing.T) {
	r := NewRing(8, 4)
	_, cursor, wait, err := r.Read(r.Cursor(4), nil)
	if err != nil || wait == nil || cursor != 0 {
		t.Fatal("an empty ring must make the reader wait")
	}
	for i := range 4 {
		r.Append(Frame{Data: []byte{byte(i)}})
	}
	select {
	case <-wait:
	default:
		t.Fatal("reader was not woken")
	}
	frames, cursor, _, err := r.Read(cursor, nil)
	if err != nil || len(frames) != 4 {
		t.Fatal(len(frames), err)
	}
	for i := range 9 {
		r.Append(Frame{Data: []byte{byte(i)}})
	}
	if _, _, _, err := r.Read(cursor, nil); !errors.Is(err, ErrLagged) {
		t.Fatal("a slow reader must be told:", err)
	}
	r.Close()
	frames, cursor, _, err = r.Read(r.Cursor(2), nil)
	if err != nil || len(frames) != 2 {
		t.Fatal("remaining frames must be readable:", len(frames), err)
	}
	if _, _, _, err := r.Read(cursor, nil); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestTimeline(t *testing.T) {
	var tl Timeline
	tl.Set(0, "a")
	tl.Set(100, "b")
	tl.Set(50, "c") // replaces the later entry
	for pos, want := range map[int64]string{-1: "a", 0: "a", 49: "a", 50: "c", 500: "c"} {
		if got := tl.At(pos); got != want {
			t.Errorf("at %d: %q, want %q", pos, got, want)
		}
	}
}

// Runs the real encoder and checks that its output splits into frames and that
// a decoder can join in the middle.
func TestFFmpegRoundTrip(t *testing.T) {
	const seconds = 2
	for _, kbit := range Bitrates {
		enc, err := NewEncoder(Variant{FormatMP3, kbit})
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			_, _ = enc.Write(AppendF32LE(nil, tone(seconds*Rate)))
			_ = enc.CloseWrite()
		}()
		data, err := io.ReadAll(enc)
		if err != nil {
			t.Fatal(err)
		}
		if err := enc.Wait(); err != nil {
			t.Fatal(err)
		}
		frames := NewMP3Splitter(kbit).Push(data)
		if want := seconds * Rate / SamplesPerMP3Frame; len(frames) < want || len(frames) > want+3 {
			t.Fatalf("%dk: %d frames, want about %d", kbit, len(frames), want)
		}
		if len(data) != len(frames)*len(frames[0].Data) {
			t.Fatalf("%dk: %d bytes do not consist of %d frames only", kbit, len(data), len(frames))
		}

		dec, err := NewDecoder(FormatMP3)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for _, f := range frames[len(frames)/2:] {
				_, _ = dec.Write(f.Data)
			}
			_ = dec.CloseWrite()
		}()
		raw, err := io.ReadAll(dec)
		if err != nil {
			t.Fatal(err)
		}
		if err := dec.Wait(); err != nil {
			t.Fatal(err)
		}
		samples := DecodeF32LE(nil, raw)
		var peak float32
		for _, v := range samples {
			peak = max(peak, v)
		}
		if len(samples) < Rate*Channels/2 || peak < 0.4 || peak > 0.65 {
			t.Fatalf("%dk: decoded %d samples with peak %v", kbit, len(samples), peak)
		}
	}
}
