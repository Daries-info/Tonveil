package storage

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Backup is the configuration and the last run of the backup.
type Backup struct {
	InstallationID uuid.UUID
	// Settings is owned by the backup package.
	Settings json.RawMessage
	// TargetPassword and TargetKey log in to the target.
	TargetPassword, TargetKey string
	KeyID                     string
	PublicKey                 string
	WrappedKey                []byte
	ScheduledAt               *time.Time
	StartedAt                 *time.Time
	FinishedAt                *time.Time
	Status                    string
	Error                     string
	Snapshot                  string
	Warnings                  []string
}

// GetBackup returns the backup; ok is false if none is configured.
func (q Queries) GetBackup(ctx context.Context) (Backup, bool, error) {
	var b Backup
	err := q.db.QueryRow(ctx,
		`SELECT installation_id, settings, key_id, public_key, wrapped_key, scheduled_at, last_started_at,
		 last_finished_at, last_status, last_error, last_snapshot, last_warnings,
		 coalesce(s.password, ''), coalesce(s.private_key, '')
		 FROM backup LEFT JOIN backup_secret s USING (id)`).
		Scan(&b.InstallationID, &b.Settings, &b.KeyID, &b.PublicKey, &b.WrappedKey, &b.ScheduledAt, &b.StartedAt,
			&b.FinishedAt, &b.Status, &b.Error, &b.Snapshot, &b.Warnings,
			&b.TargetPassword, &b.TargetKey)
	if errors.Is(mapError(err), ErrNotFound) {
		return b, false, nil
	}
	return b, err == nil, mapError(err)
}

// SaveBackupConfig stores the configuration; the last run stays.
func (q Queries) SaveBackupConfig(ctx context.Context, b Backup) error {
	_, err := q.db.Exec(ctx,
		`INSERT INTO backup (installation_id, settings, key_id, public_key, wrapped_key, scheduled_at)
		 VALUES ($1, $2, $3, $4, $5, $6)
		 ON CONFLICT (id) DO UPDATE SET installation_id = $1, settings = $2, key_id = $3, public_key = $4,
		 wrapped_key = $5, scheduled_at = $6`,
		b.InstallationID, b.Settings, b.KeyID, b.PublicKey, b.WrappedKey, b.ScheduledAt)
	if err != nil {
		return mapError(err)
	}
	_, err = q.db.Exec(ctx,
		`INSERT INTO backup_secret (password, private_key) VALUES ($1, $2)
		 ON CONFLICT (id) DO UPDATE SET password = $1, private_key = $2`, b.TargetPassword, b.TargetKey)
	return mapError(err)
}

// SetBackupScheduled notes the time of the schedule that is served.
func (q Queries) SetBackupScheduled(ctx context.Context, at *time.Time) error {
	_, err := q.db.Exec(ctx, "UPDATE backup SET scheduled_at = $1", at)
	return mapError(err)
}

// SetBackupWrappedKey replaces the wrapped key of the given pair.
func (q Queries) SetBackupWrappedKey(ctx context.Context, keyID string, wrapped []byte) error {
	_, err := q.db.Exec(ctx, "UPDATE backup SET wrapped_key = $2 WHERE key_id = $1", keyID, wrapped)
	return mapError(err)
}

// SetBackupStarted notes that a run began.
func (q Queries) SetBackupStarted(ctx context.Context, at time.Time) error {
	_, err := q.db.Exec(ctx, "UPDATE backup SET last_started_at = $1", at)
	return mapError(err)
}

// SetBackupFinished stores the result of a run. A failed one keeps the name of
// the last snapshot.
func (q Queries) SetBackupFinished(ctx context.Context, at time.Time, status, message, snapshot string,
	warnings []string) error {
	if warnings == nil {
		warnings = []string{}
	}
	_, err := q.db.Exec(ctx,
		`UPDATE backup SET last_finished_at = $1, last_status = $2, last_error = $3,
		 last_snapshot = coalesce(nullif($4, ''), last_snapshot), last_warnings = $5`,
		at, status, message, snapshot, warnings)
	return mapError(err)
}

// RestoredBackup adjusts the configuration of a restored database: the
// schedule is off and the server counts as a new installation, so a trial
// never writes over the snapshots of the original. The snapshot was taken
// during a run, which would look interrupted here, so the runs are forgotten.
func (q Queries) RestoredBackup(ctx context.Context) error {
	_, err := q.db.Exec(ctx,
		`UPDATE backup SET settings = jsonb_set(settings, '{schedule,frequency}', '"off"'),
		 installation_id = gen_random_uuid(), scheduled_at = NULL,
		 last_started_at = NULL, last_finished_at = NULL, last_status = '', last_error = '',
		 last_snapshot = '', last_warnings = '{}'`)
	return mapError(err)
}

// ClearResumeAll forgets where all streams were.
func (q Queries) ClearResumeAll(ctx context.Context) error {
	_, err := q.db.Exec(ctx, "DELETE FROM autodj_state")
	return mapError(err)
}

// BackupMedia is what a backup needs to know about a title.
type BackupMedia struct {
	ID         uuid.UUID
	LocationID uuid.UUID
	Path       string
	Size       int64
	ModifiedAt time.Time
	Checksum   []byte
	Type       string
	State      string
}

// BackupMediaList returns all titles, removed ones included.
func (q Queries) BackupMediaList(ctx context.Context) ([]BackupMedia, error) {
	return collect(ctx, q, func(row pgx.Row) (BackupMedia, error) {
		var m BackupMedia
		err := row.Scan(&m.ID, &m.LocationID, &m.Path, &m.Size, &m.ModifiedAt, &m.Checksum, &m.Type, &m.State)
		return m, err
	}, "SELECT id, location_id, path, size, modified_at, checksum, type, state FROM media ORDER BY created_at, id")
}

// SchemaVersion is that of the database.
func (q Queries) SchemaVersion(ctx context.Context) (int64, error) {
	var version int64
	err := q.db.QueryRow(ctx, "SELECT max(version_id) FROM goose_db_version WHERE is_applied").Scan(&version)
	return version, mapError(err)
}

// LatestSchema is the newest version this program knows.
func LatestSchema() int64 {
	var latest int64
	files, _ := fs.Glob(migrations, "migrations/*.sql")
	for _, name := range files {
		number, _, _ := strings.Cut(strings.TrimPrefix(name, "migrations/"), "_")
		if version, err := strconv.ParseInt(number, 10, 64); err == nil {
			latest = max(latest, version)
		}
	}
	return latest
}

// InSnapshot runs fn in a read-only transaction whose view of the database
// another program can share under the given id while fn runs.
func (s *Store) InSnapshot(ctx context.Context, fn func(q Queries, id string) error) error {
	options := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	return pgx.BeginTxFunc(ctx, s.pool, options, func(tx pgx.Tx) error {
		var id string
		if err := tx.QueryRow(ctx, "SELECT pg_export_snapshot()").Scan(&id); err != nil {
			return mapError(err)
		}
		return fn(Queries{db: tx}, id)
	})
}
