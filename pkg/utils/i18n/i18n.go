// Package i18n holds every text the running system shows to people.
package i18n

import (
	"fmt"
	"strings"
)

// Lang is a supported system language.
type Lang string

const (
	EN Lang = "en"
	DE Lang = "de"

	// Default is used when nothing else is configured.
	Default = EN
)

// Parse reads a language setting. An empty value selects the default.
func Parse(v string) (Lang, bool) {
	switch Lang(strings.ToLower(strings.TrimSpace(v))) {
	case "":
		return Default, true
	case EN:
		return EN, true
	case DE:
		return DE, true
	}
	return Default, false
}

// Key identifies a message.
type Key string

type text struct{ en, de string }

// T returns the message in the given language.
func (l Lang) T(key Key, args ...any) string {
	t, ok := catalog[key]
	if !ok {
		return string(key)
	}
	s := t.en
	if l == DE {
		s = t.de
	}
	if len(args) == 0 {
		return s
	}
	return fmt.Sprintf(s, args...)
}

// Error is an error with a translatable message.
type Error struct {
	// Kind is the sentinel error this one belongs to.
	Kind error
	Key  Key
	Args []any
	// Details are values for programs; they are never translated.
	Details map[string]any
}

// NewError creates a translatable error.
func NewError(kind error, key Key, args ...any) *Error {
	return &Error{Kind: kind, Key: key, Args: args}
}

// With adds values for programs and returns the error.
func (e *Error) With(details map[string]any) *Error {
	e.Details = details
	return e
}

// Error returns the English message.
func (e *Error) Error() string { return EN.T(e.Key, e.Args...) }

// Unwrap makes errors.Is work with Kind.
func (e *Error) Unwrap() error { return e.Kind }
