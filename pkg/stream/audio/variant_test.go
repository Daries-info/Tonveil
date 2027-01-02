package audio

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"testing"
	"time"
)

// convert runs data through a codec.
func convert(t *testing.T, c Codec, data []byte) []byte {
	t.Helper()
	go func() {
		_, _ = c.Write(data)
		_ = c.CloseWrite()
	}()
	out, err := io.ReadAll(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Wait(); err != nil {
		t.Fatal(err)
	}
	return out
}

// encode returns the output of the encoder of v for a tone, and its packets,
// read in small pieces the way a pipe delivers them.
func encode(t *testing.T, v Variant, samples []float32) []Packet {
	t.Helper()
	enc, err := NewEncoder(v)
	if err != nil {
		t.Fatal(err)
	}
	data := convert(t, enc, AppendF32LE(nil, samples))
	splitter := NewSplitter(v)
	var packets []Packet
	for len(data) > 0 {
		n := min(137, len(data))
		packets = append(packets, splitter.Push(data[:n])...)
		data = data[n:]
	}
	return packets
}

// sweep is a signal that does not repeat, so a gap or a repetition shows.
func sweep(frames int) []float32 {
	samples := make([]float32, frames*Channels)
	for i := range frames {
		x := float64(i) / Rate
		v := float32(0.4 * math.Sin(2*math.Pi*(300+40*x)*x))
		samples[2*i], samples[2*i+1] = v, v
	}
	return samples
}

func decodeOgg(t *testing.T, data []byte) []float32 {
	t.Helper()
	// The decoder for DJs reads Ogg Opus.
	dec, err := NewDecoder(FormatOggOpus)
	if err != nil {
		t.Fatal(err)
	}
	return DecodeF32LE(nil, convert(t, dec, data))
}

func TestAACRoundTrip(t *testing.T) {
	const seconds = 2
	for _, kbit := range Bitrates {
		packets := encode(t, Variant{FormatAAC, kbit}, sweep(seconds*Rate))
		if want := seconds * Rate / SamplesPerAACFrame; len(packets) < want-1 || len(packets) > want+3 {
			t.Fatalf("%dk: %d frames, want about %d", kbit, len(packets), want)
		}
		// A listener may join at any frame.
		var half []byte
		for _, p := range packets[len(packets)/2:] {
			half = append(half, p.Data...)
		}
		dec, err := NewDecoder(FormatAAC)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(DecodeF32LE(nil, convert(t, dec, half))) / Channels; n < Rate*9/10 {
			t.Fatalf("%dk: decoded %d samples from half of the stream", kbit, n)
		}
	}
}

// links splits an Ogg stream into its chain links.
func links(t *testing.T, data []byte) [][]byte {
	t.Helper()
	var found [][]byte
	var serial uint32
	for len(data) > 0 {
		if len(data) < oggHeader || string(data[:4]) != "OggS" {
			t.Fatal("no page")
		}
		size := oggHeader + int(data[26])
		for _, l := range data[oggHeader:size] {
			size += int(l)
		}
		page := bytes.Clone(data[:size])
		sum := binary.LittleEndian.Uint32(page[22:])
		clear(page[22:26])
		if sum != oggChecksum(page) {
			t.Fatal("wrong checksum")
		}
		binary.LittleEndian.PutUint32(page[22:], sum)
		if page[5]&oggFirst != 0 {
			if s := binary.LittleEndian.Uint32(page[14:]); len(found) > 0 && s == serial {
				t.Fatal("two links with the same serial number")
			} else {
				serial = s
			}
			found = append(found, nil)
		}
		found[len(found)-1] = append(found[len(found)-1], page...)
		data = data[size:]
	}
	return found
}

// mux returns what a listener gets who is there from the start.
func mux(t *testing.T, m *OpusMuxer, packets []Packet, title func(samples int) string) []byte {
	t.Helper()
	var out, head []byte
	samples := 0
	for _, p := range packets {
		for _, f := range m.Add(p, title(samples)) {
			if head == nil || &head[0] != &f.Head[0] {
				head = f.Head
				out = append(out, head...)
			}
			out = append(out, f.Data...)
		}
		samples += p.Samples
	}
	return out
}

// Titles must not cost or repeat audio: the links decode to the same samples as
// the unbroken stream.
func TestOpusChain(t *testing.T) {
	packets := encode(t, Variant{FormatOpus, 192}, sweep(14*Rate))
	audio := 0
	for _, p := range packets {
		audio += p.Samples
	}
	if audio < 14*Rate || audio > 14*Rate+2*SamplesPerOpusPacket+Rate/10 {
		t.Fatalf("%d samples in the packets", audio)
	}

	whole := links(t, mux(t, NewOpusMuxer(), packets, func(int) string { return "a" }))
	if len(whole) != 1 {
		t.Fatalf("%d links without titles", len(whole))
	}
	titled := NewOpusMuxer()
	titled.SetTitles(true)
	// The second change comes too early and waits until the link is 5 s old.
	chain := links(t, mux(t, titled, packets, func(samples int) string {
		switch {
		case samples < 6*Rate:
			return "a"
		case samples < 7*Rate:
			return "b"
		}
		return "c"
	}))
	if len(chain) != 3 {
		t.Fatalf("%d links, want 3", len(chain))
	}
	for i, title := range []string{"a", "b", "c"} {
		if !bytes.Contains(chain[i], []byte("TITLE="+title)) {
			t.Errorf("link %d has no title %q", i, title)
		}
	}

	want := decodeOgg(t, whole[0])
	var got []float32
	var joins []int
	for _, link := range chain {
		joins = append(joins, len(got))
		got = append(got, decodeOgg(t, link)...)
	}
	// The muxer still holds back the last page of each, up to 100 ms, and the
	// pages of the two are not aligned.
	if diff := len(got) - len(want); diff < -Rate/10*Channels || diff > Rate/10*Channels {
		t.Fatalf("%d samples in the chain, %d unbroken", len(got)/Channels, len(want)/Channels)
	}
	for _, join := range joins[1:] {
		var errorSum, power float64
		for i := join; i < join+Rate/5*Channels; i++ {
			d := float64(got[i] - want[i])
			errorSum, power = errorSum+d*d, power+float64(want[i]*want[i])
		}
		if ratio := errorSum / power; ratio > 0.02 {
			t.Errorf("after the join at %v the audio differs: error ratio %.4f",
				Duration(join/Channels).Round(time.Millisecond), ratio)
		}
	}
}

// A restarted encoder sends its headers again; listeners get one stream.
func TestOpusRestart(t *testing.T) {
	packets := encode(t, Variant{FormatOpus, 128}, sweep(Rate))
	m := NewOpusMuxer()
	first := mux(t, m, packets, func(int) string { return "a" })
	again := mux(t, m, packets, func(int) string { return "a" })
	// The head of the link was part of the first pages only for a new listener.
	head := len(m.head)
	all := append(first, again[head:]...)
	if n := len(links(t, all)); n != 1 {
		t.Fatalf("%d links after a restart", n)
	}
	if got := len(decodeOgg(t, all)) / Channels; got < 19*Rate/10 {
		t.Fatalf("%d samples decoded", got)
	}
}

func TestVariants(t *testing.T) {
	for _, format := range ListenerFormats {
		v := Variant{format, 128}
		ring := v.Frames(12 * time.Second)
		if length := Duration(ring * v.frameSamples()); !v.Valid() || length < 12*time.Second || length > 13*time.Second {
			t.Errorf("%s: ring of %d frames is %v", v, ring, length)
		}
	}
	if (Variant{"flac", 128}).Valid() || (Variant{FormatMP3, 32}).Valid() {
		t.Error("unknown variants are not offered")
	}
}
