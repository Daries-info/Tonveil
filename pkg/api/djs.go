package api

import (
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/Daries-info/Tonveil/pkg/api/auth"
	"github.com/Daries-info/Tonveil/pkg/storage"
)

// toDJ hides streams the key may not see.
func toDJ(d storage.DJ, id auth.Identity) Dj {
	streams := []uuid.UUID{}
	for _, streamID := range d.StreamIDs {
		if id.CanSee(streamID) {
			streams = append(streams, streamID)
		}
	}
	return Dj{
		Id:          d.ID,
		Username:    d.Username,
		DisplayName: d.DisplayName,
		Enabled:     d.Enabled,
		StreamIds:   streams,
		CreatedAt:   d.CreatedAt.UTC(),
		UpdatedAt:   d.UpdatedAt.UTC(),
	}
}

func djList(djs []storage.DJ, id auth.Identity) DjList {
	list := DjList{Items: make([]Dj, 0, len(djs))}
	for _, d := range djs {
		list.Items = append(list.Items, toDJ(d, id))
	}
	return list
}

func (s *Server) ListDjs(c echo.Context) error {
	djs, err := s.store.ListDJs(c.Request().Context(), nil)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, djList(djs, identityOf(c)))
}

func (s *Server) ListStreamDjs(c echo.Context, streamID StreamId) error {
	ctx := c.Request().Context()
	if _, err := s.store.GetStream(ctx, streamID); err != nil {
		return err
	}
	djs, err := s.store.ListDJs(ctx, &streamID)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, djList(djs, identityOf(c)))
}

func (s *Server) GetDj(c echo.Context, djID DjId) error {
	d, err := s.store.GetDJ(c.Request().Context(), djID)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, toDJ(d, identityOf(c)))
}

func (s *Server) CreateDj(c echo.Context) error {
	req, err := decode[DjCreate](c)
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		return err
	}
	ctx := c.Request().Context()
	var created storage.DJ
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		var err error
		created, err = q.CreateDJ(ctx, storage.DJ{
			Username:     req.Username,
			DisplayName:  valueOr(req.DisplayName, ""),
			PasswordHash: hash,
			Enabled:      valueOr(req.Enabled, true),
		})
		if err != nil {
			return err
		}
		return audit(ctx, q, c, "dj.create", "dj", created.ID.String(), map[string]any{"after": created})
	})
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, toDJ(created, identityOf(c)))
}

func (s *Server) UpdateDj(c echo.Context, djID DjId) error {
	req, err := decode[DjUpdate](c)
	if err != nil {
		return err
	}
	// Hashing is slow on purpose, so it happens before the transaction.
	var hash string
	if req.Password != nil {
		if hash, err = auth.HashPassword(*req.Password); err != nil {
			return err
		}
	}
	ctx := c.Request().Context()
	var updated storage.DJ
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		old, err := q.LockDJ(ctx, djID)
		if err != nil {
			return err
		}
		next := old
		next.Username = valueOr(req.Username, old.Username)
		next.DisplayName = valueOr(req.DisplayName, old.DisplayName)
		next.Enabled = valueOr(req.Enabled, old.Enabled)
		if hash != "" {
			next.PasswordHash = hash
		}
		if updated, err = q.UpdateDJ(ctx, next); err != nil {
			return err
		}
		changes := diff(old, updated)
		if hash != "" {
			changes["password"] = "***"
		}
		if len(changes) == 0 {
			return nil
		}
		return audit(ctx, q, c, "dj.update", "dj", djID.String(), changes)
	})
	if err != nil {
		return err
	}
	s.runtime.ReconcileDJs(ctx)
	return c.JSON(http.StatusOK, toDJ(updated, identityOf(c)))
}

func (s *Server) DeleteDj(c echo.Context, djID DjId) error {
	ctx := c.Request().Context()
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		old, err := q.LockDJ(ctx, djID)
		if err != nil {
			return err
		}
		if err := q.DeleteDJ(ctx, djID); err != nil {
			return err
		}
		return audit(ctx, q, c, "dj.delete", "dj", djID.String(), map[string]any{"before": old})
	})
	if err != nil {
		return err
	}
	s.runtime.ReconcileDJs(ctx)
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) GrantStreamDj(c echo.Context, streamID StreamId, djID DjId) error {
	ctx := c.Request().Context()
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		if _, err := q.LockStream(ctx, streamID); err != nil {
			return err
		}
		changed, err := q.GrantDJ(ctx, streamID, djID)
		if err != nil || !changed {
			return err
		}
		return audit(ctx, q, c, "dj.grant", "dj", djID.String(), map[string]any{"stream_id": streamID})
	})
	if err != nil {
		return err
	}
	s.runtime.ReconcileDJs(ctx)
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) RevokeStreamDj(c echo.Context, streamID StreamId, djID DjId) error {
	ctx := c.Request().Context()
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		if err := q.RevokeDJ(ctx, streamID, djID); err != nil {
			return err
		}
		return audit(ctx, q, c, "dj.revoke", "dj", djID.String(), map[string]any{"stream_id": streamID})
	})
	if err != nil {
		return err
	}
	s.runtime.ReconcileDJs(ctx)
	return c.NoContent(http.StatusNoContent)
}
