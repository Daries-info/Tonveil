package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"github.com/oapi-codegen/nullable"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// defaultBlock keeps a disconnected DJ from reconnecting at once.
const defaultBlock = 60 * time.Second

func (s *Server) toStreamStatus(st storage.Stream) StreamStatus {
	status := s.runtime.Status(st)
	result := StreamStatus{
		Running:         status.Running,
		Enabled:         st.Enabled,
		Program:         StreamStatusProgram(status.Program),
		Title:           status.Title,
		Listeners:       status.Listeners,
		RestartRequired: s.runtime.RestartRequired(st),
	}
	if len(status.Variants) > 0 {
		variants := make([]struct {
			Bitrate   int    `json:"bitrate"`
			Format    string `json:"format"`
			Listeners int    `json:"listeners"`
		}, len(status.Variants))
		for i, v := range status.Variants {
			variants[i].Format, variants[i].Bitrate, variants[i].Listeners = v.Variant.Format, v.Variant.Kbit, v.Listeners
		}
		result.Variants = &variants
	}
	result.Dj.State = StreamStatusDjState(status.DJ.State)
	if status.DJ.ID != uuid.Nil {
		id, name := status.DJ.ID, status.DJ.DisplayName
		result.Dj.Id, result.Dj.DisplayName = &id, &name
	}
	if !status.DJ.GraceUntil.IsZero() {
		until := status.DJ.GraceUntil.UTC()
		result.Dj.GraceUntil = &until
	}
	if !status.DJ.OnAirAt.IsZero() {
		at := status.DJ.OnAirAt.UTC()
		result.Dj.OnAirAt = &at
	}
	if t := status.Track; t != nil {
		position := t.Position.Milliseconds()
		result.Track = toTrack(t.TrackInfo)
		result.Track.PositionMs = &position
	}
	if status.Next != nil {
		result.Next = toTrack(*status.Next)
	}
	if status.LastError != "" {
		result.LastError, result.LastErrorCode = &status.LastError, &status.LastErrorCode
	}
	if status.LastErrorDetails != nil {
		result.LastErrorDetails = &status.LastErrorDetails
	}
	return result
}

// optionalID turns the nil UUID into null.
func optionalID(id uuid.UUID) nullable.Nullable[uuid.UUID] {
	if id == uuid.Nil {
		return nullable.NewNullNullable[uuid.UUID]()
	}
	return nullable.NewNullableWithValue(id)
}

func toTrack(t stream.TrackInfo) *Track {
	return &Track{
		PlaybackId: t.PlaybackID, MediaId: t.MediaID, Artist: t.Artist, Title: t.Title, DurationMs: t.Duration.Milliseconds(),
		MediaType: MediaType(t.MediaType),
		Source:    TrackSource(t.Source), ScheduleId: optionalID(t.ScheduleID), InsertId: optionalID(t.InsertID),
	}
}

// committing is the context for writes that must not stop half way because the
// client went away: the streams were already changed.
func committing(c echo.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(c.Request().Context()), 10*time.Second)
}

// persistEnabled records whether the stream is meant to run, with its audit
// entry. It does nothing if that is already so.
func (s *Server) persistEnabled(c echo.Context, id uuid.UUID, enabled bool, action string) func() error {
	return func() error {
		ctx, cancel := committing(c)
		defer cancel()
		return s.store.InTx(ctx, func(q storage.Queries) error {
			old, err := q.LockStream(ctx, id)
			if err != nil {
				return err
			}
			if old.Enabled != enabled {
				if err := q.SetStreamEnabled(ctx, id, enabled); err != nil {
					return err
				}
			} else if action != "stream.restart" {
				return nil
			}
			return audit(ctx, q, c, action, "stream", id.String(), nil)
		})
	}
}

// answerStatus reads the stream again, so the answer shows the stored state.
func (s *Server) answerStatus(ctx context.Context, c echo.Context, id uuid.UUID) error {
	st, err := s.store.GetStream(ctx, id)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, s.toStreamStatus(st))
}

func (s *Server) GetStreamStatus(c echo.Context, streamID StreamId) error {
	return s.answerStatus(c.Request().Context(), c, streamID)
}

func (s *Server) StartStream(c echo.Context, streamID StreamId) error {
	ctx := c.Request().Context()
	st, err := s.store.GetStream(ctx, streamID)
	if err != nil {
		return err
	}
	if err := s.runtime.Start(ctx, st, s.persistEnabled(c, streamID, true, "stream.start")); err != nil {
		return err
	}
	// The configuration may have changed while the stream was starting.
	s.runtime.Reconcile(ctx, streamID)
	return s.answerStatus(ctx, c, streamID)
}

func (s *Server) StopStream(c echo.Context, streamID StreamId) error {
	ctx := c.Request().Context()
	if _, err := s.store.GetStream(ctx, streamID); err != nil {
		return err
	}
	if err := s.runtime.Stop(streamID, s.persistEnabled(c, streamID, false, "stream.stop")); err != nil {
		return err
	}
	return s.answerStatus(ctx, c, streamID)
}

func (s *Server) RestartStream(c echo.Context, streamID StreamId) error {
	ctx := c.Request().Context()
	st, err := s.store.GetStream(ctx, streamID)
	if err != nil {
		return err
	}
	if err := s.runtime.Restart(ctx, st, s.persistEnabled(c, streamID, true, "stream.restart")); err != nil {
		return err
	}
	s.runtime.Reconcile(ctx, streamID)
	return s.answerStatus(ctx, c, streamID)
}

func (s *Server) DisconnectDj(c echo.Context, streamID StreamId) error {
	ctx := c.Request().Context()
	req, err := decodeOptional[DisconnectDjJSONRequestBody](c)
	if err != nil {
		return err
	}
	block := defaultBlock
	if req.BlockSeconds != nil {
		block = time.Duration(*req.BlockSeconds) * time.Second
	}
	if _, err := s.store.GetStream(ctx, streamID); err != nil {
		return err
	}
	if err := s.runtime.Disconnect(streamID, req.DjId, (*stream.DJState)(req.DjState), block); err != nil {
		return actionError(err, codeNoDJ, i18n.ErrNoDJ)
	}
	s.recordAction(c, "dj.disconnect", "stream", streamID.String(),
		map[string]any{"block_seconds": int(block.Seconds())})
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) ListDjBlocks(c echo.Context, streamID StreamId) error {
	ctx := c.Request().Context()
	if _, err := s.store.GetStream(ctx, streamID); err != nil {
		return err
	}
	blocks := DjBlockList{Items: []DjBlock{}}
	for _, b := range s.runtime.Blocks(streamID) {
		dj, err := s.store.GetDJ(ctx, b.DJ)
		// A deleted account cannot come back anyway.
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		blocks.Items = append(blocks.Items, DjBlock{DjId: b.DJ, DisplayName: dj.DisplayName, Until: b.Until.UTC()})
	}
	return c.JSON(http.StatusOK, blocks)
}

func (s *Server) LiftDjBlock(c echo.Context, streamID StreamId, djID DjId) error {
	if _, err := s.store.GetStream(c.Request().Context(), streamID); err != nil {
		return err
	}
	if !s.runtime.Unblock(streamID, djID) {
		return fail(http.StatusNotFound, codeNotFound, i18n.ErrNotFound)
	}
	s.recordAction(c, "dj.unblock", "stream", streamID.String(), map[string]any{"dj_id": djID})
	return c.NoContent(http.StatusNoContent)
}
