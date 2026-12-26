package audio

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"slices"
	"sync/atomic"
)

const (
	// SamplesPerOpusPacket is the packet length the encoder is told to use.
	SamplesPerOpusPacket = Rate / 50
	// opusPagePackets is the number of packets in one page, 100 ms.
	opusPagePackets = 5
	// opusOverlap packets are repeated at the start of a new link, so the
	// decoder has settled when the new audio begins.
	opusOverlap = 4
	// minLink limits how often a title change starts a new link.
	minLink = 5 * Rate

	oggHeader    = 27
	oggContinued = 0x01
	oggFirst     = 0x02
	oggLast      = 0x04
)

var oggCRC = func() (table [256]uint32) {
	for i := range table {
		c := uint32(i) << 24
		for range 8 {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04C11DB7
			} else {
				c <<= 1
			}
		}
		table[i] = c
	}
	return table
}()

func oggChecksum(page []byte) uint32 {
	var c uint32
	for _, b := range page {
		c = c<<8 ^ oggCRC[byte(c>>24)^b]
	}
	return c
}

// oggPage builds one page holding complete packets.
func oggPage(serial, seq uint32, flags byte, granule int64, packets [][]byte) []byte {
	var lacing []byte
	size := 0
	for _, p := range packets {
		n := len(p)
		size += n
		for ; n >= 255; n -= 255 {
			lacing = append(lacing, 255)
		}
		lacing = append(lacing, byte(n))
	}
	page := make([]byte, oggHeader, oggHeader+len(lacing)+size)
	copy(page, "OggS")
	page[5] = flags
	binary.LittleEndian.PutUint64(page[6:], uint64(granule))
	binary.LittleEndian.PutUint32(page[14:], serial)
	binary.LittleEndian.PutUint32(page[18:], seq)
	page[26] = byte(len(lacing))
	page = append(page, lacing...)
	for _, p := range packets {
		page = append(page, p...)
	}
	binary.LittleEndian.PutUint32(page[22:], oggChecksum(page))
	return page
}

// OggReader takes the packets out of the Ogg stream of the Opus encoder.
type OggReader struct {
	buf    []byte
	packet []byte // the unfinished packet of the last page
}

// Push adds encoder output and returns the complete packets. The headers of the
// Opus stream have no samples.
func (r *OggReader) Push(data []byte) []Packet {
	r.buf = append(r.buf, data...)
	var packets []Packet
	pos := 0
	for pos+oggHeader <= len(r.buf) {
		h := r.buf[pos:]
		if string(h[:4]) != "OggS" {
			pos++
			continue
		}
		segments := int(h[26])
		if len(h) < oggHeader+segments {
			break
		}
		lacing := h[oggHeader : oggHeader+segments]
		size := 0
		for _, l := range lacing {
			size += int(l)
		}
		body := oggHeader + segments
		if len(h) < body+size {
			break
		}
		if h[5]&oggContinued == 0 {
			r.packet = r.packet[:0]
		}
		for _, l := range lacing {
			r.packet = append(r.packet, h[body:body+int(l)]...)
			body += int(l)
			if l < 255 {
				p := append([]byte(nil), r.packet...)
				packets = append(packets, Packet{Data: p, Samples: opusSamples(p)})
				r.packet = r.packet[:0]
			}
		}
		pos += body
	}
	r.buf = r.buf[:copy(r.buf, r.buf[pos:])]
	return packets
}

// opusSamples is the length of an Opus packet at 48 kHz, told by its first byte;
// 0 for the header packets.
func opusSamples(p []byte) int {
	if len(p) == 0 || bytes.HasPrefix(p, []byte("OpusHead")) || bytes.HasPrefix(p, []byte("OpusTags")) {
		return 0
	}
	config := int(p[0] >> 3)
	var frame int // in units of 2.5 ms
	switch {
	case config < 12: // SILK: 10, 20, 40, 60 ms
		frame = []int{4, 8, 16, 24}[config%4]
	case config < 16: // hybrid: 10, 20 ms
		frame = []int{4, 8}[config%2]
	default: // CELT: 2.5, 5, 10, 20 ms
		frame = 1 << (config % 4)
	}
	count := 1
	switch p[0] & 0x03 {
	case 1, 2:
		count = 2
	case 3:
		if len(p) < 2 {
			return 0
		}
		count = int(p[1] & 0x3F)
	}
	return count * frame * Rate / 400
}

// OpusMuxer builds the Ogg pages listeners get from Opus packets. With titles,
// a change of the title ends the chain link and starts one that carries it.
type OpusMuxer struct {
	titles atomic.Bool

	channels byte
	preSkip  uint16
	serial   uint32
	seq      uint32
	granule  int64 // samples in the link
	title    string
	head     []byte // header pages of the link
	page     [][]byte
	recent   [][]byte // the last packets, for the next link
}

// NewOpusMuxer creates a muxer without titles.
func NewOpusMuxer() *OpusMuxer { return &OpusMuxer{channels: Channels} }

// SetTitles switches the titles in the stream on or off.
func (m *OpusMuxer) SetTitles(on bool) { m.titles.Store(on) }

// Add takes the next packet and returns the pages that are complete. A page is
// only sent when the packet after it is there, so the last one of a link can be
// marked as such.
func (m *OpusMuxer) Add(p Packet, title string) []Frame {
	if p.Samples == 0 {
		// The headers of the encoder; a restarted one sends them again.
		if m.head == nil && len(p.Data) >= 12 && string(p.Data[:8]) == "OpusHead" {
			m.channels, m.preSkip = p.Data[9], binary.LittleEndian.Uint16(p.Data[10:])
		}
		return nil
	}
	var frames []Frame
	switch {
	case m.head == nil:
		m.start(title, m.preSkip)
	case m.titles.Load() && title != m.title && m.granule >= minLink:
		frames = append(frames, m.flush(oggLast))
		m.start(title, opusOverlap*SamplesPerOpusPacket)
		for _, old := range m.recent {
			m.page = append(m.page, old)
			m.granule += int64(opusSamples(old))
		}
	case len(m.page) >= opusPagePackets:
		frames = append(frames, m.flush(0))
	}
	m.page = append(m.page, p.Data)
	m.granule += int64(p.Samples)
	if len(m.recent) == opusOverlap {
		m.recent = slices.Delete(m.recent, 0, 1)
	}
	m.recent = append(m.recent, p.Data)
	return frames
}

// start begins a chain link with its two header pages.
func (m *OpusMuxer) start(title string, preSkip uint16) {
	m.serial, m.seq, m.granule, m.title = rand.Uint32(), 0, 0, title

	id := make([]byte, 19)
	copy(id, "OpusHead")
	id[8], id[9] = 1, m.channels
	binary.LittleEndian.PutUint16(id[10:], preSkip)
	binary.LittleEndian.PutUint32(id[12:], Rate)

	const vendor = "Tonveil"
	tags := []byte("OpusTags")
	tags = binary.LittleEndian.AppendUint32(tags, uint32(len(vendor)))
	tags = append(tags, vendor...)
	if m.titles.Load() && title != "" {
		// One page holds up to 255 segments; a title is never that long.
		comment := "TITLE=" + title[:min(len(title), 4000)]
		tags = binary.LittleEndian.AppendUint32(tags, 1)
		tags = binary.LittleEndian.AppendUint32(tags, uint32(len(comment)))
		tags = append(tags, comment...)
	} else {
		tags = binary.LittleEndian.AppendUint32(tags, 0)
	}

	head := oggPage(m.serial, 0, oggFirst, 0, [][]byte{id})
	m.head = append(head, oggPage(m.serial, 1, 0, 0, [][]byte{tags})...)
	m.seq = 2
}

// flush turns the collected packets into a page.
func (m *OpusMuxer) flush(flags byte) Frame {
	f := Frame{Data: oggPage(m.serial, m.seq, flags, m.granule, m.page), Title: m.title, Head: m.head}
	m.seq++
	m.page = m.page[:0]
	return f
}
