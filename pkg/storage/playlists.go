package storage

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// Playlist kinds.
const (
	KindTracks     = "tracks"
	KindCategories = "categories"
)

// Playlist is a list of titles or of categories.
type Playlist struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// StreamID is nil for playlists all streams may use.
	StreamID    *uuid.UUID  `json:"stream_id"`
	Kind        string      `json:"kind"`
	Shuffle     bool        `json:"shuffle"`
	CategoryIDs []uuid.UUID `json:"category_ids"`
	// IsDefault marks the playlist of streams without an own one; it cannot
	// be deleted.
	IsDefault bool      `json:"-"`
	ItemCount int       `json:"-"`
	CreatedAt time.Time `json:"-"`
	UpdatedAt time.Time `json:"-"`
}

// PlaylistItem is one entry of a playlist of titles.
type PlaylistItem struct {
	ID       uuid.UUID
	MediaID  uuid.UUID
	Position int
}

const selectPlaylist = `SELECT p.id, p.name, p.stream_id, p.kind, p.shuffle,
	ARRAY(SELECT c.category_id FROM playlist_categories c WHERE c.playlist_id = p.id ORDER BY c.category_id),
	(SELECT count(*) FROM playlist_items i WHERE i.playlist_id = p.id),
	p.created_at, p.updated_at, p.is_default
	FROM playlists p`

func scanPlaylist(row pgx.Row) (Playlist, error) {
	var p Playlist
	err := row.Scan(&p.ID, &p.Name, &p.StreamID, &p.Kind, &p.Shuffle, &p.CategoryIDs, &p.ItemCount,
		&p.CreatedAt, &p.UpdatedAt, &p.IsDefault)
	return p, mapError(err)
}

// ListPlaylists returns all playlists. With only != nil just the shared ones
// and those of these streams; with stream != nil just those usable by it.
func (q Queries) ListPlaylists(ctx context.Context, only []uuid.UUID, stream *uuid.UUID) ([]Playlist, error) {
	return collect(ctx, q, scanPlaylist, selectPlaylist+`
		WHERE ($1::uuid[] IS NULL OR p.stream_id IS NULL OR p.stream_id = ANY($1))
		AND ($2::uuid IS NULL OR p.stream_id IS NULL OR p.stream_id = $2)
		ORDER BY lower(p.name), p.id`, only, stream)
}

// GetPlaylist returns one playlist.
func (q Queries) GetPlaylist(ctx context.Context, id uuid.UUID) (Playlist, error) {
	return scanPlaylist(q.db.QueryRow(ctx, selectPlaylist+" WHERE p.id = $1", id))
}

// LockPlaylist locks a playlist until the end of the transaction.
func (q Queries) LockPlaylist(ctx context.Context, id uuid.UUID) (Playlist, error) {
	var found uuid.UUID
	if err := q.db.QueryRow(ctx, "SELECT id FROM playlists WHERE id = $1 FOR UPDATE", id).Scan(&found); err != nil {
		return Playlist{}, mapError(err)
	}
	return q.GetPlaylist(ctx, id)
}

// CreatePlaylist creates an empty playlist.
func (q Queries) CreatePlaylist(ctx context.Context, p Playlist) (Playlist, error) {
	var id uuid.UUID
	err := q.db.QueryRow(ctx,
		"INSERT INTO playlists (name, stream_id, kind, shuffle) VALUES ($1, $2, $3, $4) RETURNING id",
		p.Name, p.StreamID, p.Kind, p.Shuffle).Scan(&id)
	if err != nil {
		return Playlist{}, mapError(err)
	}
	return q.GetPlaylist(ctx, id)
}

// UpdatePlaylist stores name, stream and shuffle.
func (q Queries) UpdatePlaylist(ctx context.Context, p Playlist) error {
	return affected(q.db.Exec(ctx,
		"UPDATE playlists SET name = $2, stream_id = $3, shuffle = $4, updated_at = now() WHERE id = $1",
		p.ID, p.Name, p.StreamID, p.Shuffle))
}

// DeletePlaylist removes a playlist. Fails while a stream uses it as base.
func (q Queries) DeletePlaylist(ctx context.Context, id uuid.UUID) error {
	return affected(q.db.Exec(ctx, "DELETE FROM playlists WHERE id = $1", id))
}

// SetPlaylistCategories replaces the categories of a playlist.
func (q Queries) SetPlaylistCategories(ctx context.Context, playlist uuid.UUID, categories []uuid.UUID) error {
	if _, err := q.db.Exec(ctx, "DELETE FROM playlist_categories WHERE playlist_id = $1", playlist); err != nil {
		return mapError(err)
	}
	_, err := q.db.Exec(ctx,
		`INSERT INTO playlist_categories (playlist_id, category_id)
		 SELECT $1, unnest($2::uuid[]) ON CONFLICT DO NOTHING`, playlist, categories)
	return mapError(err)
}

// StreamsUsingPlaylist returns the streams that use the playlist as base, in a
// schedule or in an insert.
func (q Queries) StreamsUsingPlaylist(ctx context.Context, playlist uuid.UUID) ([]uuid.UUID, error) {
	return collect(ctx, q, func(row pgx.Row) (uuid.UUID, error) {
		var id uuid.UUID
		err := row.Scan(&id)
		return id, mapError(err)
	}, `SELECT id FROM streams WHERE base_playlist_id = $1
		UNION SELECT stream_id FROM schedules WHERE playlist_id = $1
		UNION SELECT stream_id FROM inserts WHERE playlist_id = $1`, playlist)
}

// PlaylistItems returns the entries in order.
func (q Queries) PlaylistItems(ctx context.Context, playlist uuid.UUID) ([]PlaylistItem, error) {
	return collect(ctx, q, func(row pgx.Row) (PlaylistItem, error) {
		var i PlaylistItem
		err := row.Scan(&i.ID, &i.MediaID, &i.Position)
		return i, mapError(err)
	}, "SELECT id, media_id, position FROM playlist_items WHERE playlist_id = $1 ORDER BY position, id", playlist)
}

// InsertItems adds titles before index at, or at the end with at < 0. Must run
// in a transaction with the playlist locked.
func (q Queries) InsertItems(ctx context.Context, playlist uuid.UUID, media []uuid.UUID, at int) error {
	items, err := q.PlaylistItems(ctx, playlist)
	if err != nil {
		return err
	}
	if at < 0 || at > len(items) {
		at = len(items)
	}
	// Positions are kept dense: 0, 1, 2, ... One round trip for all of them,
	// however long the playlist is.
	batch := &pgx.Batch{}
	position := 0
	move := func(i PlaylistItem) {
		if i.Position != position {
			batch.Queue("UPDATE playlist_items SET position = $2 WHERE id = $1", i.ID, position)
		}
		position++
	}
	for _, item := range items[:at] {
		move(item)
	}
	for _, id := range media {
		batch.Queue(
			"INSERT INTO playlist_items (playlist_id, media_id, position) VALUES ($1, $2, $3)", playlist, id, position)
		position++
	}
	for _, item := range items[at:] {
		move(item)
	}
	if batch.Len() > 0 {
		if err := q.db.SendBatch(ctx, batch).Close(); err != nil {
			return mapError(err)
		}
	}
	return q.touchPlaylist(ctx, playlist)
}

// ReplaceItems replaces all entries.
func (q Queries) ReplaceItems(ctx context.Context, playlist uuid.UUID, media []uuid.UUID) error {
	if _, err := q.db.Exec(ctx, "DELETE FROM playlist_items WHERE playlist_id = $1", playlist); err != nil {
		return mapError(err)
	}
	return q.InsertItems(ctx, playlist, media, -1)
}

// ReorderItems puts the entries into the order of ids, which must name each of
// them once, else ErrConflict. The entries keep their IDs. Must run in a
// transaction with the playlist locked.
func (q Queries) ReorderItems(ctx context.Context, playlist uuid.UUID, ids []uuid.UUID) error {
	items, err := q.PlaylistItems(ctx, playlist)
	if err != nil {
		return err
	}
	changed := i18n.NewError(ErrConflict, i18n.ErrPlaylistChanged)
	if len(ids) != len(items) {
		return changed
	}
	current := make(map[uuid.UUID]int, len(items))
	for _, item := range items {
		current[item.ID] = item.Position
	}
	batch := &pgx.Batch{}
	for position, id := range ids {
		old, ok := current[id]
		if !ok {
			return changed
		}
		delete(current, id)
		if old != position {
			batch.Queue("UPDATE playlist_items SET position = $2 WHERE id = $1", id, position)
		}
	}
	if batch.Len() > 0 {
		if err := q.db.SendBatch(ctx, batch).Close(); err != nil {
			return mapError(err)
		}
	}
	return q.touchPlaylist(ctx, playlist)
}

// DeleteItem removes one entry.
func (q Queries) DeleteItem(ctx context.Context, playlist, item uuid.UUID) error {
	if err := affected(q.db.Exec(ctx,
		"DELETE FROM playlist_items WHERE id = $1 AND playlist_id = $2", item, playlist)); err != nil {
		return err
	}
	return q.touchPlaylist(ctx, playlist)
}

func (q Queries) touchPlaylist(ctx context.Context, id uuid.UUID) error {
	_, err := q.db.Exec(ctx, "UPDATE playlists SET updated_at = now() WHERE id = $1", id)
	return mapError(err)
}

// PlayableMedia returns the ready titles a playlist offers: its entries, or all
// titles of its categories.
func (q Queries) PlayableMedia(ctx context.Context, playlist uuid.UUID) ([]Media, error) {
	return collect(ctx, q, scanMedia, selectMedia+` WHERE m.state = 'ready' AND (
		EXISTS (SELECT 1 FROM playlist_items i JOIN playlists p ON p.id = i.playlist_id
			WHERE i.media_id = m.id AND p.id = $1 AND p.kind = 'tracks')
		OR EXISTS (SELECT 1 FROM media_categories mc
			JOIN playlist_categories pc ON pc.category_id = mc.category_id
			JOIN playlists p ON p.id = pc.playlist_id
			WHERE mc.media_id = m.id AND p.id = $1 AND p.kind = 'categories'))
		ORDER BY m.id`, playlist)
}
