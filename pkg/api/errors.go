package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/Daries-info/Tonveil/pkg/backup"
	"github.com/Daries-info/Tonveil/pkg/library"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// Error codes are part of the API and never translated.
const (
	codeValidation          = "validation_failed"
	codeUnauthorized        = "unauthorized"
	codeForbidden           = "forbidden"
	codeNotFound            = "not_found"
	codeNotAllowed          = "method_not_allowed"
	codeTooLarge            = "too_large"
	codeConflict            = "conflict"
	codePortInUse           = "port_in_use"
	codeRangeExhausted      = "port_range_exhausted"
	codeLastAdmin           = "last_admin_key"
	codeNoDJ                = "no_dj"
	codeRateLimited         = "rate_limited"
	codeUnavailable         = "unavailable"
	codeInternal            = "internal"
	codeNotWaiting          = "not_waiting"
	codeNotPlaying          = "not_playing"
	codeChanged             = "changed"
	codeDuplicate           = "duplicate"
	codeReadOnly            = "read_only"
	codeNotEmpty            = "not_empty"
	codeLocationUnavailable = "location_unavailable"
	codeNoLocation          = "no_location"
	codeLengthRequired      = "length_required"
	codeUnsupported         = "unsupported_format"
	codeBusy                = "busy"
	codeNoSpace             = "no_space"
)

type apiError struct {
	status  int
	code    string
	key     i18n.Key
	args    []any
	details map[string]any
}

func (e *apiError) Error() string { return i18n.EN.T(e.key, e.args...) }

func fail(status int, code string, key i18n.Key, args ...any) *apiError {
	return &apiError{status: status, code: code, key: key, args: args}
}

func badRequest(key i18n.Key, args ...any) *apiError {
	return fail(http.StatusBadRequest, codeValidation, key, args...)
}

// invalidField is badRequest for a check after the schema; field and rule tell
// programs what failed.
func invalidField(field, rule string, key i18n.Key, args ...any) *apiError {
	e := badRequest(key, args...)
	e.details = map[string]any{"field": field, "rule": rule}
	return e
}

// libraryErrors maps the refusals of the library to status and code.
var libraryErrors = map[library.Code]struct {
	status int
	code   string
}{
	library.CodeBadPath:     {http.StatusBadRequest, codeValidation},
	library.CodeUnavailable: {http.StatusConflict, codeLocationUnavailable},
	library.CodeReadOnly:    {http.StatusConflict, codeReadOnly},
	library.CodeOverlap:     {http.StatusConflict, codeConflict},
	library.CodeNoSpace:     {http.StatusInsufficientStorage, codeNoSpace},
	library.CodeNoLocation:  {http.StatusConflict, codeNoLocation},
	library.CodeDuplicate:   {http.StatusConflict, codeDuplicate},
	library.CodeFormat:      {http.StatusUnsupportedMediaType, codeUnsupported},
	library.CodeTooLarge:    {http.StatusRequestEntityTooLarge, codeTooLarge},
	library.CodeBusy:        {http.StatusServiceUnavailable, codeBusy},
	library.CodeIncomplete:  {http.StatusBadRequest, codeValidation},
	library.CodeNotEmpty:    {http.StatusConflict, codeNotEmpty},
}

// backupErrors maps the refusals of the backup to status and code.
var backupErrors = map[backup.Code]struct {
	status int
	code   string
}{
	backup.CodeInvalid:     {http.StatusBadRequest, codeValidation},
	backup.CodeConflict:    {http.StatusConflict, codeConflict},
	backup.CodeUnavailable: {http.StatusConflict, codeLocationUnavailable},
}

// storageErrors maps the storage errors to status, code and default message.
var storageErrors = []struct {
	err    error
	status int
	code   string
	key    i18n.Key
}{
	{storage.ErrNotFound, http.StatusNotFound, codeNotFound, i18n.ErrNotFound},
	{storage.ErrConflict, http.StatusConflict, codeConflict, i18n.ErrConflict},
	{storage.ErrInvalid, http.StatusBadRequest, codeValidation, i18n.ErrValidation},
	{storage.ErrPortInUse, http.StatusConflict, codePortInUse, i18n.ErrPortInUse},
	{storage.ErrPortRangeExhausted, http.StatusConflict, codeRangeExhausted, i18n.ErrPortRangeExhausted},
	{storage.ErrLastAdminKey, http.StatusConflict, codeLastAdmin, i18n.ErrLastAdminKey},
}

func toAPIError(err error) *apiError {
	var known *apiError
	if errors.As(err, &known) {
		return known
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return fail(http.StatusRequestEntityTooLarge, codeTooLarge, i18n.ErrTooLarge)
	}
	var refused *library.Error
	if errors.As(err, &refused) {
		if m, ok := libraryErrors[refused.Code]; ok {
			result := fail(m.status, m.code, refused.Key, refused.Args...)
			if refused.MediaID != uuid.Nil {
				result.details = map[string]any{"media_id": refused.MediaID}
			}
			return result
		}
	}
	var kept *backup.Error
	if errors.As(err, &kept) {
		if m, ok := backupErrors[kept.Code]; ok {
			return fail(m.status, m.code, kept.Key, kept.Args...)
		}
	}
	for _, m := range storageErrors {
		if !errors.Is(err, m.err) {
			continue
		}
		result := fail(m.status, m.code, m.key)
		var detailed *i18n.Error
		if errors.As(err, &detailed) {
			result.key, result.args = detailed.Key, detailed.Args
			result.details = detailed.Details
		}
		return result
	}
	var httpErr *echo.HTTPError
	if errors.As(err, &httpErr) {
		switch httpErr.Code {
		case http.StatusNotFound:
			return fail(httpErr.Code, codeNotFound, i18n.ErrNotFound)
		case http.StatusMethodNotAllowed:
			return fail(httpErr.Code, codeNotAllowed, i18n.ErrMethodNotAllowed)
		case http.StatusBadRequest:
			return badRequest(i18n.ErrValidation)
		}
	}
	return fail(http.StatusInternalServerError, codeInternal, i18n.ErrInternal)
}

// validationError names the field and rule that failed.
func validationError(err error) *apiError {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return fail(http.StatusRequestEntityTooLarge, codeTooLarge, i18n.ErrTooLarge)
	}
	field, rule, reason := "", "", ""
	var schemaErr *openapi3.SchemaError
	if errors.As(err, &schemaErr) {
		field = strings.Join(schemaErr.JSONPointer(), ".")
		rule, reason = schemaErr.SchemaField, schemaErr.Reason
	}
	var requestErr *openapi3filter.RequestError
	if errors.As(err, &requestErr) {
		if requestErr.Parameter != nil {
			field = requestErr.Parameter.Name
		}
		if reason == "" {
			reason = requestErr.Reason
		}
	}
	result := badRequest(i18n.ErrValidation)
	if field != "" && rule != "" {
		result = badRequest(i18n.ErrValidationField, field, rule)
	}
	result.details = map[string]any{}
	for name, value := range map[string]string{"field": field, "rule": rule, "reason": reason} {
		if value != "" {
			result.details[name] = value
		}
	}
	return result
}

// handleError writes every error in the same format.
func (s *Server) handleError(err error, c echo.Context) {
	if c.Response().Committed {
		return
	}
	e := toAPIError(err)
	if e.status == http.StatusInternalServerError {
		s.log.Error(s.lang.T(i18n.LogRequestFailed), "method", c.Request().Method, "route", c.Path(), "error", err)
	}
	var body Error
	body.Error.Code = e.code
	body.Error.Message = s.lang.T(e.key, e.args...)
	if len(e.details) > 0 {
		body.Error.Details = &e.details
	}
	if writeErr := c.JSON(e.status, body); writeErr != nil {
		s.log.Debug(s.lang.T(i18n.LogRequestFailed), "error", writeErr)
	}
}
