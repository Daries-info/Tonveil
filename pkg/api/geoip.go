package api

import (
	"context"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/Daries-info/Tonveil/pkg/geoip"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

func (s *Server) geoipState(ctx context.Context) (Geoip, error) {
	g, found, err := s.store.GetGeoip(ctx)
	if err != nil {
		return Geoip{}, err
	}
	state := Geoip{Configured: found, Attribution: geoip.Attribution}
	if !found {
		return state, nil
	}
	state.AccountId = &g.AccountID
	state.DatabaseBuiltAt = utcOf(g.BuiltAt)
	state.DownloadedAt = utcOf(g.DownloadedAt)
	state.CheckedAt = utcOf(g.CheckedAt)
	if g.LastError != "" {
		state.LastError = &g.LastError
	}
	return state, nil
}

func utcOf(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func (s *Server) GetGeoip(c echo.Context) error {
	state, err := s.geoipState(c.Request().Context())
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, state)
}

// SetGeoip stores the account. The license key goes neither into an answer nor
// into the audit log.
func (s *Server) SetGeoip(c echo.Context) error {
	req, err := decode[GeoipSet](c)
	if err != nil {
		return err
	}
	ctx := c.Request().Context()
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		if err := q.SetGeoipAccount(ctx, req.AccountId, req.LicenseKey); err != nil {
			return err
		}
		return audit(ctx, q, c, "geoip.update", "geoip", "", map[string]any{"account_id": req.AccountId})
	})
	if err != nil {
		return err
	}
	s.geoip.Trigger()
	state, err := s.geoipState(ctx)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, state)
}

func (s *Server) DeleteGeoip(c echo.Context) error {
	ctx := c.Request().Context()
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		if err := q.DeleteGeoip(ctx); err != nil {
			return err
		}
		return audit(ctx, q, c, "geoip.delete", "geoip", "", map[string]any{})
	})
	if err != nil {
		return err
	}
	s.geoip.Clear()
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) UpdateGeoip(c echo.Context) error {
	_, found, err := s.store.GetGeoip(c.Request().Context())
	if err != nil {
		return err
	}
	if !found {
		return fail(http.StatusConflict, codeConflict, i18n.GeoipNotConfigured)
	}
	if !s.geoip.Request() {
		return fail(http.StatusTooManyRequests, codeRateLimited, i18n.GeoipThrottled)
	}
	return c.NoContent(http.StatusAccepted)
}
