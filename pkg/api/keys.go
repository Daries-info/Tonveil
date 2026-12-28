package api

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/Daries-info/Tonveil/pkg/api/auth"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

func toAPIKey(k storage.APIKey) ApiKey {
	ids := k.StreamIDs
	if ids == nil {
		ids = []uuid.UUID{}
	}
	return ApiKey{
		Id:         k.ID,
		Name:       k.Name,
		Role:       Role(k.Role),
		Prefix:     k.Prefix,
		AllStreams: k.AllStreams,
		StreamIds:  ids,
		ExpiresAt:  nullableOf(utc(k.ExpiresAt)),
		RevokedAt:  nullableOf(utc(k.RevokedAt)),
		LastUsedAt: nullableOf(utc(k.LastUsedAt)),
		CreatedAt:  k.CreatedAt.UTC(),
	}
}

func (s *Server) ListKeys(c echo.Context) error {
	keys, err := s.store.ListKeys(c.Request().Context())
	if err != nil {
		return err
	}
	items := make([]ApiKey, 0, len(keys))
	for _, k := range keys {
		items = append(items, toAPIKey(k))
	}
	return c.JSON(http.StatusOK, map[string]any{"items": items})
}

func (s *Server) GetKey(c echo.Context, keyID KeyId) error {
	k, err := s.store.GetKey(c.Request().Context(), keyID)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, toAPIKey(k))
}

func (s *Server) CreateKey(c echo.Context) error {
	req, err := decode[ApiKeyCreate](c)
	if err != nil {
		return err
	}
	name, err := notBlank("name", req.Name)
	if err != nil {
		return err
	}
	// A given list restricts the key, even when it is empty.
	restricted := req.StreamIds != nil
	streamIDs := valueOr(req.StreamIds, nil)
	allStreams := valueOr(req.AllStreams, !restricted)
	if allStreams && restricted {
		return badRequest(i18n.ErrAllStreamsConflict)
	}
	if string(req.Role) == storage.RoleAdmin && !allStreams {
		return badRequest(i18n.ErrAdminRestricted)
	}
	var expires *time.Time
	if req.ExpiresAt.IsSpecified() && !req.ExpiresAt.IsNull() {
		t, err := req.ExpiresAt.Get()
		if err != nil {
			return badRequest(i18n.ErrValidation)
		}
		if !t.After(time.Now()) {
			return badRequest(i18n.ErrExpiryPast)
		}
		expires = &t
	}
	secret, prefix, hash, err := auth.NewKey()
	if err != nil {
		return err
	}

	ctx := c.Request().Context()
	var created storage.APIKey
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		var err error
		created, err = q.InsertKey(ctx, storage.APIKey{
			Name:       name,
			Role:       string(req.Role),
			Prefix:     prefix,
			AllStreams: allStreams,
			StreamIDs:  streamIDs,
			ExpiresAt:  expires,
		}, hash)
		if err != nil {
			return err
		}
		return audit(ctx, q, c, "key.create", "key", created.ID.String(), map[string]any{"after": created})
	})
	if err != nil {
		return err
	}
	if created.Role == storage.RoleAdmin {
		// The admin key from .env is no longer valid from here on.
		s.hub.Drop(uuid.Nil)
	}
	k := toAPIKey(created)
	return c.JSON(http.StatusCreated, ApiKeyCreated{
		Id: k.Id, Name: k.Name, Role: k.Role, Prefix: k.Prefix,
		AllStreams: k.AllStreams, StreamIds: k.StreamIds,
		ExpiresAt: k.ExpiresAt, RevokedAt: k.RevokedAt, LastUsedAt: k.LastUsedAt,
		CreatedAt: k.CreatedAt, Secret: secret,
	})
}

func (s *Server) RevokeKey(c echo.Context, keyID KeyId) error {
	ctx := c.Request().Context()
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		revoked, err := q.RevokeKey(ctx, keyID)
		if err != nil {
			return err
		}
		return audit(ctx, q, c, "key.revoke", "key", keyID.String(), map[string]any{"before": revoked})
	})
	if err != nil {
		return err
	}
	s.hub.Drop(keyID)
	return c.NoContent(http.StatusNoContent)
}
