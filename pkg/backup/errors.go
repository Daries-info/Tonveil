package backup

import "github.com/Daries-info/Tonveil/pkg/utils/i18n"

// Code says why the backup refused something.
type Code string

const (
	CodeInvalid     Code = "invalid"
	CodeConflict    Code = "conflict"
	CodeUnavailable Code = "unavailable"
)

// Error is a refusal with a message for the user.
type Error struct {
	Code Code
	Key  i18n.Key
	Args []any
}

func (e *Error) Error() string { return i18n.EN.T(e.Key, e.Args...) }

func refuse(code Code, key i18n.Key, args ...any) *Error {
	return &Error{Code: code, Key: key, Args: args}
}
