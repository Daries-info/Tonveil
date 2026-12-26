package audio

import (
	"slices"
	"strconv"
	"time"
)

// FormatOpus is the listener format Opus in Ogg. Listeners also get FormatMP3
// and FormatAAC.
const FormatOpus = "opus"

// ListenerFormats are the formats a listener can choose.
var ListenerFormats = []string{FormatMP3, FormatAAC, FormatOpus}

// Variant is one quality a stream can be listened to in.
type Variant struct {
	Format string
	Kbit   int
}

func (v Variant) String() string { return v.Format + "/" + strconv.Itoa(v.Kbit) }

// Valid reports whether the variant is offered at all.
func (v Variant) Valid() bool {
	return slices.Contains(ListenerFormats, v.Format) && ValidBitrate(v.Kbit)
}

// ContentType is the media type of the stream a listener gets.
func (v Variant) ContentType() string {
	switch v.Format {
	case FormatAAC:
		return "audio/aac"
	case FormatOpus:
		return "audio/ogg"
	}
	return "audio/mpeg"
}

// Titles reports whether ICY titles can be inserted between the frames; in Ogg
// they would break the container.
func (v Variant) Titles() bool { return v.Format != FormatOpus }

// frameSamples is the length of one ring frame of the variant: a frame of the
// codec, for Opus a whole page.
func (v Variant) frameSamples() int {
	switch v.Format {
	case FormatAAC:
		return SamplesPerAACFrame
	case FormatOpus:
		return opusPagePackets * SamplesPerOpusPacket
	}
	return SamplesPerMP3Frame
}

// Frames is the number of ring frames that hold audio of this duration.
func (v Variant) Frames(d time.Duration) int {
	n := int64(v.frameSamples())
	return int((int64(d)*Rate/int64(time.Second) + n - 1) / n)
}

// wake is how often readers of a ring are woken.
const wake = 100 * time.Millisecond

// NewRing creates a ring that holds at least this much audio of the variant.
func (v Variant) NewRing(keep time.Duration) *Ring {
	every := max(1, int(int64(wake)*Rate/int64(time.Second))/v.frameSamples())
	return NewRing(v.Frames(keep), every)
}

// Packet is one piece of encoder output and its length in samples per channel.
// Headers of a container have no samples.
type Packet struct {
	Data    []byte
	Samples int
}

// Splitter cuts the output of an encoder into packets.
type Splitter interface{ Push(data []byte) []Packet }

// NewSplitter reads the output of the encoder of the variant.
func NewSplitter(v Variant) Splitter {
	switch v.Format {
	case FormatAAC:
		return &ADTSSplitter{}
	case FormatOpus:
		return &OggReader{}
	}
	return NewMP3Splitter(v.Kbit)
}

// Framer turns packets into the frames listeners get. It outlives the encoder
// process, so a restarted one continues the same stream.
type Framer interface {
	// Add takes the next packet and the title on air at it.
	Add(p Packet, title string) []Frame
}

// NewFramer creates the framer of a variant.
func NewFramer(v Variant) Framer {
	if v.Format == FormatOpus {
		return NewOpusMuxer()
	}
	return rawFramer{}
}

// rawFramer passes codec frames on as they are.
type rawFramer struct{}

func (rawFramer) Add(p Packet, title string) []Frame {
	return []Frame{{Data: p.Data, Title: title}}
}
