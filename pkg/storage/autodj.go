package storage

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ResumeState is what a stream played when it was last saved.
type ResumeState struct {
	StreamID   uuid.UUID
	MediaID    uuid.UUID
	PositionMS int
	LogID      *int64
	SavedAt    time.Time
	// Source, ScheduleID and InsertID say where the title came from.
	Source     string
	ScheduleID *uuid.UUID
	InsertID   *uuid.UUID
	// Checksum is that of the file the position is in.
	Checksum []byte
}

// SaveResume stores where a stream is.
func (q Queries) SaveResume(ctx context.Context, s ResumeState) error {
	_, err := q.db.Exec(ctx,
		`INSERT INTO autodj_state (stream_id, media_id, position_ms, log_id, saved_at, source, schedule_id, insert_id, checksum)
		 VALUES ($1, $2, $3, $4, $5, coalesce(nullif($6, ''), 'autodj'), $7, $8, $9)
		 ON CONFLICT (stream_id) DO UPDATE SET media_id = $2, position_ms = $3, log_id = $4, saved_at = $5,
		 source = excluded.source, schedule_id = $7, insert_id = $8, checksum = $9`,
		s.StreamID, s.MediaID, s.PositionMS, s.LogID, s.SavedAt, s.Source, s.ScheduleID, s.InsertID, s.Checksum)
	return mapError(err)
}

// Resume returns the saved state; ok is false if there is none.
func (q Queries) Resume(ctx context.Context, stream uuid.UUID) (ResumeState, bool, error) {
	var s ResumeState
	err := q.db.QueryRow(ctx,
		`SELECT stream_id, media_id, position_ms, log_id, saved_at, source, schedule_id, insert_id, checksum
		 FROM autodj_state WHERE stream_id = $1`, stream).
		Scan(&s.StreamID, &s.MediaID, &s.PositionMS, &s.LogID, &s.SavedAt, &s.Source, &s.ScheduleID, &s.InsertID, &s.Checksum)
	if errors.Is(mapError(err), ErrNotFound) {
		return s, false, nil
	}
	return s, err == nil, mapError(err)
}

// ClearResume forgets the saved state of a stream.
func (q Queries) ClearResume(ctx context.Context, stream uuid.UUID) error {
	_, err := q.db.Exec(ctx, "DELETE FROM autodj_state WHERE stream_id = $1", stream)
	return mapError(err)
}

// RecordPlay notes that a title was used on a stream.
func (q Queries) RecordPlay(ctx context.Context, stream, media uuid.UUID, at time.Time) error {
	_, err := q.db.Exec(ctx,
		`INSERT INTO media_plays (stream_id, media_id, at) VALUES ($1, $2, $3)
		 ON CONFLICT (stream_id, media_id) DO UPDATE SET at = greatest(media_plays.at, $3)`,
		stream, media, at)
	return mapError(err)
}

// Play is the last use of a title on a stream.
type Play struct {
	MediaID uuid.UUID
	Artist  string
	At      time.Time
}

// LastPlays returns the last use of each of the titles, and every use after
// since, with the artist of the title.
func (q Queries) LastPlays(ctx context.Context, stream uuid.UUID, media []uuid.UUID, since time.Time) ([]Play, error) {
	return collect(ctx, q, func(row pgx.Row) (Play, error) {
		var p Play
		err := row.Scan(&p.MediaID, &p.Artist, &p.At)
		return p, mapError(err)
	}, `SELECT p.media_id, m.artist, p.at FROM media_plays p JOIN media m ON m.id = p.media_id
		WHERE p.stream_id = $1 AND (p.media_id = ANY($2) OR p.at >= $3)`, stream, media, since)
}

// Position of a playlist that plays in order.
type PlaylistPosition struct {
	ItemID   uuid.UUID
	Position int
}

// GetPosition returns where a stream is in a playlist.
func (q Queries) GetPosition(ctx context.Context, stream, playlist uuid.UUID) (PlaylistPosition, bool, error) {
	var p PlaylistPosition
	err := q.db.QueryRow(ctx,
		"SELECT item_id, position FROM playlist_positions WHERE stream_id = $1 AND playlist_id = $2",
		stream, playlist).Scan(&p.ItemID, &p.Position)
	if errors.Is(mapError(err), ErrNotFound) {
		return p, false, nil
	}
	return p, err == nil, mapError(err)
}

// SavePosition stores where a stream is in a playlist.
func (q Queries) SavePosition(ctx context.Context, stream, playlist uuid.UUID, p PlaylistPosition) error {
	_, err := q.db.Exec(ctx,
		`INSERT INTO playlist_positions (stream_id, playlist_id, item_id, position) VALUES ($1, $2, $3, $4)
		 ON CONFLICT (stream_id, playlist_id) DO UPDATE SET item_id = $3, position = $4`,
		stream, playlist, p.ItemID, p.Position)
	return mapError(err)
}

// LogEntry is one entry of the play log. Artist, title and media type are
// copies, so later changes of a title do not alter the history.
type LogEntry struct {
	ID       int64
	StreamID uuid.UUID
	MediaID  *uuid.UUID
	// MediaType is the type of the title; nil for DJ programs.
	MediaType *string
	Source    string
	Artist    string
	Title     string
	DJName    string
	StartedAt time.Time
	PlayedMS  int
}

// Sources of a log entry.
const (
	SourceAutoDJ = "autodj"
	SourceDJ     = "dj"
	// SourceInsert marks titles of an insert, such as jingles and ads.
	SourceInsert = "insert"
)

// AddLog starts a log entry.
func (q Queries) AddLog(ctx context.Context, e LogEntry) (int64, error) {
	var id int64
	err := q.db.QueryRow(ctx,
		`INSERT INTO play_log (stream_id, media_id, media_type, source, artist, title, dj_name, started_at, played_ms)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		e.StreamID, e.MediaID, e.MediaType, e.Source, e.Artist, e.Title, e.DJName, e.StartedAt, e.PlayedMS).Scan(&id)
	return id, mapError(err)
}

// SetPlayed records how long an entry has played.
func (q Queries) SetPlayed(ctx context.Context, id int64, playedMS int) error {
	_, err := q.db.Exec(ctx, "UPDATE play_log SET played_ms = $2 WHERE id = $1", id, playedMS)
	return mapError(err)
}

// History returns the entries of a stream, newest first, with from <= start < to.
// Entries of the excluded media types are left out; those without a type stay.
func (q Queries) History(ctx context.Context, stream uuid.UUID, from, to time.Time, limit int,
	exclude ...string) ([]LogEntry, error) {
	return collect(ctx, q, func(row pgx.Row) (LogEntry, error) {
		var e LogEntry
		err := row.Scan(&e.ID, &e.StreamID, &e.MediaID, &e.MediaType, &e.Source, &e.Artist, &e.Title, &e.DJName,
			&e.StartedAt, &e.PlayedMS)
		return e, mapError(err)
	}, `SELECT id, stream_id, media_id, media_type, source, artist, title, dj_name, started_at, played_ms FROM play_log
		WHERE stream_id = $1 AND started_at >= $2 AND started_at < $3
		AND (media_type IS NULL OR media_type <> ALL(coalesce($5::text[], '{}')))
		ORDER BY started_at DESC, id DESC LIMIT $4`, stream, from, to, limit, exclude)
}

// PruneHistory deletes entries older than before.
func (q Queries) PruneHistory(ctx context.Context, before time.Time) error {
	_, err := q.db.Exec(ctx, "DELETE FROM play_log WHERE started_at < $1", before)
	return mapError(err)
}
