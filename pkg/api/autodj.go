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

// queueChanged tells the AutoDJ and the clients.
func (s *Server) queueChanged(streamID uuid.UUID) {
	s.changed()
	s.publishStream("autodj.queue", streamID, map[string]any{})
}

func (s *Server) ListQueue(c echo.Context, streamID StreamId) error {
	ctx := c.Request().Context()
	if err := s.streamExists(c, streamID); err != nil {
		return err
	}
	queue, err := s.store.Queue(ctx, streamID)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(queue))
	for i, entry := range queue {
		ids[i] = entry.MediaID
	}
	media, err := s.store.MediaByIDs(ctx, ids)
	if err != nil {
		return err
	}
	items := make([]QueueEntry, 0, len(queue))
	for _, entry := range queue {
		if m, ok := media[entry.MediaID]; ok {
			items = append(items, QueueEntry{Id: entry.ID, Media: toMedia(m)})
		}
	}
	return c.JSON(http.StatusOK, map[string]any{"items": items})
}

func (s *Server) AddToQueue(c echo.Context, streamID StreamId) error {
	req, err := decode[QueueAdd](c)
	if err != nil {
		return err
	}
	ctx := c.Request().Context()
	var entry QueueEntry
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		if _, err := q.LockStream(ctx, streamID); err != nil {
			return err
		}
		media, err := usableMedia(ctx, q, []uuid.UUID{req.MediaId})
		if err != nil {
			return err
		}
		m := media[req.MediaId]
		if m.State != storage.StateReady {
			return fail(http.StatusConflict, codeConflict, i18n.ErrMediaNotPlayable)
		}
		next := valueOr(req.Next, false)
		id, err := q.Enqueue(ctx, streamID, req.MediaId, next)
		if err != nil {
			return err
		}
		entry = QueueEntry{Id: id, Media: toMedia(m)}
		return audit(ctx, q, c, "autodj.queue_add", "stream", streamID.String(),
			map[string]any{"media_id": req.MediaId, "next": next})
	})
	if err != nil {
		return err
	}
	s.queueChanged(streamID)
	return c.JSON(http.StatusCreated, entry)
}

func (s *Server) RemoveFromQueue(c echo.Context, streamID StreamId, entryID EntryId) error {
	ctx := c.Request().Context()
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		if err := q.Dequeue(ctx, streamID, entryID); err != nil {
			return err
		}
		return audit(ctx, q, c, "autodj.queue_remove", "stream", streamID.String(),
			map[string]any{"entry_id": entryID})
	})
	if err != nil {
		return err
	}
	s.queueChanged(streamID)
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) GetHistory(c echo.Context, streamID StreamId, params GetHistoryParams) error {
	if err := s.streamExists(c, streamID); err != nil {
		return err
	}
	// Without a given end, a title that starts right now is included too.
	to := valueOr(params.To, time.Now().Add(time.Second))
	from := valueOr(params.From, to.Add(-24*time.Hour))
	entries, err := s.store.History(c.Request().Context(), streamID, from, to, valueOr(params.Limit, 500))
	if err != nil {
		return err
	}
	items := make([]HistoryEntry, 0, len(entries))
	for _, e := range entries {
		items = append(items, HistoryEntry{
			Id:        e.ID,
			MediaId:   nullableOf(e.MediaID),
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
