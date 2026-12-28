package library

import (
	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// Code says why the library refused something. The API turns it into a status.
type Code string

const (
	CodeBadPath     Code = "bad_path"
	CodeUnavailable Code = "location_unavailable"
	CodeReadOnly    Code = "read_only"
	CodeOverlap     Code = "conflict"
	CodeNoSpace     Code = "no_space"
	CodeNoLocation  Code = "no_location"
	CodeDuplicate   Code = "duplicate"
	CodeFormat      Code = "unsupported_format"
	CodeTooLarge    Code = "too_large"
	CodeBusy        Code = "busy"
	CodeIncomplete  Code = "incomplete"
	CodeNotEmpty    Code = "not_empty"
)

// Error is a refusal with a message for the client.
type Error struct {
	Code Code
	Key  i18n.Key
	Args []any
	// MediaID is the title that already has this content.
	MediaID uuid.UUID
}

func (e *Error) Error() string { return i18n.EN.T(e.Key, e.Args...) }

func refuse(code Code, key i18n.Key, args ...any) *Error {
	return &Error{Code: code, Key: key, Args: args}
}
