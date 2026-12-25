// Package audio holds the building blocks of the audio path: PCM format,
// jitter buffer, MP3 framing, frame ring and the ffmpeg processes.
package audio

import (
	"encoding/binary"
	"math"
	"time"
)

// Every source is converted to this format before it reaches a stream:
// 48 kHz, stereo, float32, interleaved, handled in blocks of 20 ms.
const (
	Rate         = 48000
	Channels     = 2
	BlockFrames  = 960
	BlockSamples = BlockFrames * Channels
	// BlockDuration is the playing time of one block.
	BlockDuration = 20 * time.Millisecond
	// FrameBytes is one sample per channel as f32le.
	FrameBytes = Channels * 4
)

// Duration is the playing time of a number of frames.
func Duration(frames int) time.Duration {
	return time.Duration(frames) * time.Second / Rate
}

// Frames is the number of frames that play in d.
func Frames(d time.Duration) int {
	return int(d * Rate / time.Second)
}

// AppendF32LE writes samples as little-endian float32.
func AppendF32LE(dst []byte, samples []float32) []byte {
	for _, v := range samples {
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(v))
	}
	return dst
}

// DecodeF32LE converts complete little-endian float32 values and returns the
// samples. Invalid values become silence.
func DecodeF32LE(dst []float32, src []byte) []float32 {
	for i := 0; i+4 <= len(src); i += 4 {
		v := math.Float32frombits(binary.LittleEndian.Uint32(src[i:]))
		if v != v || v > 8 || v < -8 {
			v = 0
		}
		dst = append(dst, v)
	}
	return dst
}

// DecodeS16LE converts complete signed 16-bit values.
func DecodeS16LE(dst []float32, src []byte) []float32 {
	for i := 0; i+2 <= len(src); i += 2 {
		dst = append(dst, float32(int16(binary.LittleEndian.Uint16(src[i:])))/32768)
	}
	return dst
}
