package audio

// SamplesPerAACFrame is fixed for AAC LC.
const SamplesPerAACFrame = 1024

// adtsHeader is the length of an ADTS header without checksum.
const adtsHeader = 7

// ADTSSplitter cuts AAC in ADTS into frames. It expects what the encoder
// writes: AAC LC, 48 kHz, stereo.
type ADTSSplitter struct{ buf []byte }

// adtsLength is the length of the frame that starts at h; 0 if h is no header.
func adtsLength(h []byte) int {
	// Sync word and layer, then profile LC and 48 kHz, then two channels.
	if h[0] != 0xFF || h[1]&0xF6 != 0xF0 || h[2]&0xFC != 0x4C || h[2]&0x01 != 0 || h[3]&0xC0 != 0x80 {
		return 0
	}
	n := int(h[3]&0x03)<<11 | int(h[4])<<3 | int(h[5])>>5
	if n <= adtsHeader {
		return 0
	}
	return n
}

// Push adds encoder output and returns the complete frames. A frame counts once
// the next header follows it, so a false sync word is not taken for a frame.
func (s *ADTSSplitter) Push(data []byte) []Packet {
	s.buf = append(s.buf, data...)
	var packets []Packet
	pos := 0
	for pos+adtsHeader <= len(s.buf) {
		n := adtsLength(s.buf[pos:])
		if n == 0 {
			pos++
			continue
		}
		if pos+n+adtsHeader > len(s.buf) {
			break
		}
		if adtsLength(s.buf[pos+n:]) == 0 {
			pos++
			continue
		}
		packets = append(packets, Packet{Data: append([]byte(nil), s.buf[pos:pos+n]...), Samples: SamplesPerAACFrame})
		pos += n
	}
	s.buf = s.buf[:copy(s.buf, s.buf[pos:])]
	return packets
}
