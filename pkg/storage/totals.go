package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// PlaylistTotal is how many ready titles a playlist offers and how long they
// run. A title listed twice counts twice. The zero value stands for a playlist
// which has not been computed yet.
type PlaylistTotal struct {
	Count      int
	DurationMS int64
	Computed   bool // Count and DurationMS hold a value
	Current    bool // nothing changed since
}

// totalTimeout bounds each transaction of RefreshTotals.
const totalTimeout = 10 * time.Minute

// backlogLimit is how many noted changes a read still looks through. With more
// of them it calls every playlist outdated, so that it stays fast.
var backlogLimit = 10_000

// affectedPlaylists continues a WITH query which has the noted changes as
// "causes" and defines the playlists they concern as "affected".
const affectedPlaylists = `,
	changed_categories AS (
		SELECT category_id AS id FROM causes WHERE category_id IS NOT NULL
		UNION SELECT mc.category_id FROM causes c JOIN media_categories mc ON mc.media_id = c.media_id
	),
	affected AS (
		SELECT playlist_id AS id FROM causes WHERE playlist_id IS NOT NULL
		UNION SELECT playlist_id FROM playlist_categories WHERE category_id IN (SELECT id FROM changed_categories)
		UNION SELECT i.playlist_id FROM causes c JOIN playlist_items i ON i.media_id = c.media_id
	)`

// PlaylistTotals returns the stored values of these playlists without computing
// anything. Playlists without a value are absent.
func (s *Store) PlaylistTotals(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]PlaylistTotal, error) {
	totals := map[uuid.UUID]PlaylistTotal{}
	if len(ids) == 0 {
		return totals, nil
	}
	var backlog bool
	err := s.pool.QueryRow(ctx,
		`SELECT count(*) > $1 FROM (SELECT FROM playlist_changes LIMIT $1 + 1) c`, backlogLimit).Scan(&backlog)
	if err != nil {
		return nil, mapError(err)
	}
	query := `SELECT playlist_id, count, duration_ms, false FROM playlist_totals WHERE playlist_id = ANY($1)`
	if !backlog {
		// One statement, so a value and the changes it misses fit together.
		query = `WITH causes AS (SELECT DISTINCT playlist_id, category_id, media_id FROM playlist_changes)` +
			affectedPlaylists + `
			SELECT playlist_id, count, duration_ms, NOT stale AND playlist_id NOT IN (SELECT id FROM affected)
			FROM playlist_totals WHERE playlist_id = ANY($1)`
	}
	rows, err := s.pool.Query(ctx, query, ids)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		t := PlaylistTotal{Computed: true}
		if err := rows.Scan(&id, &t.Count, &t.DurationMS, &t.Current); err != nil {
			return nil, mapError(err)
		}
		totals[id] = t
	}
	return totals, mapError(rows.Err())
}

// RefreshTotals computes the values which are missing or outdated. Each
// playlist is committed on its own, so reads see it as soon as it is done.
func (s *Store) RefreshTotals(ctx context.Context) error {
	ids, err := s.markOutdatedTotals(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		one, cancel := context.WithTimeout(ctx, totalTimeout)
		err := s.InTx(one, func(q Queries) error { return q.computeTotal(one, id) })
		cancel()
		if err != nil {
			failed = append(failed, fmt.Errorf("playlist %s: %w", id, err))
		}
	}
	return errors.Join(failed...)
}

// markOutdatedTotals turns the noted changes into stale values and returns the
// playlists to compute.
func (s *Store) markOutdatedTotals(ctx context.Context) ([]uuid.UUID, error) {
	ctx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()
	if err := s.InTx(ctx, func(q Queries) error { return q.resolveChanges(ctx) }); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx,
		`SELECT p.id FROM playlists p LEFT JOIN playlist_totals t ON t.playlist_id = p.id
		 WHERE t.playlist_id IS NULL OR t.stale`)
	if err != nil {
		return nil, mapError(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	return ids, mapError(err)
}

// resolveChanges marks the values of the playlists the noted changes concern.
// Must run in a transaction: its lock lets only one of them change the stored
// values at a time.
func (q Queries) resolveChanges(ctx context.Context) error {
	if err := q.lock(ctx, lockTotals); err != nil {
		return mapError(err)
	}
	_, err := q.db.Exec(ctx,
		`WITH gone AS (DELETE FROM playlist_changes RETURNING playlist_id, category_id, media_id),
		 causes AS (SELECT DISTINCT playlist_id, category_id, media_id FROM gone)`+
			affectedPlaylists+`
		 UPDATE playlist_totals SET stale = true WHERE NOT stale AND playlist_id IN (SELECT id FROM affected)`)
	if err != nil {
		return mapError(err)
	}
	_, err = q.db.Exec(ctx,
		`DELETE FROM playlist_totals t WHERE NOT EXISTS (SELECT 1 FROM playlists p WHERE p.id = t.playlist_id)`)
	return mapError(err)
}

// computeTotal stores the value of a playlist; nothing if it is gone. Like
// PlayableMedia it counts the entries of a list of titles, and each title of
// categories once. Must run in a transaction.
func (q Queries) computeTotal(ctx context.Context, id uuid.UUID) error {
	if err := q.lock(ctx, lockTotals); err != nil {
		return mapError(err)
	}
	_, err := q.db.Exec(ctx,
		`INSERT INTO playlist_totals (playlist_id, count, duration_ms)
		 SELECT p.id, count(t.duration_ms), coalesce(sum(t.duration_ms), 0)
		 FROM playlists p LEFT JOIN LATERAL (
			SELECT m.duration_ms FROM playlist_items i JOIN media m ON m.id = i.media_id
				WHERE p.kind = 'tracks' AND i.playlist_id = p.id AND m.state = 'ready'
			UNION ALL
			SELECT m.duration_ms FROM media m WHERE p.kind = 'categories' AND m.state = 'ready' AND m.id IN (
				SELECT mc.media_id FROM playlist_categories pc
				JOIN media_categories mc ON mc.category_id = pc.category_id WHERE pc.playlist_id = p.id)
		 ) t ON true
		 WHERE p.id = $1
		 GROUP BY p.id
		 ON CONFLICT (playlist_id) DO UPDATE
			SET count = excluded.count, duration_ms = excluded.duration_ms, stale = false`, id)
	return mapError(err)
}
