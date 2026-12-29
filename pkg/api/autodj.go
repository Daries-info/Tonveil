package api

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// streamExists answers 404 for unknown streams.
func (s *Server) streamExists(c echo.Context, id uuid.UUID) error {
	_, err := s.store.GetStream(c.Request().Context(), id)
	return err
}

// recordAction writes the change log entry of an action that already happened.
func (s *Server) recordAction(c echo.Context, action string, streamID uuid.UUID) error {
	ctx, cancel := committing(c)
	defer cancel()
	return s.store.InTx(ctx, func(q storage.Queries) error {
		return audit(ctx, q, c, action, "stream", streamID.String(), nil)
	})
}

func (s *Server) SkipTrack(c echo.Context, streamID StreamId) error {
	if err := s.streamExists(c, streamID); err != nil {
		return err
	}
	if !s.runtime.Skip(streamID) {
		return fail(http.StatusConflict, codeNotPlaying, i18n.ErrNotPlaying)
	}
	if err := s.recordAction(c, "autodj.skip", streamID); err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) PutDjOnAir(c echo.Context, streamID StreamId) error {
	if err := s.streamExists(c, streamID); err != nil {
		return err
	}
	if !s.runtime.OnAir(streamID) {
		return fail(http.StatusConflict, codeNotWaiting, i18n.ErrNotWaiting)
	}
	if err := s.recordAction(c, "dj.on_air", streamID); err != nil {
		return err
	}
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
