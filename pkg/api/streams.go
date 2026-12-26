package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

func (s *Server) toStream(st storage.Stream) Stream {
	return Stream{
		Id:               st.ID,
		Name:             st.Name,
		Description:      st.Description,
		Timezone:         st.Timezone,
		DjPort:           st.DJPort,
		ListenerPort:     st.ListenerPort,
		GraceSeconds:     st.GraceSeconds,
		MaxWaitSeconds:   nullableOf(st.MaxWaitSeconds),
		CrossfadeMs:      st.CrossfadeMS,
		DjBufferMs:       st.DJBufferMS,
		DefaultBitrate:   st.DefaultBitrate,
		ListenerFormats:  st.ListenerFormats,
		ListenerBitrates: st.ListenerBitrates,
		OpusTitles:       st.OpusTitles,
		AutodjEnabled:    st.AutoDJEnabled,
		BasePlaylistId:   nullableOf(st.BasePlaylistID),
		RestartRequired:  s.runtime.RestartRequired(st),
		CreatedAt:        st.CreatedAt.UTC(),
		UpdatedAt:        st.UpdatedAt.UTC(),
	}
}

// listOf turns an optional list of the API into one for the database; nil if
// it was not given.
func listOf[T, U any](values *[]T, convert func(T) U) []U {
	if values == nil {
		return nil
	}
	result := make([]U, 0, len(*values))
	for _, v := range *values {
		result = append(result, convert(v))
	}
	return result
}

func checkTimezone(name string) error {
	if _, err := time.LoadLocation(name); err != nil || name == "" || name == "Local" {
		return badRequest(i18n.ErrTimezone, name)
	}
	return nil
}

// checkBase refuses a base playlist the stream may not use. Unknown and
// foreign playlists get the same answer.
func checkBase(ctx context.Context, q storage.Queries, stream uuid.UUID, playlist *uuid.UUID) error {
	if playlist == nil {
		return nil
	}
	p, err := q.LockPlaylist(ctx, *playlist)
	if errors.Is(err, storage.ErrNotFound) || (err == nil && p.StreamID != nil && *p.StreamID != stream) {
		return fail(http.StatusConflict, codeConflict, i18n.ErrPlaylistForStream)
	}
	return err
}

// portRequest reads the current port range inside the transaction. Ports the
// running stream self already holds count as free.
func (s *Server) portRequest(ctx context.Context, q storage.Queries, self uuid.UUID) (storage.PortRequest, error) {
	settings, err := q.GetSettings(ctx)
	if err != nil {
		return storage.PortRequest{}, err
	}
	return storage.PortRequest{
		RangeMin: settings.PortRangeMin,
		RangeMax: settings.PortRangeMax,
		Reserved: []int{s.cfg.APIPort, s.cfg.DBPort},
		Free: func(port int) bool {
			return s.runtime.HoldsPort(self, port) || s.portFree(port)
		},
	}, nil
}

func (s *Server) publishStream(eventType string, id uuid.UUID, data map[string]any) {
	s.hub.Publish(utils.Event{Type: eventType, StreamID: &id, Data: data})
}

func (s *Server) ListStreams(c echo.Context) error {
	streams, err := s.store.ListStreams(c.Request().Context(), identityOf(c).VisibleStreams())
	if err != nil {
		return err
	}
	items := make([]Stream, 0, len(streams))
	for _, st := range streams {
		items = append(items, s.toStream(st))
	}
	return c.JSON(http.StatusOK, map[string]any{"items": items})
}

func (s *Server) GetStream(c echo.Context, streamID StreamId) error {
	st, err := s.store.GetStream(c.Request().Context(), streamID)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, s.toStream(st))
}

func (s *Server) CreateStream(c echo.Context) error {
	req, err := decode[StreamCreate](c)
	if err != nil {
		return err
	}
	name, err := notBlank(req.Name)
	if err != nil {
		return err
	}
	st := storage.Stream{
		Name:           name,
		Description:    valueOr(req.Description, ""),
		Timezone:       valueOr(req.Timezone, "UTC"),
		GraceSeconds:   valueOr(req.GraceSeconds, 60),
		DJBufferMS:     valueOr(req.DjBufferMs, 2000),
		DefaultBitrate: 128,
		AutoDJEnabled:  valueOr(req.AutodjEnabled, false),
		CrossfadeMS:    valueOr(req.CrossfadeMs, 0),
		BasePlaylistID: pointerOf(req.BasePlaylistId),
	}
	if req.DefaultBitrate != nil {
		st.DefaultBitrate = int(*req.DefaultBitrate)
	}
	st.MaxWaitSeconds = pointerOf(req.MaxWaitSeconds)
	st.ListenerFormats = listOf(req.ListenerFormats, func(f StreamCreateListenerFormats) string { return string(f) })
	st.ListenerBitrates = listOf(req.ListenerBitrates, func(b StreamCreateListenerBitrates) int { return int(b) })
	st.OpusTitles = valueOr(req.OpusTitles, false)
	if err := checkTimezone(st.Timezone); err != nil {
		return err
	}

	ctx := c.Request().Context()
	var created storage.Stream
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		ports, err := s.portRequest(ctx, q, uuid.Nil)
		if err != nil {
			return err
		}
		ports.DJ, ports.Listener = valueOr(req.DjPort, 0), valueOr(req.ListenerPort, 0)
		// A new stream owns no playlists yet, so only shared ones pass.
		if err := checkBase(ctx, q, uuid.Nil, st.BasePlaylistID); err != nil {
			return err
		}
		if created, err = q.CreateStream(ctx, st, ports); err != nil {
			return err
		}
		return audit(ctx, q, c, "stream.create", "stream", created.ID.String(), map[string]any{"after": created})
	})
	if err != nil {
		return err
	}
	s.publishStream("stream.created", created.ID, map[string]any{"name": created.Name})
	return c.JSON(http.StatusCreated, s.toStream(created))
}

func (s *Server) UpdateStream(c echo.Context, streamID StreamId) error {
	req, err := decode[StreamUpdate](c)
	if err != nil {
		return err
	}
	if req.Name != nil {
		name, err := notBlank(*req.Name)
		if err != nil {
			return err
		}
		req.Name = &name
	}
	if req.Timezone != nil {
		if err := checkTimezone(*req.Timezone); err != nil {
			return err
		}
	}

	ctx := c.Request().Context()
	var updated storage.Stream
	var changes map[string]any
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		old, err := q.LockStream(ctx, streamID)
		if err != nil {
			return err
		}
		next := old
		next.Name = valueOr(req.Name, old.Name)
		next.Description = valueOr(req.Description, old.Description)
		next.Timezone = valueOr(req.Timezone, old.Timezone)
		next.DJPort = valueOr(req.DjPort, old.DJPort)
		next.ListenerPort = valueOr(req.ListenerPort, old.ListenerPort)
		next.GraceSeconds = valueOr(req.GraceSeconds, old.GraceSeconds)
		next.DJBufferMS = valueOr(req.DjBufferMs, old.DJBufferMS)
		if req.DefaultBitrate != nil {
			next.DefaultBitrate = int(*req.DefaultBitrate)
		}
		if req.MaxWaitSeconds.IsSpecified() {
			next.MaxWaitSeconds = pointerOf(req.MaxWaitSeconds)
		}
		if req.ListenerFormats != nil {
			next.ListenerFormats = listOf(req.ListenerFormats, func(f StreamUpdateListenerFormats) string { return string(f) })
		}
		if req.ListenerBitrates != nil {
			next.ListenerBitrates = listOf(req.ListenerBitrates, func(b StreamUpdateListenerBitrates) int { return int(b) })
		}
		next.OpusTitles = valueOr(req.OpusTitles, old.OpusTitles)
		next.AutoDJEnabled = valueOr(req.AutodjEnabled, old.AutoDJEnabled)
		next.CrossfadeMS = valueOr(req.CrossfadeMs, old.CrossfadeMS)
		if req.BasePlaylistId.IsSpecified() {
			next.BasePlaylistID = pointerOf(req.BasePlaylistId)
			if err := checkBase(ctx, q, streamID, next.BasePlaylistID); err != nil {
				return err
			}
		}
		ports, err := s.portRequest(ctx, q, streamID)
		if err != nil {
			return err
		}
		if updated, err = q.UpdateStream(ctx, old, next, ports); err != nil {
			return err
		}
		if changes = diff(old, updated); len(changes) == 0 {
			return nil
		}
		return audit(ctx, q, c, "stream.update", "stream", streamID.String(), changes)
	})
	if err != nil {
		return err
	}
	if len(changes) > 0 {
		s.runtime.Reconcile(ctx, streamID)
		s.changed()
		s.publishStream("stream.updated", streamID, map[string]any{"name": updated.Name})
	}
	return c.JSON(http.StatusOK, s.toStream(updated))
}

func (s *Server) DeleteStream(c echo.Context, streamID StreamId) error {
	ctx := c.Request().Context()
	var old storage.Stream
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		var err error
		if old, err = q.LockStream(ctx, streamID); err != nil {
			return err
		}
		if err := q.DeleteStream(ctx, streamID); err != nil {
			return err
		}
		return audit(ctx, q, c, "stream.delete", "stream", streamID.String(), map[string]any{"before": old})
	})
	if err != nil {
		return err
	}
	s.runtime.Reconcile(ctx, streamID)
	s.publishStream("stream.deleted", streamID, map[string]any{"name": old.Name})
	return c.NoContent(http.StatusNoContent)
}
