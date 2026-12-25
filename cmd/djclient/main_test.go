package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A self-signed certificate is trusted only with its exact fingerprint.
func TestFingerprintPinning(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	sum := sha256.Sum256(server.Certificate().Raw)
	right := hex.EncodeToString(sum[:])

	get := func(fingerprint string) error {
		client := &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfig(fingerprint)}}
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
