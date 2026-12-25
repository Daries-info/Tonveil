package audio

import "math"

// The speed correction of the jitter buffer reads between samples. A windowed
// sinc filter does that without dulling high tones, which straight lines
// between samples would (5 dB at 15 kHz).
const (
	filterTaps = 32
	// filterPhases are the precomputed positions between two samples.
	filterPhases = 512
	// filterCutoff relative to half the sample rate.
	filterCutoff = 0.97
	// filterBeta shapes the Kaiser window.
	filterBeta = 7.0
)

var filter = func() (table [filterPhases + 1][filterTaps]float32) {
	// bessel is the modified Bessel function of order zero.
	bessel := func(x float64) float64 {
		sum, term := 1.0, 1.0
		for k := 1; k < 40; k++ {
			term *= (x / (2 * float64(k))) * (x / (2 * float64(k)))
			sum += term
		}
		return sum
	}
	for p := range table {
		var weights [filterTaps]float64
		total := 0.0
		for t := range filterTaps {
			x := float64(t-(filterTaps/2-1)) - float64(p)/filterPhases
			sinc := filterCutoff
			if x != 0 {
				sinc = math.Sin(math.Pi*filterCutoff*x) / (math.Pi * x)
			}
			edge := x / (filterTaps / 2)
			weights[t] = sinc * bessel(filterBeta*math.Sqrt(max(0, 1-edge*edge))) / bessel(filterBeta)
			total += weights[t]
		}
		for t := range filterTaps {
			table[p][t] = float32(weights[t] / total)
		}
	}
	return table
}()
