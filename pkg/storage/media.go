package storage

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Location is a directory below the media root that holds titles. Only the
// server stores files in it.
type Location struct {
	ID           uuid.UUID      `json:"id"`
	Name         string         `json:"name"`
	Path         string         `json:"path"`
	ReserveBytes int64          `json:"reserve_bytes"`
	LastCheckAt  *time.Time     `json:"-"`
	LastCheck    map[string]any `json:"-"`
	CreatedAt    time.Time      `json:"-"`
}

// Media types.
const (
	TypeMusic  = "music"
	TypeJingle = "jingle"
	TypeAd     = "ad"
	TypeOther  = "other"
)

// Media states.
const (
	StatePending = "pending"
	StateReady   = "ready"
	// StateNeedsInfo is an analysed title of music without an artist. It is
	// not played until the artist is filled in.
	StateNeedsInfo = "needs_info"
	StateFailed    = "failed"
	StateMissing   = "missing"
	StateRemoved   = "removed"
)

// Media is one title of the library.
type Media struct {
	ID         uuid.UUID `json:"id"`
	LocationID uuid.UUID `json:"location_id"`
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"-"`
	Checksum   []byte    `json:"-"`
	// AudioHash is the checksum of the audio data alone.
	AudioHash    []byte `json:"-"`
	OriginalName string `json:"original_name"`
	Type         string `json:"type"`
	State        string `json:"state"`
	Title        string `json:"title"`
	Artist       string `json:"artist"`
	Album        string `json:"album"`
	Genre        string `json:"genre"`
	Year         *int   `json:"year"`
	Format       string `json:"format"`
	DurationMS   int    `json:"duration_ms"`
	StartCutMS   *int   `json:"start_cut_ms"`
	EndCutMS     *int   `json:"end_cut_ms"`
	// AudioStartMS and AudioEndMS are the audible part found by the analysis.
	AudioStartMS *int        `json:"audio_start_ms"`
	AudioEndMS   *int        `json:"audio_end_ms"`
	LoudnessLUFS *float64    `json:"loudness_lufs"`
	PeakDB       *float64    `json:"peak_db"`
	Error        string      `json:"error"`
	CategoryIDs  []uuid.UUID `json:"category_ids"`
	// RotationLevel is the level of the plan today (UTC). It is only read.
	RotationLevel string    `json:"-"`
	CreatedAt     time.Time `json:"-"`
	UpdatedAt     time.Time `json:"-"`
}

// StateFor is the state of a title whose file is in place: pending until it
// was analysed, then ready unless a field is missing.
func (m Media) StateFor() string {
	switch {
	case m.AudioStartMS == nil:
		return StatePending
	case len(m.MissingFields()) > 0:
		return StateNeedsInfo
	}
	return StateReady
}

// MissingFields are the fields a title needs before it can be played. Only
// music needs any.
func (m Media) MissingFields() []string {
	if m.Type == TypeMusic && strings.TrimSpace(m.Artist) == "" {
		return []string{"artist"}
	}
	return []string{}
}

const selectLocation = `SELECT id, name, path, reserve_bytes, last_check_at, last_check, created_at
	FROM storage_locations`

func scanLocation(row pgx.Row) (Location, error) {
	var l Location
	err := row.Scan(&l.ID, &l.Name, &l.Path, &l.ReserveBytes, &l.LastCheckAt, &l.LastCheck, &l.CreatedAt)
	return l, mapError(err)
}

// ListLocations returns all storage locations.
func (q Queries) ListLocations(ctx context.Context) ([]Location, error) {
	return collect(ctx, q, scanLocation, selectLocation+" ORDER BY created_at, id")
}

// GetLocation returns one storage location.
func (q Queries) GetLocation(ctx context.Context, id uuid.UUID) (Location, error) {
	return scanLocation(q.db.QueryRow(ctx, selectLocation+" WHERE id = $1", id))
}

// CreateLocation stores a new location; l.ID is set by the caller because it
// is also written into the marker file of the directory.
func (q Queries) CreateLocation(ctx context.Context, l Location) (Location, error) {
	_, err := q.db.Exec(ctx,
		`INSERT INTO storage_locations (id, name, path, reserve_bytes) VALUES ($1, $2, $3, $4)`,
		l.ID, l.Name, l.Path, l.ReserveBytes)
	if err != nil {
		return Location{}, mapError(err)
	}
	return q.GetLocation(ctx, l.ID)
}

// UpdateLocation stores the changeable fields.
func (q Queries) UpdateLocation(ctx context.Context, l Location) error {
	return affected(q.db.Exec(ctx,
		`UPDATE storage_locations SET name = $2, path = $3, reserve_bytes = $4, updated_at = now()
		 WHERE id = $1`, l.ID, l.Name, l.Path, l.ReserveBytes))
}

// DeleteLocation removes a location with all entries of its titles.
func (q Queries) DeleteLocation(ctx context.Context, id uuid.UUID) error {
	return affected(q.db.Exec(ctx, "DELETE FROM storage_locations WHERE id = $1", id))
}

// LocationMediaCount counts the titles of a location that are not removed.
func (q Queries) LocationMediaCount(ctx context.Context, id uuid.UUID) (int, error) {
	var n int
	err := q.db.QueryRow(ctx, "SELECT count(*) FROM media WHERE location_id = $1 AND state <> 'removed'", id).Scan(&n)
	return n, mapError(err)
}

// LockLocation locks a location until the end of the transaction, so no title
// can be added to it.
func (q Queries) LockLocation(ctx context.Context, id uuid.UUID) error {
	var found uuid.UUID
	return mapError(q.db.QueryRow(ctx, "SELECT id FROM storage_locations WHERE id = $1 FOR UPDATE", id).Scan(&found))
}

// SaveCheck records the result of a check.
func (q Queries) SaveCheck(ctx context.Context, id uuid.UUID, result map[string]any) error {
	return affected(q.db.Exec(ctx,
		"UPDATE storage_locations SET last_check_at = now(), last_check = $2 WHERE id = $1", id, result))
}

const selectMedia = `SELECT m.id, m.location_id, m.path, m.size, m.modified_at, m.checksum, m.type, m.state,
	m.title, m.artist, m.album, m.genre, m.year, m.audio_hash, m.original_name, m.format, m.duration_ms, m.start_cut_ms, m.end_cut_ms,
	m.audio_start_ms, m.audio_end_ms, m.loudness_lufs, m.peak_db, m.error,
	ARRAY(SELECT c.category_id FROM media_categories c WHERE c.media_id = m.id ORDER BY c.category_id),
	m.created_at, m.updated_at,
	-- LIMIT: ranges never overlap, but every query of titles would fail if they did
	coalesce((SELECT r.level FROM rotation_plan r WHERE r.media_id = m.id
		AND (now() AT TIME ZONE 'UTC')::date BETWEEN r.from_day AND r.to_day
		ORDER BY r.from_day DESC LIMIT 1), 'low')
	FROM media m`

func scanMedia(row pgx.Row) (Media, error) {
	var m Media
	err := row.Scan(&m.ID, &m.LocationID, &m.Path, &m.Size, &m.ModifiedAt, &m.Checksum, &m.Type, &m.State,
		&m.Title, &m.Artist, &m.Album, &m.Genre, &m.Year, &m.AudioHash, &m.OriginalName, &m.Format, &m.DurationMS, &m.StartCutMS, &m.EndCutMS,
		&m.AudioStartMS, &m.AudioEndMS, &m.LoudnessLUFS, &m.PeakDB, &m.Error, &m.CategoryIDs,
		&m.CreatedAt, &m.UpdatedAt, &m.RotationLevel)
	return m, mapError(err)
}

// MediaFilter selects titles; empty fields do not restrict.
type MediaFilter struct {
	Text       string
	Type       string
	State      string
	CategoryID *uuid.UUID
	// CategoryIDs selects titles which are in any of these.
	CategoryIDs []uuid.UUID
	// NoArtist selects titles without an artist.
	NoArtist bool
	// Sort is one of the Sort constants; anything else sorts by artist.
	Sort   string
	Desc   bool
	Limit  int
	Offset int
}

// Orders of a title list.
const (
	SortArtist   = "artist"
	SortTitle    = "title"
	SortCreated  = "created_at"
	SortDuration = "duration"
)

// mediaOrders are the sort keys of each order; the ID follows as the last one,
// so that pages do not overlap.
var mediaOrders = map[string][]string{
	SortArtist:   {"lower(m.artist)", "lower(m.title)"},
	SortTitle:    {"lower(m.title)", "lower(m.artist)"},
	SortCreated:  {"m.created_at"},
	SortDuration: {"m.duration_ms"},
}

func (f MediaFilter) orderBy() string {
	keys, ok := mediaOrders[f.Sort]
	if !ok {
		keys = mediaOrders[SortArtist]
	}
	keys = append(slices.Clone(keys), "m.id")
	if f.Desc {
		for i := range keys {
			keys[i] += " DESC"
		}
	}
	return " ORDER BY " + strings.Join(keys, ", ")
}

// MediaMatches is how many titles a filter selects and how long they run.
type MediaMatches struct {
	Count      int
	DurationMS int64
}

// SearchMedia returns a page of titles and what all matches add up to. Without
// a state filter, removed titles are left out.
func (q Queries) SearchMedia(ctx context.Context, f MediaFilter) ([]Media, MediaMatches, error) {
	where, args := []string{}, []any{}
	add := func(condition string, value any) {
		args = append(args, value)
		where = append(where, strings.ReplaceAll(condition, "$", "$"+strconv.Itoa(len(args))))
	}
	if f.State != "" {
		add("m.state = $", f.State)
	} else {
		where = append(where, "m.state <> 'removed'")
	}
	if f.Type != "" {
		add("m.type = $", f.Type)
	}
	if f.CategoryID != nil {
		add("EXISTS (SELECT 1 FROM media_categories c WHERE c.media_id = m.id AND c.category_id = $)", *f.CategoryID)
	}
	if len(f.CategoryIDs) > 0 {
		add("EXISTS (SELECT 1 FROM media_categories c WHERE c.media_id = m.id AND c.category_id = ANY($))", f.CategoryIDs)
	}
	if f.NoArtist {
		where = append(where, "btrim(m.artist) = ''")
	}
	if f.Text != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(f.Text)
		add("(m.title ILIKE $ OR m.artist ILIKE $ OR m.album ILIKE $ OR m.path ILIKE $ OR m.original_name ILIKE $)",
			"%"+escaped+"%")
	}
	condition := " WHERE " + strings.Join(where, " AND ")

	var total MediaMatches
	if err := q.db.QueryRow(ctx, "SELECT count(*), coalesce(sum(m.duration_ms), 0) FROM media m"+condition,
		args...).Scan(&total.Count, &total.DurationMS); err != nil {
		return nil, MediaMatches{}, mapError(err)
	}
	args = append(args, f.Limit, f.Offset)
	items, err := collect(ctx, q, scanMedia, selectMedia+condition+
		f.orderBy()+" LIMIT $"+strconv.Itoa(len(args)-1)+
		" OFFSET $"+strconv.Itoa(len(args)), args...)
	return items, total, err
}

// GetMedia returns one title.
func (q Queries) GetMedia(ctx context.Context, id uuid.UUID) (Media, error) {
	return scanMedia(q.db.QueryRow(ctx, selectMedia+" WHERE m.id = $1", id))
}

// MediaByIDs returns the titles with these IDs by ID; unknown ones are absent.
func (q Queries) MediaByIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]Media, error) {
	list, err := collect(ctx, q, scanMedia, selectMedia+" WHERE m.id = ANY($1)", ids)
	if err != nil {
		return nil, err
	}
	media := make(map[uuid.UUID]Media, len(list))
	for _, m := range list {
		media[m.ID] = m
	}
	return media, nil
}

// LockMedia locks a title until the end of the transaction.
func (q Queries) LockMedia(ctx context.Context, id uuid.UUID) (Media, error) {
	var found uuid.UUID
	if err := q.db.QueryRow(ctx, "SELECT id FROM media WHERE id = $1 FOR UPDATE", id).Scan(&found); err != nil {
		return Media{}, mapError(err)
	}
	return q.GetMedia(ctx, id)
}

// MediaByAudioHash returns the title with this audio data.
func (q Queries) MediaByAudioHash(ctx context.Context, hash []byte) (Media, error) {
	return scanMedia(q.db.QueryRow(ctx, selectMedia+" WHERE m.audio_hash = $1", hash))
}

// MediaOfLocation returns all titles of a location.
func (q Queries) MediaOfLocation(ctx context.Context, location uuid.UUID) ([]Media, error) {
	return collect(ctx, q, scanMedia, selectMedia+" WHERE m.location_id = $1 ORDER BY m.path", location)
}

// PendingMedia returns the titles waiting for the analysis, oldest first.
func (q Queries) PendingMedia(ctx context.Context, limit int) ([]Media, error) {
	return collect(ctx, q, scanMedia,
		selectMedia+" WHERE m.state = 'pending' ORDER BY m.updated_at, m.id LIMIT $1", limit)
}

// InsertMedia stores a new title, under m.ID if that is set. A title with the
// same audio data makes it fail with ErrConflict.
func (q Queries) InsertMedia(ctx context.Context, m Media) (Media, error) {
	if m.ID == uuid.Nil {
		m.ID = uuid.New()
	}
	_, err := q.db.Exec(ctx,
		`INSERT INTO media (id, location_id, path, size, modified_at, checksum, audio_hash, original_name, type,
		 state, title, artist, album, genre, year, format, duration_ms)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`,
		m.ID, m.LocationID, m.Path, m.Size, m.ModifiedAt, m.Checksum, m.AudioHash, m.OriginalName, m.Type,
		m.State, m.Title, m.Artist, m.Album, m.Genre, m.Year, m.Format, m.DurationMS)
	if err != nil {
		return Media{}, mapError(err)
	}
	return q.GetMedia(ctx, m.ID)
}

// UpdateMedia stores all fields of a title except categories.
func (q Queries) UpdateMedia(ctx context.Context, m Media) error {
	return affected(q.db.Exec(ctx,
		`UPDATE media SET location_id = $2, path = $3, size = $4, modified_at = $5, checksum = $6, type = $7,
		 state = $8, title = $9, artist = $10, album = $11, genre = $12, year = $13, audio_hash = $14, format = $15,
		 duration_ms = $16, start_cut_ms = $17, end_cut_ms = $18, audio_start_ms = $19, audio_end_ms = $20,
		 loudness_lufs = $21, peak_db = $22, error = $23, original_name = $24, updated_at = now() WHERE id = $1`,
		m.ID, m.LocationID, m.Path, m.Size, m.ModifiedAt, m.Checksum, m.Type, m.State, m.Title, m.Artist, m.Album,
		m.Genre, m.Year, m.AudioHash, m.Format, m.DurationMS, m.StartCutMS, m.EndCutMS, m.AudioStartMS, m.AudioEndMS,
		m.LoudnessLUFS, m.PeakDB, m.Error, m.OriginalName))
}

// SaveAnalysis stores the result of the analysis, unless the file changed or
// the title was removed meanwhile; then state is empty. A ready title of music
// without an artist becomes needs_info: that is decided here, from the row as
// it is now.
func (q Queries) SaveAnalysis(ctx context.Context, m Media) (state string, err error) {
	err = mapError(q.db.QueryRow(ctx,
		`UPDATE media SET state = CASE WHEN $3 = 'ready' AND type = 'music' AND btrim(artist) = ''
		 THEN 'needs_info' ELSE $3 END, duration_ms = $4, audio_start_ms = $5, audio_end_ms = $6,
		 loudness_lufs = $7, peak_db = $8, error = $9, updated_at = now()
		 WHERE id = $1 AND checksum = $2 AND state = 'pending' RETURNING state`,
		m.ID, m.Checksum, m.State, m.DurationMS, m.AudioStartMS, m.AudioEndMS, m.LoudnessLUFS, m.PeakDB, m.Error).
		Scan(&state))
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	return state, err
}

// DeleteMedia removes the entry of a title completely.
func (q Queries) DeleteMedia(ctx context.Context, id uuid.UUID) error {
	return affected(q.db.Exec(ctx, "DELETE FROM media WHERE id = $1", id))
}

// Withdraw takes a title out of playlists, e.g. when it is removed.
func (q Queries) Withdraw(ctx context.Context, id uuid.UUID) error {
	_, err := q.db.Exec(ctx, "DELETE FROM playlist_items WHERE media_id = $1", id)
	return mapError(err)
}

// collect runs a query and scans all rows.
func collect[T any](ctx context.Context, q Queries, scan func(pgx.Row) (T, error), sql string, args ...any) ([]T, error) {
	rows, err := q.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	items := []T{}
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, mapError(rows.Err())
}
