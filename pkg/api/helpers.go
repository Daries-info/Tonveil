package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"github.com/oapi-codegen/nullable"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// decode reads the validated JSON body.
func decode[T any](c echo.Context) (T, error) {
	var v T
	if err := json.NewDecoder(c.Request().Body).Decode(&v); err != nil {
		return v, badRequest(i18n.ErrValidation)
	}
	return v, nil
}

// decodeOptional is decode for a body that may be left out.
func decodeOptional[T any](c echo.Context) (T, error) {
	var v T
	if err := json.NewDecoder(c.Request().Body).Decode(&v); err != nil && !errors.Is(err, io.EOF) {
		return v, badRequest(i18n.ErrValidation)
	}
	return v, nil
}

// notBlank trims a name and rejects empty ones.
func notBlank(field, v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", invalidField(field, "blank", i18n.ErrBlankName)
	}
	return v, nil
}

// trimOptional is notBlank for a name that may be absent; it trims in place.
func trimOptional(field string, p *string) error {
	if p == nil {
		return nil
	}
	v, err := notBlank(field, *p)
	if err != nil {
		return err
	}
	*p = v
	return nil
}

func valueOr[T any](p *T, fallback T) T {
	if p == nil {
		return fallback
	}
	return *p
}

func nullableOf[T any](p *T) nullable.Nullable[T] {
	if p == nil {
		return nullable.NewNullNullable[T]()
	}
	return nullable.NewNullableWithValue(*p)
}

// pointerOf turns "absent" and "null" into nil.
func pointerOf[T any](n nullable.Nullable[T]) *T {
	if !n.IsSpecified() || n.IsNull() {
		return nil
	}
	v := n.MustGet()
	return &v
}

func utc(p *time.Time) *time.Time {
	if p == nil {
		return nil
	}
	t := p.UTC()
	return &t
}

// audit writes a change log entry inside the transaction of the change.
func audit(ctx context.Context, q storage.Queries, c echo.Context, action, resourceType, resourceID string, changes map[string]any) error {
	id := identityOf(c)
	var actor *uuid.UUID
	if id.KeyID != uuid.Nil {
		actor = &id.KeyID
	}
	return q.AddAudit(ctx, storage.AuditEntry{
		ActorKeyID:   actor,
		ActorName:    id.Name,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Changes:      changes,
	})
}

// diff lists the changed fields as [old, new]. Fields tagged json:"-" are
// never included.
func diff(before, after any) map[string]any {
	old, current := fields(before), fields(after)
	changes := map[string]any{}
	for name, value := range current {
		if !reflect.DeepEqual(old[name], value) {
			changes[name] = []any{old[name], value}
		}
	}
	return changes
}

// convert copies between types that share their JSON form.
func convert(from, to any) error {
	data, err := json.Marshal(from)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, to)
}

func fields(v any) map[string]any {
	out := map[string]any{}
	data, err := json.Marshal(v)
	if err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}
