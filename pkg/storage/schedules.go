package storage

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TimeWindow says when a schedule or an insert applies, in the zone of its
// stream.
type TimeWindow struct {
	// Weekdays are 1 (Monday) to 7 (Sunday); empty means every day.
	Weekdays []int `json:"weekdays"`
	// StartMinute and EndMinute count from midnight; both nil means all day.
	// An end before the start runs over midnight and belongs to the day it
	// started.
	StartMinute *int `json:"start_minute"`
	EndMinute   *int `json:"end_minute"`
	// FromDate and ToDate are days at midnight UTC, both included.
	FromDate *time.Time `json:"from_date"`
	ToDate   *time.Time `json:"to_date"`
}

// Schedule plays a playlist at certain times instead of the base playlist.
type Schedule struct {
	ID         uuid.UUID `json:"id"`
	StreamID   uuid.UUID `json:"stream_id"`
	Name       string    `json:"name"`
	PlaylistID uuid.UUID `json:"playlist_id"`
	Priority   int       `json:"priority"`
	Enabled    bool      `json:"enabled"`
	TimeWindow
	// FromStart and Repeat matter for playlists that play in order.
	FromStart bool      `json:"from_start"`
	Repeat    bool      `json:"repeat"`
	CreatedAt time.Time `json:"-"`
	UpdatedAt time.Time `json:"-"`
}

// Insert plays titles of a playlist between others.
type Insert struct {
	ID         uuid.UUID `json:"id"`
	StreamID   uuid.UUID `json:"stream_id"`
	Name       string    `json:"name"`
	PlaylistID uuid.UUID `json:"playlist_id"`
	Priority   int       `json:"priority"`
	Enabled    bool      `json:"enabled"`
	TimeWindow
	// Count is the number of titles of one run.
	Count int `json:"count"`
	// Exactly one of the three is set.
	EveryMinutes *int      `json:"every_minutes"`
	EverySongs   *int      `json:"every_songs"`
	AtMinutes    []int     `json:"at_minutes"`
	CreatedAt    time.Time `json:"-"`
	UpdatedAt    time.Time `json:"-"`
}

const windowColumns = "weekdays, start_minute, end_minute, from_date, to_date"

const selectSchedule = "SELECT id, stream_id, name, playlist_id, priority, enabled, " + windowColumns +
	", from_start, repeat, created_at, updated_at FROM schedules"

const selectInsert = "SELECT id, stream_id, name, playlist_id, priority, enabled, " + windowColumns +
	", count, every_minutes, every_songs, at_minutes, created_at, updated_at FROM inserts"

func scanSchedule(row pgx.Row) (Schedule, error) {
	var s Schedule
	err := row.Scan(&s.ID, &s.StreamID, &s.Name, &s.PlaylistID, &s.Priority, &s.Enabled,
		&s.Weekdays, &s.StartMinute, &s.EndMinute, &s.FromDate, &s.ToDate,
		&s.FromStart, &s.Repeat, &s.CreatedAt, &s.UpdatedAt)
	return s, mapError(err)
}

func scanInsert(row pgx.Row) (Insert, error) {
	var i Insert
	err := row.Scan(&i.ID, &i.StreamID, &i.Name, &i.PlaylistID, &i.Priority, &i.Enabled,
		&i.Weekdays, &i.StartMinute, &i.EndMinute, &i.FromDate, &i.ToDate,
		&i.Count, &i.EveryMinutes, &i.EverySongs, &i.AtMinutes, &i.CreatedAt, &i.UpdatedAt)
	return i, mapError(err)
}

// Schedules returns the schedules of a stream, oldest first.
func (q Queries) Schedules(ctx context.Context, stream uuid.UUID) ([]Schedule, error) {
	return collect(ctx, q, scanSchedule, selectSchedule+" WHERE stream_id = $1 ORDER BY created_at, id", stream)
}

// GetSchedule returns one schedule of a stream.
func (q Queries) GetSchedule(ctx context.Context, stream, id uuid.UUID) (Schedule, error) {
	return scanSchedule(q.db.QueryRow(ctx, selectSchedule+" WHERE stream_id = $1 AND id = $2", stream, id))
}

// CreateSchedule stores a new schedule.
func (q Queries) CreateSchedule(ctx context.Context, s Schedule) (Schedule, error) {
	var id uuid.UUID
	err := q.db.QueryRow(ctx,
		`INSERT INTO schedules (stream_id, name, playlist_id, priority, enabled, weekdays, start_minute,
		 end_minute, from_date, to_date, from_start, repeat)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`,
		s.StreamID, s.Name, s.PlaylistID, s.Priority, s.Enabled, days(s.Weekdays), s.StartMinute, s.EndMinute,
		s.FromDate, s.ToDate, s.FromStart, s.Repeat).Scan(&id)
	if err != nil {
		return Schedule{}, mapError(err)
	}
	return q.GetSchedule(ctx, s.StreamID, id)
}

// UpdateSchedule stores the changeable fields.
func (q Queries) UpdateSchedule(ctx context.Context, s Schedule) error {
	return affected(q.db.Exec(ctx,
		`UPDATE schedules SET name = $3, playlist_id = $4, priority = $5, enabled = $6, weekdays = $7,
		 start_minute = $8, end_minute = $9, from_date = $10, to_date = $11, from_start = $12, repeat = $13,
		 updated_at = now() WHERE stream_id = $1 AND id = $2`,
		s.StreamID, s.ID, s.Name, s.PlaylistID, s.Priority, s.Enabled, days(s.Weekdays), s.StartMinute,
		s.EndMinute, s.FromDate, s.ToDate, s.FromStart, s.Repeat))
}

// DeleteSchedule removes a schedule.
func (q Queries) DeleteSchedule(ctx context.Context, stream, id uuid.UUID) error {
	return affected(q.db.Exec(ctx, "DELETE FROM schedules WHERE stream_id = $1 AND id = $2", stream, id))
}

// Inserts returns the inserts of a stream, oldest first.
func (q Queries) Inserts(ctx context.Context, stream uuid.UUID) ([]Insert, error) {
	return collect(ctx, q, scanInsert, selectInsert+" WHERE stream_id = $1 ORDER BY created_at, id", stream)
}

// GetInsert returns one insert of a stream.
func (q Queries) GetInsert(ctx context.Context, stream, id uuid.UUID) (Insert, error) {
	return scanInsert(q.db.QueryRow(ctx, selectInsert+" WHERE stream_id = $1 AND id = $2", stream, id))
}

// CreateInsert stores a new insert.
func (q Queries) CreateInsert(ctx context.Context, i Insert) (Insert, error) {
	var id uuid.UUID
	err := q.db.QueryRow(ctx,
		`INSERT INTO inserts (stream_id, name, playlist_id, priority, enabled, weekdays, start_minute,
		 end_minute, from_date, to_date, count, every_minutes, every_songs, at_minutes)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) RETURNING id`,
		i.StreamID, i.Name, i.PlaylistID, i.Priority, i.Enabled, days(i.Weekdays), i.StartMinute, i.EndMinute,
		i.FromDate, i.ToDate, i.Count, i.EveryMinutes, i.EverySongs, minutes(i.AtMinutes)).Scan(&id)
	if err != nil {
		return Insert{}, mapError(err)
	}
	return q.GetInsert(ctx, i.StreamID, id)
}

// UpdateInsert stores the changeable fields.
func (q Queries) UpdateInsert(ctx context.Context, i Insert) error {
	return affected(q.db.Exec(ctx,
		`UPDATE inserts SET name = $3, playlist_id = $4, priority = $5, enabled = $6, weekdays = $7,
		 start_minute = $8, end_minute = $9, from_date = $10, to_date = $11, count = $12, every_minutes = $13,
		 every_songs = $14, at_minutes = $15, updated_at = now() WHERE stream_id = $1 AND id = $2`,
		i.StreamID, i.ID, i.Name, i.PlaylistID, i.Priority, i.Enabled, days(i.Weekdays), i.StartMinute,
		i.EndMinute, i.FromDate, i.ToDate, i.Count, i.EveryMinutes, i.EverySongs, minutes(i.AtMinutes)))
}

// DeleteInsert removes an insert.
func (q Queries) DeleteInsert(ctx context.Context, stream, id uuid.UUID) error {
	return affected(q.db.Exec(ctx, "DELETE FROM inserts WHERE stream_id = $1 AND id = $2", stream, id))
}

// days and minutes adapt the lists to the columns.
func days(list []int) []int {
	if list == nil {
		return []int{}
	}
	return list
}

func minutes(list []int) []int {
	if len(list) == 0 {
		return nil
	}
	return list
}

// Programme is everything the AutoDJ of a stream decides by.
type Programme struct {
	Schedules []Schedule
	Inserts   []Insert
	// DefaultPlaylist plays on streams without an own base playlist.
	DefaultPlaylist uuid.UUID
}

// GetProgramme reads the rules of a stream.
func (q Queries) GetProgramme(ctx context.Context, stream uuid.UUID) (Programme, error) {
	var p Programme
	var err error
	if p.Schedules, err = q.Schedules(ctx, stream); err != nil {
		return p, err
	}
	if p.Inserts, err = q.Inserts(ctx, stream); err != nil {
		return p, err
	}
	p.DefaultPlaylist, err = q.DefaultPlaylist(ctx)
	return p, err
}

// DefaultPlaylist returns the ID of the default playlist.
func (q Queries) DefaultPlaylist(ctx context.Context) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.db.QueryRow(ctx, "SELECT id FROM playlists WHERE is_default").Scan(&id)
	return id, mapError(err)
}

// ScheduleState is the run of a schedule that starts over or plays only once.
type ScheduleState struct {
	ScheduleID uuid.UUID
	// Day the run started, at midnight UTC.
	Day         time.Time
	PlaylistID  uuid.UUID
	StartMinute int
	ItemID      uuid.UUID
	Position    int
	// Done counts the entries the run has passed.
	Done int
}

// ScheduleStates returns the runs of the schedules of a stream.
func (q Queries) ScheduleStates(ctx context.Context, stream uuid.UUID) (map[uuid.UUID]ScheduleState, error) {
	list, err := collect(ctx, q, func(row pgx.Row) (ScheduleState, error) {
		var s ScheduleState
		err := row.Scan(&s.ScheduleID, &s.Day, &s.PlaylistID, &s.StartMinute, &s.ItemID, &s.Position, &s.Done)
		return s, mapError(err)
	}, `SELECT st.schedule_id, st.day, st.playlist_id, st.start_minute, st.item_id, st.position, st.done FROM schedule_state st
		JOIN schedules s ON s.id = st.schedule_id WHERE s.stream_id = $1`, stream)
	if err != nil {
		return nil, err
	}
	states := map[uuid.UUID]ScheduleState{}
	for _, s := range list {
		states[s.ScheduleID] = s
	}
	return states, nil
}

// SaveScheduleState stores a run.
func (q Queries) SaveScheduleState(ctx context.Context, s ScheduleState) error {
	_, err := q.db.Exec(ctx,
		`INSERT INTO schedule_state (schedule_id, day, playlist_id, start_minute, item_id, position, done)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)
		 ON CONFLICT (schedule_id) DO UPDATE SET day = $2, playlist_id = $3, start_minute = $4, item_id = $5,
		 position = $6, done = $7`,
		s.ScheduleID, s.Day.Format(Day), s.PlaylistID, s.StartMinute, s.ItemID, s.Position, s.Done)
	return mapError(err)
}

// InsertState is what an insert counted since it ran the last time.
type InsertState struct {
	InsertID uuid.UUID
	Since    time.Time
	Songs    int
	// ServedMark is the fixed minute it ran for last.
	ServedMark *time.Time
	// ItemID and Position are the place in a playlist that plays in order.
	ItemID   *uuid.UUID
	Position int
}

// InsertStates returns the counters of the inserts of a stream.
func (q Queries) InsertStates(ctx context.Context, stream uuid.UUID) (map[uuid.UUID]InsertState, error) {
	list, err := collect(ctx, q, func(row pgx.Row) (InsertState, error) {
		var s InsertState
		err := row.Scan(&s.InsertID, &s.Since, &s.Songs, &s.ServedMark, &s.ItemID, &s.Position)
		return s, mapError(err)
	}, `SELECT st.insert_id, st.since, st.songs, st.served_mark, st.item_id, st.position FROM insert_state st
		JOIN inserts i ON i.id = st.insert_id WHERE i.stream_id = $1`, stream)
	if err != nil {
		return nil, err
	}
	states := map[uuid.UUID]InsertState{}
	for _, s := range list {
		states[s.InsertID] = s
	}
	return states, nil
}

// SaveInsertState stores the counters of an insert. It does nothing if the
// insert is gone.
func (q Queries) SaveInsertState(ctx context.Context, s InsertState) error {
	_, err := q.db.Exec(ctx,
		`INSERT INTO insert_state (insert_id, since, songs, served_mark, item_id, position)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 ON CONFLICT (insert_id) DO UPDATE SET since = $2, songs = $3, served_mark = $4, item_id = $5, position = $6`,
		s.InsertID, s.Since, s.Songs, s.ServedMark, s.ItemID, s.Position)
	if err = mapError(err); errors.Is(err, ErrInvalid) {
		return nil
	}
	return err
}
