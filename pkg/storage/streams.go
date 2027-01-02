package storage

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// Stream is the stored configuration of a stream.
type Stream struct {
	ID             uuid.UUID `json:"id"`
	Name           string    `json:"name"`
	Description    string    `json:"description"`
	Timezone       string    `json:"timezone"`
	DJPort         int       `json:"dj_port"`
	ListenerPort   int       `json:"listener_port"`
	GraceSeconds   int       `json:"grace_seconds"`
	MaxWaitSeconds *int      `json:"max_wait_seconds"`
	DJBufferMS     int       `json:"dj_buffer_ms"`
	DefaultBitrate int       `json:"default_bitrate"`
	// Enabled says that the stream is meant to run.
	Enabled        bool       `json:"enabled"`
	AutoDJEnabled  bool       `json:"autodj_enabled"`
	BasePlaylistID *uuid.UUID `json:"base_playlist_id"`
	// CrossfadeMS is the length of the crossfade between titles; 0 is off.
	CrossfadeMS int `json:"crossfade_ms"`
	// ListenerFormats and ListenerBitrates are what listeners may choose
	// besides MP3 at the default bitrate. Empty on creation means all.
	ListenerFormats  []string `json:"listener_formats"`
	ListenerBitrates []int    `json:"listener_bitrates"`
	// OpusTitles puts the title into the Ogg stream.
	OpusTitles bool      `json:"opus_titles"`
	CreatedAt  time.Time `json:"-"`
	UpdatedAt  time.Time `json:"-"`
}

const selectStream = `SELECT s.id, s.name, s.description, s.timezone, dj.port, li.port,
	s.grace_seconds, s.max_wait_seconds, s.dj_buffer_ms, s.default_bitrate, s.enabled, s.autodj_enabled,
	s.base_playlist_id, s.crossfade_ms, s.listener_formats, s.listener_bitrates, s.opus_titles,
	s.created_at, s.updated_at
	FROM streams s
	JOIN stream_ports dj ON dj.stream_id = s.id AND dj.kind = 'dj'
	JOIN stream_ports li ON li.stream_id = s.id AND li.kind = 'listener'`

func scanStream(row pgx.Row) (Stream, error) {
	var s Stream
	err := row.Scan(&s.ID, &s.Name, &s.Description, &s.Timezone, &s.DJPort, &s.ListenerPort,
		&s.GraceSeconds, &s.MaxWaitSeconds, &s.DJBufferMS, &s.DefaultBitrate, &s.Enabled,
		&s.AutoDJEnabled, &s.BasePlaylistID, &s.CrossfadeMS, &s.ListenerFormats, &s.ListenerBitrates, &s.OpusTitles,
		&s.CreatedAt, &s.UpdatedAt)
	return s, mapError(err)
}

// ListStreams returns all streams, or with only != nil just those.
func (q Queries) ListStreams(ctx context.Context, only []uuid.UUID) ([]Stream, error) {
	return collect(ctx, q, scanStream,
		selectStream+" WHERE $1::uuid[] IS NULL OR s.id = ANY($1) ORDER BY s.created_at, s.id", only)
}

// GetStream returns one stream.
func (q Queries) GetStream(ctx context.Context, id uuid.UUID) (Stream, error) {
	return scanStream(q.db.QueryRow(ctx, selectStream+" WHERE s.id = $1", id))
}

// PortRequest describes the port wishes when creating or changing a stream.
type PortRequest struct {
	// DJ and Listener are 0 when the server should choose.
	DJ       int
	Listener int
	RangeMin int
	RangeMax int
	// Reserved ports are never assigned (API, database).
	Reserved []int
	// Free reports whether no other program uses the port.
	Free func(port int) bool
}

// CreateStream stores stream and ports. Must run in a transaction.
func (q Queries) CreateStream(ctx context.Context, s Stream, p PortRequest) (Stream, error) {
	var id uuid.UUID
	err := q.db.QueryRow(ctx,
		`INSERT INTO streams (name, description, timezone, grace_seconds, max_wait_seconds, dj_buffer_ms, default_bitrate,
		 autodj_enabled, base_playlist_id, crossfade_ms, opus_titles, listener_formats, listener_bitrates)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11,
		 COALESCE($12::text[], '{mp3,aac,opus}'), COALESCE($13::integer[], '{64,96,128,192,256,320}')) RETURNING id`,
		s.Name, s.Description, s.Timezone, s.GraceSeconds, s.MaxWaitSeconds, s.DJBufferMS, s.DefaultBitrate,
		s.AutoDJEnabled, s.BasePlaylistID, s.CrossfadeMS, s.OpusTitles, s.ListenerFormats, s.ListenerBitrates).Scan(&id)
	if err != nil {
		return Stream{}, mapError(err)
	}
	if err := q.assignPorts(ctx, id, 0, 0, p); err != nil {
		return Stream{}, err
	}
	return q.GetStream(ctx, id)
}

// UpdateStream stores the fields of s. DJPort and ListenerPort in s are the
// wanted ports. Must run in a transaction.
func (q Queries) UpdateStream(ctx context.Context, old, s Stream, p PortRequest) (Stream, error) {
	err := affected(q.db.Exec(ctx,
		`UPDATE streams SET name = $2, description = $3, timezone = $4, grace_seconds = $5,
		 max_wait_seconds = $6, dj_buffer_ms = $7, default_bitrate = $8, autodj_enabled = $9, base_playlist_id = $10,
		 crossfade_ms = $11, opus_titles = $12, listener_formats = $13, listener_bitrates = $14,
		 updated_at = now() WHERE id = $1`,
		s.ID, s.Name, s.Description, s.Timezone, s.GraceSeconds, s.MaxWaitSeconds, s.DJBufferMS, s.DefaultBitrate,
		s.AutoDJEnabled, s.BasePlaylistID, s.CrossfadeMS, s.OpusTitles, s.ListenerFormats, s.ListenerBitrates))
	if err != nil {
		return Stream{}, err
	}
	if s.DJPort != old.DJPort || s.ListenerPort != old.ListenerPort {
		p.DJ, p.Listener = s.DJPort, s.ListenerPort
		if err := q.assignPorts(ctx, s.ID, old.DJPort, old.ListenerPort, p); err != nil {
			return Stream{}, err
		}
	}
	return q.GetStream(ctx, s.ID)
}

// LockStream locks a stream until the end of the transaction, so concurrent
// changes cannot overwrite each other.
func (q Queries) LockStream(ctx context.Context, id uuid.UUID) (Stream, error) {
	var found uuid.UUID
	if err := q.db.QueryRow(ctx, "SELECT id FROM streams WHERE id = $1 FOR UPDATE", id).Scan(&found); err != nil {
		return Stream{}, mapError(err)
	}
	return q.GetStream(ctx, id)
}

// SetStreamEnabled records whether the stream is meant to run.
func (q Queries) SetStreamEnabled(ctx context.Context, id uuid.UUID, enabled bool) error {
	return affected(q.db.Exec(ctx, "UPDATE streams SET enabled = $2, updated_at = now() WHERE id = $1", id, enabled))
}

// DeleteStream removes the stream with its ports and DJ grants.
func (q Queries) DeleteStream(ctx context.Context, id uuid.UUID) error {
	return affected(q.db.Exec(ctx, "DELETE FROM streams WHERE id = $1", id))
}

// assignPorts chooses or checks both ports and stores them.
func (q Queries) assignPorts(ctx context.Context, streamID uuid.UUID, oldDJ, oldListener int, p PortRequest) error {
	if err := q.lock(ctx, lockPorts); err != nil {
		return err
	}
	used, err := q.portsOfOtherStreams(ctx, streamID)
	if err != nil {
		return err
	}
	for _, port := range p.Reserved {
		used[port] = true
	}
	own := func(port int) bool { return port == oldDJ || port == oldListener }

	// Check the wanted ports first, so the free choice does not take them.
	for _, wish := range []struct {
		field string
		port  int
	}{{"dj_port", p.DJ}, {"listener_port", p.Listener}} {
		port := wish.port
		if port == 0 || own(port) {
			continue
		}
		if port < p.RangeMin || port > p.RangeMax {
			return i18n.NewError(ErrInvalid, i18n.ErrPortOutsideRange, port, p.RangeMin, p.RangeMax).With(
				map[string]any{"field": wish.field, "rule": "port_range", "min": p.RangeMin, "max": p.RangeMax})
		}
		if used[port] || !p.Free(port) {
			return i18n.NewError(ErrPortInUse, i18n.ErrPortInUse, port).With(map[string]any{"port": port})
		}
	}
	if p.DJ != 0 && p.DJ == p.Listener {
		// Name the port that was changed; listener_port if both were.
		field := "listener_port"
		if p.Listener == oldListener {
			field = "dj_port"
		}
		return i18n.NewError(ErrInvalid, i18n.ErrPortsEqual).With(map[string]any{"field": field, "rule": "ports_equal"})
	}

	pick := func(taken int) (int, error) {
		for port := p.RangeMin; port <= p.RangeMax; port++ {
			if port != taken && !used[port] && p.Free(port) {
				return port, nil
			}
		}
		return 0, ErrPortRangeExhausted
	}
	if p.DJ == 0 {
		if p.DJ, err = pick(p.Listener); err != nil {
			return err
		}
	}
	if p.Listener == 0 {
		if p.Listener, err = pick(p.DJ); err != nil {
			return err
		}
	}

	if _, err := q.db.Exec(ctx, "DELETE FROM stream_ports WHERE stream_id = $1", streamID); err != nil {
		return mapError(err)
	}
	_, err = q.db.Exec(ctx,
		`INSERT INTO stream_ports (port, stream_id, kind)
		 VALUES ($1, $3, 'dj'), ($2, $3, 'listener')`, p.DJ, p.Listener, streamID)
	return mapError(err)
}

func (q Queries) portsOfOtherStreams(ctx context.Context, streamID uuid.UUID) (map[int]bool, error) {
	rows, err := q.db.Query(ctx, "SELECT port FROM stream_ports WHERE stream_id <> $1", streamID)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	used := map[int]bool{}
	for rows.Next() {
		var port int
		if err := rows.Scan(&port); err != nil {
			return nil, mapError(err)
		}
		used[port] = true
	}
	return used, mapError(rows.Err())
}
