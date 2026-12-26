package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Daries-info/Tonveil/pkg/stream/ingest"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// A self-signed certificate is trusted only with its exact fingerprint.
func TestFingerprintPinning(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	sum := sha256.Sum256(server.Certificate().Raw)
	right := hex.EncodeToString(sum[:])

	get := func(fingerprint string) error {
		client := &http.Client{Transport: &http.Transport{TLSClientConfig: utils.PinnedTLS(fingerprint)}}
		resp, err := client.Get(server.URL)
		if err == nil {
			resp.Body.Close()
		}
		return err
	}
	if err := get(right); err != nil {
		t.Errorf("right fingerprint: %v", err)
	}
	if err := get(strings.ToUpper(right)); err != nil {
		t.Errorf("upper case: %v", err)
	}
	if err := get(strings.Repeat("0", 64)); err == nil {
		t.Error("a wrong fingerprint was accepted")
	}
	if err := get(""); err == nil {
		t.Error("without a fingerprint an unknown certificate must be rejected")
	}
}

func TestStatusShowsTheWait(t *testing.T) {
	var lines []string
	s := newStatus(func(key i18n.Key, args ...any) { lines = append(lines, i18n.EN.T(key, args...)) })
	s.close() // the countdown is driven by hand here
	s.closed = false
	wait := 12_000
	s.update(ingest.ServerMessage{Type: ingest.TypeWelcome, Stream: "Radio", State: "waiting", OnAirInMS: &wait})
	start := time.Now()
	s.update(ingest.ServerMessage{Type: ingest.TypeState, State: "waiting", OnAirInMS: &wait})
	for _, after := range []int{2, 4, 7, 11} {
		s.count(start.Add(time.Duration(after) * time.Second))
	}
	s.update(ingest.ServerMessage{Type: ingest.TypeState, State: "live"})
	s.update(ingest.ServerMessage{Type: ingest.TypeState, State: "live"})
	s.count(start.Add(20 * time.Second))
	want := []string{
		"Connected to Radio", "Waiting, on air in about 12 s", "Waiting, on air in about 10 s",
		"Waiting, on air in about 5 s", "Waiting, on air in about 1 s", "On air: Radio",
	}
	if !slices.Equal(lines, want) {
		t.Errorf("lines: %q", lines)
	}
}
