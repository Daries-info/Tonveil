package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ListenerSession is one connection of a listener, or several close together.
type ListenerSession struct {
	ID uuid.UUID
	// Listener is the pseudonym; the address is never stored.
	Listener []byte
	Country  string
	Format   string
	Bitrate  int
	Started  time.Time
}

// ListenerEnd closes a session.
type ListenerEnd struct {
	ID    uuid.UUID
	At    time.Time
	Bytes int64
}

// ListenerHour is what is added to the sums of one hour.
type ListenerHour struct {
	Country  string
	Format   string
	Bitrate  int
	Sessions int64
	Seconds  int64
	Bytes    int64
}

// ListenerBatch is what happened on one stream in an interval.
type ListenerBatch struct {
	Stream uuid.UUID
	// Number grows with every batch, so writing one twice has no effect.
	Number int64
	// At is the start of the interval; it lies within one hour.
	At     time.Time
	Peak   int
	Hours  []ListenerHour
	Opened []ListenerSession
	Ended  []ListenerEnd
}

// ApplyListenerBatch adds a batch. ErrNotFound means the stream is gone. A
// listener is returning if there was a session on an earlier day within the
// retention. Must run in a transaction.
func (q Queries) ApplyListenerBatch(ctx context.Context, b ListenerBatch, retention time.Duration) error {
	var zone string
	err := q.db.QueryRow(ctx, "SELECT timezone FROM streams WHERE id = $1 FOR KEY SHARE", b.Stream).Scan(&zone)
	if err != nil {
		return mapError(err)
	}
	tag, err := q.db.Exec(ctx,
		`INSERT INTO listener_batches AS l (stream_id, batch) VALUES ($1, $2)
		 ON CONFLICT (stream_id) DO UPDATE SET batch = $2 WHERE l.batch < $2`, b.Stream, b.Number)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() == 0 {
		return nil // written before
	}
	// One round trip for all, however many listeners there are.
	batch := &pgx.Batch{}
	for _, h := range b.Hours {
		batch.Queue(
			`INSERT INTO listener_hours AS h (stream_id, hour, country, format, bitrate, sessions, seconds, bytes)
			 VALUES ($1, date_trunc('hour', $2::timestamptz, $3), $4, $5, $6, $7, $8, $9)
			 ON CONFLICT (stream_id, hour, country, format, bitrate) DO UPDATE SET
			 sessions = h.sessions + excluded.sessions, seconds = h.seconds + excluded.seconds,
			 bytes = h.bytes + excluded.bytes`,
			b.Stream, b.At, zone, h.Country, h.Format, h.Bitrate, h.Sessions, h.Seconds, h.Bytes)
	}
	if b.Peak > 0 {
		batch.Queue(
			`INSERT INTO listener_peaks AS p (stream_id, hour, listeners)
			 VALUES ($1, date_trunc('hour', $2::timestamptz, $3), $4)
			 ON CONFLICT (stream_id, hour) DO UPDATE SET listeners = greatest(p.listeners, excluded.listeners)`,
			b.Stream, b.At, zone, b.Peak)
	}
	for _, s := range b.Opened {
		batch.Queue(
			`INSERT INTO listener_sessions (id, stream_id, listener, country, format, bitrate, started_at, is_returning)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, EXISTS (SELECT 1 FROM listener_sessions
			 WHERE stream_id = $2 AND listener = $3 AND started_at >= $9
			 AND started_at < date_trunc('day', $7::timestamptz, $8)))
			 ON CONFLICT (id) DO NOTHING`,
			s.ID, b.Stream, s.Listener, s.Country, s.Format, s.Bitrate, s.Started, zone,
			s.Started.Add(-retention))
	}
	for _, e := range b.Ended {
		batch.Queue("UPDATE listener_sessions SET ended_at = greatest(started_at, $2), bytes = $3 WHERE id = $1",
			e.ID, e.At, e.Bytes)
	}
	return mapError(q.db.SendBatch(ctx, batch).Close())
}

// ListenerPeriod is a span over which different listeners are counted.
type ListenerPeriod string

const (
	ListenerDay   ListenerPeriod = "day"
	ListenerMonth ListenerPeriod = "month"
)

// CountListeners stores how many different listeners the stream had in the day
// or month of the moment at, as far as sessions are stored.
func (q Queries) CountListeners(ctx context.Context, stream uuid.UUID, period ListenerPeriod, at time.Time) error {
	// next is safely within the following period.
	table, column, next := "listener_days", "day", "36 hours"
	if period == ListenerMonth {
		table, column, next = "listener_months", "month", "32 days"
	}
	_, err := q.db.Exec(ctx, fmt.Sprintf(
		`WITH p AS (SELECT id, timezone, date_trunc('%[1]s', $2::timestamptz, timezone) AS first
		   FROM streams WHERE id = $1),
		 span AS (SELECT id, first, date_trunc('%[1]s', first + interval '%[2]s', timezone) AS until,
		   (first AT TIME ZONE timezone)::date AS date FROM p)
		 INSERT INTO %[3]s (stream_id, %[4]s, listeners, returning_listeners)
		 SELECT span.id, span.date, count(DISTINCT s.listener),
		   count(DISTINCT s.listener) FILTER (WHERE s.is_returning)
		 FROM span LEFT JOIN listener_sessions s ON s.stream_id = span.id AND s.started_at < span.until
		   AND (s.ended_at IS NULL OR s.ended_at >= span.first)
		 GROUP BY span.id, span.date
		 ON CONFLICT (stream_id, %[4]s) DO UPDATE SET listeners = excluded.listeners,
		   returning_listeners = excluded.returning_listeners`, period, next, table, column),
		stream, at)
	return mapError(err)
}

// PruneListenerSessions deletes sessions that ended before the time.
func (q Queries) PruneListenerSessions(ctx context.Context, before time.Time) error {
	_, err := q.db.Exec(ctx, "DELETE FROM listener_sessions WHERE ended_at < $1", before)
	return mapError(err)
}

// PseudonymKey returns the secret of the pseudonyms and creates it first.
func (q Queries) PseudonymKey(ctx context.Context) ([]byte, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if _, err := q.db.Exec(ctx, "INSERT INTO stats_state (key) VALUES ($1) ON CONFLICT (id) DO NOTHING", key); err != nil {
		return nil, mapError(err)
	}
	err := q.db.QueryRow(ctx, "SELECT key FROM stats_state").Scan(&key)
	return key, mapError(err)
}

// SetStatsFlushed records until when the statistics are written.
func (q Queries) SetStatsFlushed(ctx context.Context, at time.Time) error {
	_, err := q.db.Exec(ctx, "UPDATE stats_state SET flushed_at = $1", at)
	return mapError(err)
}

// CloseListenerSessions ends the sessions a crash left open, at the time of the
// last write.
func (q Queries) CloseListenerSessions(ctx context.Context) error {
	_, err := q.db.Exec(ctx,
		`UPDATE listener_sessions SET ended_at = greatest(started_at, (SELECT flushed_at FROM stats_state))
		 WHERE ended_at IS NULL`)
	return mapError(err)
}

// RecentListenerStreams returns the streams with listeners shortly before the
// last write, and the time of that write.
func (q Queries) RecentListenerStreams(ctx context.Context) ([]uuid.UUID, time.Time, error) {
	var flushed time.Time
	if err := q.db.QueryRow(ctx, "SELECT flushed_at FROM stats_state").Scan(&flushed); err != nil {
		return nil, flushed, mapError(err)
	}
	rows, err := q.db.Query(ctx, "SELECT DISTINCT stream_id FROM listener_sessions WHERE ended_at >= $1",
		flushed.Add(-2*time.Hour))
	if err != nil {
		return nil, flushed, mapError(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	return ids, flushed, mapError(err)
}

// LastListenerBatch returns the highest batch number written so far.
func (q Queries) LastListenerBatch(ctx context.Context) (int64, error) {
	var n int64
	err := q.db.QueryRow(ctx, "SELECT COALESCE(max(batch), 0) FROM listener_batches").Scan(&n)
	return n, mapError(err)
}

// ListenerStat is one row of the statistics of a stream.
type ListenerStat struct {
	Start    time.Time
	Sessions int64
	Seconds  int64
	Bytes    int64
	// Peak, Listeners and Returning are nil where they cannot be told.
	Peak      *int
	Listeners *int
	Returning *int
	// Group is the value of the grouped column.
	Group string
}

// ListenerStats sums the hours of a stream from the start of the interval that
// holds from until before to. interval is hour, day or month; group is empty,
// country, format or bitrate.
func (q Queries) ListenerStats(ctx context.Context, stream uuid.UUID, from, to time.Time, interval, group string, limit int) ([]ListenerStat, error) {
	columns := map[string]string{"": "''", "country": "h.country", "format": "h.format", "bitrate": "h.bitrate::text"}
	column, ok := columns[group]
	if !ok || (interval != "hour" && interval != "day" && interval != "month") {
		return nil, errors.New("unknown interval or group")
	}
	// Different listeners are only known for whole days and months.
	counts, join := "NULL::int, NULL::int", ""
	if group == "" && interval != "hour" {
		counts = "c.listeners, c.returning_listeners"
		join = fmt.Sprintf(`LEFT JOIN listener_%[1]ss c ON c.stream_id = $1
			AND c.%[1]s = (s.start AT TIME ZONE s.timezone)::date`, interval)
	}
	peak, peaks := "NULL::int", ""
	if group == "" {
		peak = "p.listeners"
		peaks = `LEFT JOIN (SELECT date_trunc($4, h.hour, st.timezone) AS start, max(h.listeners) AS listeners
			FROM listener_peaks h JOIN streams st ON st.id = h.stream_id
			WHERE h.stream_id = $1 AND h.hour >= date_trunc($4, $2::timestamptz, st.timezone) AND h.hour < $3
			GROUP BY 1) p ON p.start = s.start`
	}
	rows, err := q.db.Query(ctx, fmt.Sprintf(
		`WITH s AS (SELECT date_trunc($4, h.hour, st.timezone) AS start, st.timezone, %s AS grp,
		   sum(h.sessions)::bigint AS sessions, sum(h.seconds)::bigint AS seconds, sum(h.bytes)::bigint AS bytes
		   FROM listener_hours h JOIN streams st ON st.id = h.stream_id
		   WHERE h.stream_id = $1 AND h.hour >= date_trunc($4, $2::timestamptz, st.timezone) AND h.hour < $3
		   GROUP BY 1, 2, 3)
		 SELECT s.start, s.grp, s.sessions, s.seconds, s.bytes, %s, %s FROM s %s %s
		 ORDER BY s.start, s.grp LIMIT $5`, column, peak, counts, peaks, join),
		stream, from, to, interval, limit)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	stats := []ListenerStat{}
	for rows.Next() {
		var s ListenerStat
		if err := rows.Scan(&s.Start, &s.Group, &s.Sessions, &s.Seconds, &s.Bytes, &s.Peak, &s.Listeners, &s.Returning); err != nil {
			return nil, mapError(err)
		}
		stats = append(stats, s)
	}
	return stats, mapError(rows.Err())
}
