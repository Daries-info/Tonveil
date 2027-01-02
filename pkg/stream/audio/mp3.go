package audio

// SamplesPerMP3Frame is fixed for MPEG-1 layer III.
const SamplesPerMP3Frame = 1152

// bitrateIndex is the header value of the supported MP3 bitrates (kbit/s).
var bitrateIndex = map[int]byte{64: 5, 96: 7, 128: 9, 192: 11, 256: 13, 320: 14}

// Bitrates are the MP3 bitrates a listener can choose, in kbit/s.
var Bitrates = []int{64, 96, 128, 192, 256, 320}

// ValidBitrate reports whether kbit is offered.
func ValidBitrate(kbit int) bool {
	_, ok := bitrateIndex[kbit]
	return ok
}

// MP3Splitter cuts the output of the encoder into frames. At 48 kHz and a
// constant bitrate every frame has the same size (no padding).
type MP3Splitter struct {
	buf    []byte
	size   int
	header byte // bitrate index and sample rate
}

// NewMP3Splitter expects 48 kHz frames of the given constant bitrate.
func NewMP3Splitter(kbit int) *MP3Splitter {
	return &MP3Splitter{size: 144 * kbit * 1000 / Rate, header: bitrateIndex[kbit]<<4 | 0x04}
}

// Push adds encoder output and returns the complete frames.
func (s *MP3Splitter) Push(data []byte) []Packet {
	s.buf = append(s.buf, data...)
	var frames []Packet
	pos := 0
	for pos+s.size <= len(s.buf) {
		h := s.buf[pos:]
		// Sync word, MPEG-1, layer III; then bitrate and sample rate.
		if h[0] != 0xFF || h[1]&0xFE != 0xFA || h[2]&0xFE != s.header {
			pos++
			continue
		}
		frames = append(frames, Packet{Data: append([]byte(nil), s.buf[pos:pos+s.size]...), Samples: SamplesPerMP3Frame})
		pos += s.size
	}
	s.buf = s.buf[:copy(s.buf, s.buf[pos:])]
	return frames
}
