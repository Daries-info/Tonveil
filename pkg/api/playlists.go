package api

import (
	"context"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"github.com/oapi-codegen/nullable"

	"github.com/Daries-info/Tonveil/pkg/api/auth"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// playlistAccess is the only place that decides what a key may do with a
// playlist of the given stream. Shared playlists (no stream) belong to all:
// restricted keys read them but cannot change them. Playlists of foreign
// streams look as if they did not exist.
func playlistAccess(id auth.Identity, streamID *uuid.UUID, write bool) error {
	switch {
	case streamID != nil && !id.CanSee(*streamID):
		return fail(http.StatusNotFound, codeNotFound, i18n.ErrNotFound)
	case streamID == nil && write && !id.AllStreams:
		return fail(http.StatusForbidden, codeForbidden, i18n.ErrForbidden)
	}
	return nil
}

func toPlaylist(p storage.Playlist, total storage.PlaylistTotal) Playlist {
	categories := p.CategoryIDs
	if categories == nil {
		categories = []uuid.UUID{}
	}
	playlist := Playlist{
		Id:          p.ID,
		Name:        p.Name,
		StreamId:    nullableOf(p.StreamID),
		Kind:        PlaylistKind(p.Kind),
		Shuffle:     p.Shuffle,
		CategoryIds: categories,
		ItemCount:   p.ItemCount,
		IsDefault:   p.IsDefault,
		CreatedAt:   p.CreatedAt.UTC(),
		UpdatedAt:   p.UpdatedAt.UTC(),

		PlayableCount:      nullable.NewNullNullable[int](),
		PlayableDurationMs: nullable.NewNullNullable[int64](),
		PlayableState:      Updating,
	}
	if total.Computed {
		playlist.PlayableCount = nullable.NewNullableWithValue(total.Count)
		playlist.PlayableDurationMs = nullable.NewNullableWithValue(total.DurationMS)
	}
	if total.Current {
		playlist.PlayableState = Current
	}
	return playlist
}

func (s *Server) answerPlaylist(c echo.Context, status int, id uuid.UUID) error {
	ctx := c.Request().Context()
	p, err := s.store.GetPlaylist(ctx, id)
	if err != nil {
		return err
	}
	if err := playlistAccess(identityOf(c), p.StreamID, false); err != nil {
		return err
	}
	items, err := s.store.PlaylistItems(ctx, id)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(items))
	for i, item := range items {
		ids[i] = item.MediaID
	}
	media, err := s.store.MediaByIDs(ctx, ids)
	if err != nil {
		return err
	}
	totals, err := s.playlistTotals(ctx, []uuid.UUID{id})
	if err != nil {
		return err
	}
	base := toPlaylist(p, totals[id])
	detail := PlaylistDetail{
		Id: base.Id, Name: base.Name, StreamId: base.StreamId, Kind: base.Kind, Shuffle: base.Shuffle,
		CategoryIds: base.CategoryIds, ItemCount: base.ItemCount, IsDefault: base.IsDefault, CreatedAt: base.CreatedAt, UpdatedAt: base.UpdatedAt,
		PlayableCount: base.PlayableCount, PlayableDurationMs: base.PlayableDurationMs, PlayableState: base.PlayableState,
		Items: make([]PlaylistEntry, 0, len(items)),
	}
	for _, item := range items {
		if m, ok := media[item.MediaID]; ok {
			detail.Items = append(detail.Items, PlaylistEntry{Id: item.ID, Media: toMedia(m)})
		}
	}
	return c.JSON(status, detail)
}

func (s *Server) ListPlaylists(c echo.Context, params ListPlaylistsParams) error {
	id := identityOf(c)
	if params.StreamId != nil && !id.CanSee(*params.StreamId) {
		return fail(http.StatusNotFound, codeNotFound, i18n.ErrNotFound)
	}
	playlists, err := s.store.ListPlaylists(c.Request().Context(), id.VisibleStreams(), params.StreamId)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(playlists))
	for i, p := range playlists {
		ids[i] = p.ID
	}
	totals, err := s.playlistTotals(c.Request().Context(), ids)
	if err != nil {
		return err
	}
	items := make([]Playlist, 0, len(playlists))
	for _, p := range playlists {
		items = append(items, toPlaylist(p, totals[p.ID]))
	}
	return c.JSON(http.StatusOK, map[string]any{"items": items})
}

func (s *Server) GetPlaylist(c echo.Context, playlistID PlaylistId) error {
	return s.answerPlaylist(c, http.StatusOK, playlistID)
}

func (s *Server) CreatePlaylist(c echo.Context) error {
	req, err := decode[PlaylistCreate](c)
	if err != nil {
		return err
	}
	name, err := notBlank("name", req.Name)
	if err != nil {
		return err
	}
	p := storage.Playlist{
		Name:     name,
		Kind:     string(req.Kind),
		StreamID: pointerOf(req.StreamId),
		Shuffle:  valueOr(req.Shuffle, false),
	}
	if err := playlistAccess(identityOf(c), p.StreamID, true); err != nil {
		return err
	}
	media, categories := valueOr(req.MediaIds, nil), valueOr(req.CategoryIds, nil)
	if p.Kind == storage.KindCategories {
		if len(media) > 0 || (req.Shuffle != nil && !*req.Shuffle) {
			return badRequest(i18n.ErrPlaylistKind)
		}
		p.Shuffle = true
	} else if len(categories) > 0 {
		return badRequest(i18n.ErrPlaylistKind)
	}

	ctx := c.Request().Context()
	var created storage.Playlist
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		var err error
		if created, err = q.CreatePlaylist(ctx, p); err != nil {
			return err
		}
		if len(media) > 0 {
			if _, err := usableMedia(ctx, q, media); err != nil {
				return err
			}
			if err := q.InsertItems(ctx, created.ID, media, -1); err != nil {
				return err
			}
		}
		if err := q.SetPlaylistCategories(ctx, created.ID, categories); err != nil {
			return err
		}
		if created, err = q.GetPlaylist(ctx, created.ID); err != nil {
			return err
		}
		return audit(ctx, q, c, "playlist.create", "playlist", created.ID.String(), map[string]any{"after": created})
	})
	if err != nil {
		return err
	}
	return s.answerPlaylist(c, http.StatusCreated, created.ID)
}

// changePlaylist runs change on a locked playlist the key may write.
func (s *Server) changePlaylist(c echo.Context, id uuid.UUID,
	change func(ctx context.Context, q storage.Queries, old storage.Playlist) error) error {
	ctx := c.Request().Context()
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		old, err := q.LockPlaylist(ctx, id)
		if err != nil {
			return err
		}
		if err := playlistAccess(identityOf(c), old.StreamID, true); err != nil {
			return err
		}
		return change(ctx, q, old)
	})
	if err != nil {
		return err
	}
	s.changed()
	return nil
}

func (s *Server) UpdatePlaylist(c echo.Context, playlistID PlaylistId) error {
	req, err := decode[PlaylistUpdate](c)
	if err != nil {
		return err
	}
	if err := trimOptional("name", req.Name); err != nil {
		return err
	}
	err = s.changePlaylist(c, playlistID, func(ctx context.Context, q storage.Queries, old storage.Playlist) error {
		if old.IsDefault {
			if err := checkDefault(ctx, q, req); err != nil {
				return err
			}
		}
		next := old
		next.Name = valueOr(req.Name, old.Name)
		next.Shuffle = valueOr(req.Shuffle, old.Shuffle)
		if old.Kind == storage.KindCategories && !next.Shuffle {
			return badRequest(i18n.ErrPlaylistKind)
		}
		if old.Kind == storage.KindTracks && req.CategoryIds != nil && len(*req.CategoryIds) > 0 {
			return badRequest(i18n.ErrPlaylistKind)
		}
		if req.StreamId.IsSpecified() {
			next.StreamID = pointerOf(req.StreamId)
			// Both the old and the new owner must be writable.
			if err := playlistAccess(identityOf(c), next.StreamID, true); err != nil {
				return err
			}
			if next.StreamID != nil {
				users, err := q.StreamsUsingPlaylist(ctx, playlistID)
				if err != nil {
					return err
				}
				if slices.ContainsFunc(users, func(u uuid.UUID) bool { return u != *next.StreamID }) {
					return fail(http.StatusConflict, codeConflict, i18n.ErrPlaylistInUse)
				}
			}
		}
		if err := q.UpdatePlaylist(ctx, next); err != nil {
			return err
		}
		if req.CategoryIds != nil {
			if err := q.SetPlaylistCategories(ctx, playlistID, *req.CategoryIds); err != nil {
				return err
			}
		}
		updated, err := q.GetPlaylist(ctx, playlistID)
		if err != nil {
			return err
		}
		changes := diff(old, updated)
		if len(changes) == 0 {
			return nil
		}
		return audit(ctx, q, c, "playlist.update", "playlist", playlistID.String(), changes)
	})
	if err != nil {
		return err
	}
	return s.answerPlaylist(c, http.StatusOK, playlistID)
}

// checkDefault keeps the default playlist shared and on the default category.
func checkDefault(ctx context.Context, q storage.Queries, req PlaylistUpdate) error {
	if req.StreamId.IsSpecified() && !req.StreamId.IsNull() {
		return fail(http.StatusConflict, codeConflict, i18n.ErrDefaultPlaylist)
	}
	if req.CategoryIds == nil {
		return nil
	}
	category, err := q.DefaultCategory(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(*req.CategoryIds, category) {
		return fail(http.StatusConflict, codeConflict, i18n.ErrDefaultPlaylist)
	}
	return nil
}

func (s *Server) DeletePlaylist(c echo.Context, playlistID PlaylistId) error {
	err := s.changePlaylist(c, playlistID, func(ctx context.Context, q storage.Queries, old storage.Playlist) error {
		if old.IsDefault {
			return fail(http.StatusConflict, codeConflict, i18n.ErrDefaultPlaylist)
		}
		users, err := q.StreamsUsingPlaylist(ctx, playlistID)
		if err != nil {
			return err
		}
		if len(users) > 0 {
			return fail(http.StatusConflict, codeConflict, i18n.ErrPlaylistInUse)
		}
		if err := q.DeletePlaylist(ctx, playlistID); err != nil {
			return err
		}
		return audit(ctx, q, c, "playlist.delete", "playlist", playlistID.String(), map[string]any{"before": old})
	})
	if err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}

// changeItems changes the entries of a playlist of titles.
func (s *Server) changeItems(c echo.Context, id uuid.UUID, media []uuid.UUID, action string,
	change func(ctx context.Context, q storage.Queries) error) error {
	return s.changePlaylist(c, id, func(ctx context.Context, q storage.Queries, old storage.Playlist) error {
		if old.Kind != storage.KindTracks {
			return badRequest(i18n.ErrPlaylistKind)
		}
		if _, err := usableMedia(ctx, q, media); err != nil {
			return err
		}
		if err := change(ctx, q); err != nil {
			return err
		}
		return audit(ctx, q, c, action, "playlist", id.String(), map[string]any{"media_ids": media})
	})
}

func (s *Server) ReplacePlaylistItems(c echo.Context, playlistID PlaylistId) error {
	req, err := decode[PlaylistItems](c)
	if err != nil {
		return err
	}
	if (req.MediaIds == nil) == (req.ItemIds == nil) {
		return badRequest(i18n.ErrItemsOneOf)
	}
	if req.ItemIds != nil {
		// The schema compares the texts, which may differ for one ID.
		seen := map[uuid.UUID]bool{}
		for _, id := range *req.ItemIds {
			if seen[id] {
				return invalidField("item_ids", "uniqueItems", i18n.ErrValidationField, "item_ids", "uniqueItems")
			}
			seen[id] = true
		}
	}
	err = s.changePlaylist(c, playlistID, func(ctx context.Context, q storage.Queries, old storage.Playlist) error {
		if old.Kind != storage.KindTracks {
			return badRequest(i18n.ErrPlaylistKind)
		}
		// First, as the titles of an outdated list may be gone.
		if req.UpdatedAt != nil && !req.UpdatedAt.Equal(old.UpdatedAt) {
			return fail(http.StatusConflict, codeConflict, i18n.ErrPlaylistChanged)
		}
		details := map[string]any{}
		if req.ItemIds != nil {
			if err := q.ReorderItems(ctx, playlistID, *req.ItemIds); err != nil {
				return err
			}
			details["item_ids"] = *req.ItemIds
		} else {
			if _, err := usableMedia(ctx, q, *req.MediaIds); err != nil {
				return err
			}
			if err := q.ReplaceItems(ctx, playlistID, *req.MediaIds); err != nil {
				return err
			}
			details["media_ids"] = *req.MediaIds
		}
		return audit(ctx, q, c, "playlist.replace", "playlist", playlistID.String(), details)
	})
	if err != nil {
		return err
	}
	return s.answerPlaylist(c, http.StatusOK, playlistID)
}

func (s *Server) AddPlaylistItems(c echo.Context, playlistID PlaylistId) error {
	req, err := decode[PlaylistInsert](c)
	if err != nil {
		return err
	}
	err = s.changeItems(c, playlistID, req.MediaIds, "playlist.insert",
		func(ctx context.Context, q storage.Queries) error {
			return q.InsertItems(ctx, playlistID, req.MediaIds, valueOr(req.At, -1))
		})
	if err != nil {
		return err
	}
	return s.answerPlaylist(c, http.StatusOK, playlistID)
}

func (s *Server) RemovePlaylistItem(c echo.Context, playlistID PlaylistId, itemID ItemId) error {
	err := s.changeItems(c, playlistID, nil, "playlist.remove",
		func(ctx context.Context, q storage.Queries) error {
			return q.DeleteItem(ctx, playlistID, itemID)
		})
	if err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}
