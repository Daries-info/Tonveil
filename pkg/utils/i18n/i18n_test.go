package i18n

import (
	"errors"
	"regexp"
	"slices"
	"testing"
)

var verbs = regexp.MustCompile(`%[a-z]`)

func TestCatalogIsComplete(t *testing.T) {
	for key, msg := range catalog {
		if msg.en == "" || msg.de == "" {
			t.Errorf("%s: missing translation", key)
		}
		if en, de := verbs.FindAllString(msg.en, -1), verbs.FindAllString(msg.de, -1); !slices.Equal(en, de) {
			t.Errorf("%s: placeholders differ: %v vs %v", key, en, de)
		}
	}
}

func TestParse(t *testing.T) {
	for in, want := range map[string]Lang{"": EN, "en": EN, "DE": DE, " de ": DE} {
		if got, ok := Parse(in); !ok || got != want {
			t.Errorf("Parse(%q) = %q, %v", in, got, ok)
		}
	}
	if _, ok := Parse("fr"); ok {
		t.Error("fr must be rejected")
	}
}

func TestError(t *testing.T) {
	kind := errors.New("kind")
	err := NewError(kind, ErrPortInUse, 8000)
	if !errors.Is(err, kind) {
		t.Error("kind is lost")
	}
	if got := err.Error(); got != "Port 8000 is already in use" {
		t.Errorf("Error() = %q", got)
	}
	if got := DE.T(err.Key, err.Args...); got != "Port 8000 ist bereits belegt" {
		t.Errorf("German = %q", got)
	}
	with := err.With(map[string]any{"port": 8000})
	if with.Details["port"] != 8000 || !errors.Is(with, kind) || with.Error() != "Port 8000 is already in use" {
		t.Errorf("With: %v %v", with, with.Details)
	}
}
