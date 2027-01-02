package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// streamExists answers 404 for unknown streams.
func (s *Server) streamExists(c echo.Context, id uuid.UUID) error {
	_, err := s.store.GetStream(c.Request().Context(), id)
	return err
}

// actionError answers what a stream said to a control action: code and key tell
// that there was nothing to act on.
func actionError(err error, code string, key i18n.Key) error {
	switch {
	case errors.Is(err, stream.ErrChanged):
		return fail(http.StatusConflict, codeChanged, i18n.ErrChanged)
	case errors.Is(err, stream.ErrNothing):
		return fail(http.StatusConflict, code, key)
	}
	return err
}

// recordAction writes the change log entry of an action that already happened.
// A failure is only logged: the caller must not take the action for failed.
func (s *Server) recordAction(c echo.Context, action, resourceType, resourceID string, changes map[string]any) {
	ctx, cancel := committing(c)
	defer cancel()
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		return audit(ctx, q, c, action, resourceType, resourceID, changes)
	})
	if err != nil {
		s.log.Error(s.lang.T(i18n.LogAuditFailed), "action", action, "resource_type", resourceType,
			"resource_id", resourceID, "key", identityOf(c).Name, "changes", changes, "error", err)
	}
}

func (s *Server) SkipTrack(c echo.Context, streamID StreamId) error {
	req, err := decodeOptional[SkipTrackJSONRequestBody](c)
	if err != nil {
		return err
	}
	if err := s.streamExists(c, streamID); err != nil {
		return err
	}
	if err := s.runtime.Skip(streamID, req.PlaybackId); err != nil {
		return actionError(err, codeNotPlaying, i18n.ErrNotPlaying)
	}
	s.recordAction(c, "autodj.skip", "stream", streamID.String(), nil)
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) PutDjOnAir(c echo.Context, streamID StreamId) error {
	req, err := decodeOptional[PutDjOnAirJSONRequestBody](c)
	if err != nil {
		return err
	}
	if err := s.streamExists(c, streamID); err != nil {
		return err
	}
	if err := s.runtime.OnAir(streamID, req.DjId); err != nil {
		return actionError(err, codeNotWaiting, i18n.ErrNotWaiting)
	}
	s.recordAction(c, "dj.on_air", "stream", streamID.String(), nil)
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) GetHistory(c echo.Context, streamID StreamId, params GetHistoryParams) error {
	if err := s.streamExists(c, streamID); err != nil {
		return err
	}
	// Without a given end, a title that starts right now is included too.
	to := valueOr(params.To, time.Now().Add(time.Second))
	from := valueOr(params.From, to.Add(-24*time.Hour))
	var exclude []string
	for _, t := range valueOr(params.ExcludeMediaType, nil) {
		exclude = append(exclude, string(t))
	}
	entries, err := s.store.History(c.Request().Context(), streamID, from, to, valueOr(params.Limit, 500), exclude...)
	if err != nil {
		return err
	}
	items := make([]HistoryEntry, 0, len(entries))
	for _, e := range entries {
		items = append(items, HistoryEntry{
			Id:        e.ID,
			MediaId:   nullableOf(e.MediaID),
			MediaType: nullableOf((*HistoryEntryMediaType)(e.MediaType)),
			Source:    HistoryEntrySource(e.Source),
			Artist:    e.Artist,
			Title:     e.Title,
			DjName:    e.DJName,
			StartedAt: e.StartedAt.UTC(),
			PlayedMs:  e.PlayedMS,
		})
	}
	return c.JSON(http.StatusOK, map[string]any{"items": items})
}
