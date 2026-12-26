package stream_test

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
)

// change stores a new configuration and applies it to the running stream.
func (h *harness) change(st storage.Stream, edit func(*storage.Stream)) storage.Stream {
	h.t.Helper()
	next := st
	edit(&next)
	if err := h.store.InTx(h.t.Context(), func(q storage.Queries) error {
		var err error
		next, err = q.UpdateStream(h.t.Context(), st, next, storage.PortRequest{})
		return err
	}); err != nil {
		h.t.Fatal(err)
	}
	h.engine.Reconcile(h.t.Context(), st.ID)
	return next
}

func TestListenerFormats(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("formats", 0)
	h.start(st)
	aac := listen(t, "http", st, "?format=aac&bitrate=192", "Icy-MetaData", "1")
	opus := listen(t, "https", st, "?format=opus")
	if got := aac.resp.Header.Get("Content-Type"); got != "audio/aac" || aac.resp.Header.Get("icy-metaint") == "" {
		t.Errorf("aac: %q", got)
	}
	if got := opus.resp.Header.Get("Content-Type"); got != "audio/ogg" || opus.resp.Header.Get("icy-metaint") != "" {
		t.Errorf("opus: %q", got)
	}
	time.Sleep(3 * time.Second)
	// Joining a running Ogg stream starts with the header pages.
	late := listen(t, "http", st, "?format=opus")
	waitFor(t, "audio", func() bool { return len(late.bytes()) > 4000 })
	for _, l := range []*listening{opus, late} {
		data := l.bytes()
		if !bytes.HasPrefix(data, []byte("OggS")) || !bytes.Contains(data[:100], []byte("OpusHead")) {
			t.Fatalf("no Ogg header: %q", data[:min(len(data), 60)])
		}
		dec, err := audio.NewDecoder(audio.FormatOggOpus)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			_, _ = dec.Write(data)
			_ = dec.CloseWrite()
		}()
		raw, _ := io.ReadAll(dec)
		_ = dec.Wait()
		if seconds := float64(len(raw)) / 8 / audio.Rate; seconds < 1 {
			t.Errorf("%.1f s of Opus decoded", seconds)
		}
	}
	status := h.engine.Status(st)
	var names []string
	for _, v := range status.Variants {
		names = append(names, fmt.Sprintf("%s=%d", v.Variant, v.Listeners))
	}
	if got := fmt.Sprint(names); got != "[aac/192=1 opus/128=2]" {
		t.Errorf("variants %s", got)
	}

	// What a stream does not offer is refused; the default variant stays.
	// The listeners so far would count against the variants of the address.
	for _, l := range []*listening{aac, opus, late} {
		l.cancel()
	}
	waitFor(t, "no listeners", func() bool { return h.engine.Status(st).Listeners == 0 })
	st = h.change(st, func(s *storage.Stream) { s.ListenerFormats = []string{"mp3"} })
	for query, want := range map[string]int{"?format=aac": 400, "?format=opus": 400, "": 200, "?bitrate=320": 200} {
		if l := listen(t, "http", st, query); l.resp.StatusCode != want {
			t.Errorf("%q: %d, want %d", query, l.resp.StatusCode, want)
		}
	}
	st = h.change(st, func(s *storage.Stream) {
		s.ListenerFormats, s.ListenerBitrates = []string{"aac"}, []int{256}
	})
	for query, want := range map[string]int{"": 200, "?bitrate=320": 400, "?format=aac&bitrate=256": 200} {
		if l := listen(t, "http", st, query); l.resp.StatusCode != want {
			t.Errorf("%q: %d, want %d", query, l.resp.StatusCode, want)
		}
	}
}

func TestEncoderPlaces(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("places", 0)
	h.start(st)

	// One address gets two variants besides the default one.
	first := listen(t, "http", st, "?format=aac&bitrate=192")
	second := listen(t, "http", st, "?format=opus")
	if first.resp.StatusCode != 200 || second.resp.StatusCode != 200 {
		t.Fatal(first.resp.StatusCode, second.resp.StatusCode)
	}
	if l := listen(t, "http", st, "?bitrate=320"); l.resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("third variant: %d", l.resp.StatusCode)
	}
	for _, query := range []string{"", "?format=aac&bitrate=192"} {
		if l := listen(t, "http", st, query); l.resp.StatusCode != 200 {
			t.Errorf("%q: %d", query, l.resp.StatusCode)
		}
	}

	// A full house: an encoder without listeners gives up its place at once.
	settings := *h.settings.Load()
	settings.MaxEncoders = 2
	h.settings.Store(&settings)
	other := h.createStream("other", 0)
	h.start(other)
	if l := listen(t, "http", other, "?bitrate=320"); l.resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("no place left: %d", l.resp.StatusCode)
	}
	if l := listen(t, "http", other, ""); l.resp.StatusCode != 200 {
		t.Errorf("the default variant needs no place: %d", l.resp.StatusCode)
	}
	second.cancel()
	waitFor(t, "the listener to be gone", func() bool {
		for _, v := range h.engine.Status(st).Variants {
			if v.Variant.Format == audio.FormatOpus {
				return v.Listeners == 0
			}
		}
		return false
	})
	if l := listen(t, "http", other, "?bitrate=320"); l.resp.StatusCode != 200 {
		t.Errorf("the idle encoder did not make room: %d", l.resp.StatusCode)
	}
}

func TestSilentConnectionsAreLimited(t *testing.T) {
	h := newHarness(t)
	st := h.createStream("silent", 0)
	h.start(st)
	address := "127.0.0.1:" + strconv.Itoa(st.ListenerPort)
	var open []net.Conn
	defer func() {
		for _, c := range open {
			_ = c.Close()
		}
	}()
	for range 40 {
		c, err := net.Dial("tcp", address)
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, c)
	}
	// Those over the limit are closed at once.
	closed := 0
	for _, c := range open {
		_ = c.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		if _, err := c.Read(make([]byte, 1)); err == io.EOF {
			closed++
		}
	}
	if closed != 8 {
		t.Errorf("%d of 40 closed, want 8", closed)
	}
	for _, c := range open {
		_ = c.Close()
	}
	open = nil
	waitFor(t, "room again", func() bool {
		resp, err := insecure().Get("http://" + address + "/status")
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == 200
	})
}
