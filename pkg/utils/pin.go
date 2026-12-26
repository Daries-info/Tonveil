package utils

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"strings"
)

// FingerprintError says that a server presented another certificate than the
// expected one.
type FingerprintError struct{ Got string }

func (e *FingerprintError) Error() string { return "certificate fingerprint is " + e.Got }

// NormalFingerprint takes a fingerprint as written by people: with or without
// colons, in either case.
func NormalFingerprint(f string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(f), ":", ""))
}

// PinnedTLS trusts exactly the certificate with the given SHA-256 fingerprint,
// or verifies as usual without one.
func PinnedTLS(fingerprint string) *tls.Config {
	config := &tls.Config{MinVersion: tls.VersionTLS12}
	if fingerprint == "" {
		return config
	}
	want := NormalFingerprint(fingerprint)
	// The fingerprint replaces the check against certificate authorities.
	config.InsecureSkipVerify = true
	// Unlike VerifyPeerCertificate this also runs for a resumed session.
	config.VerifyConnection = func(state tls.ConnectionState) error {
		if len(state.PeerCertificates) == 0 {
			return errors.New("no certificate")
		}
		sum := sha256.Sum256(state.PeerCertificates[0].Raw)
		if got := hex.EncodeToString(sum[:]); got != want {
			return &FingerprintError{Got: got}
		}
		return nil
	}
	return config
}

// Leaf parses the first certificate of a chain in PEM form and returns its
// fingerprint.
func Leaf(certPEM []byte) (string, error) {
	block := pemCertificate(certPEM)
	if block == nil {
		return "", errors.New("no certificate")
	}
	if _, err := x509.ParseCertificate(block); err != nil {
		return "", err
	}
	sum := sha256.Sum256(block)
	return hex.EncodeToString(sum[:]), nil
}

// pemCertificate is the content of the first certificate block.
func pemCertificate(data []byte) []byte {
	for {
		block, rest := pem.Decode(data)
		if block == nil {
			return nil
		}
		if block.Type == "CERTIFICATE" {
			return block.Bytes
		}
		data = rest
	}
}
