package audio

import (
	"fmt"
	"math"
	"testing"
	"time"
)

// fit measures a block that should hold one sine of roughly the frequency hz:
// its amplitude, and how much of the signal is something else (in dB).
func fit(x []float64, hz float64) (amplitude, residual float64) {
	solve := func(w float64) (a, b, rest float64) {
		var cc, ss, cs, xc, xs, xx float64
		for n, v := range x {
			c, s := math.Cos(w*float64(n)), math.Sin(w*float64(n))
			cc, ss, cs = cc+c*c, ss+s*s, cs+c*s
			xc, xs, xx = xc+v*c, xs+v*s, xx+v*v
		}
		det := cc*ss - cs*cs
		a, b = (xc*ss-xs*cs)/det, (xs*cc-xc*cs)/det
		return a, b, max(0, xx-a*xc-b*xs) / xx
	}
	// The speed correction shifts the frequency by up to 0.5 %.
	lo, hi := 2*math.Pi*hz/Rate*0.994, 2*math.Pi*hz/Rate*1.006
	step := 2 * math.Pi / float64(len(x)) / 8
	best, least := lo, math.Inf(1)
	for w := lo; w <= hi; w += step / 4 {
		if _, _, r := solve(w); r < least {
			best, least = w, r
		}
	}
	lo, hi = best-step/4, best+step/4
	for range 40 {
		m1, m2 := lo+(hi-lo)/3, hi-(hi-lo)/3
		_, _, r1 := solve(m1)
		_, _, r2 := solve(m2)
		if r1 < r2 {
			hi = m2
		} else {
			lo = m1
		}
	}
	a, b, r := solve(lo)
	return math.Hypot(a, b), 10 * math.Log10(r+1e-20)
}

// Reading slightly faster or slower must not colour the sound: high tones keep
// their level and no audible distortion appears.
func TestJitterBufferKeepsHighFrequencies(t *testing.T) {
	// Plain arithmetic on one goroutine: the race detector finds nothing here
	// but makes it take minutes.
	if raceDetector {
		t.Skip("runs without -race")
	}
	for _, hz := range []float64{1000, 10000, 15000} {
		for _, ppm := range []float64{-200, 200} {
			t.Run(fmt.Sprintf("%.0fHz_%+.0fppm", hz, ppm), func(t *testing.T) {
				b := NewJitterBuffer(500 * time.Millisecond)
				out := make([]float32, BlockSamples)
				block := make([]float64, BlockFrames)
				var due float64
				sent := 0
				write := func(frames int) {
					chunk := make([]float32, frames*Channels)
					for i := range frames {
						v := float32(0.5 * math.Sin(2*math.Pi*hz*float64(sent+i)/Rate))
						chunk[2*i], chunk[2*i+1] = v, v
					}
					sent += frames
					b.Write(chunk)
				}
				write(Frames(500 * time.Millisecond))
				// A full second of speed correction passes many sample phases.
				lowest, highest, worst := 10.0, -10.0, -200.0
				for i := range 500 {
					due += BlockFrames * (1 + ppm*1e-6)
					n := int(due)
					due -= float64(n)
					write(n)
					if b.Read(out) == 0 {
						t.Fatal("gap")
					}
					if i < 5 {
						continue
					}
					for n := range block {
						block[n] = float64(out[2*n])
					}
					amplitude, residual := fit(block, hz)
					level := 20 * math.Log10(amplitude/0.5)
					lowest, highest, worst = min(lowest, level), max(highest, level), max(worst, residual)
				}
				if lowest < -0.2 || highest > 0.2 {
					t.Errorf("level varies from %.2f to %.2f dB", lowest, highest)
				}
				if worst > -55 {
					t.Errorf("distortion up to %.1f dB", worst)
				}
			})
		}
	}
}
