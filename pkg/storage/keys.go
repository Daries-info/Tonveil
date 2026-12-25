package storage

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// RoleAdmin is the role with all permissions.
const RoleAdmin = "admin"

// APIKey is an API key without its secret.
type APIKey struct {
	ID         uuid.UUID   `json:"id"`
	Name       string      `json:"name"`
	Role       string      `json:"role"`
	Prefix     string      `json:"prefix"`
	AllStreams bool        `json:"all_streams"`
	StreamIDs  []uuid.UUID `json:"stream_ids"`
	ExpiresAt  *time.Time  `json:"expires_at"`
	RevokedAt  *time.Time  `json:"revoked_at"`
	LastUsedAt *time.Time  `json:"-"`
	CreatedAt  time.Time   `json:"-"`
}

// Active reports whether the key is valid at the given time.
func (k APIKey) Active(now time.Time) bool {
	return k.RevokedAt == nil && (k.ExpiresAt == nil || now.Before(*k.ExpiresAt))
}

const selectKey = `SELECT k.id, k.name, k.role, k.prefix, k.all_streams,
	ARRAY(SELECT a.stream_id FROM api_key_streams a WHERE a.key_id = k.id ORDER BY a.stream_id),
	k.expires_at, k.revoked_at, k.last_used_at, k.created_at
	FROM api_keys k`

func scanKey(row pgx.Row) (APIKey, error) {
	var k APIKey
	err := row.Scan(&k.ID, &k.Name, &k.Role, &k.Prefix, &k.AllStreams, &k.StreamIDs,
		&k.ExpiresAt, &k.RevokedAt, &k.LastUsedAt, &k.CreatedAt)
	return k, mapError(err)
}

// ListKeys returns all keys, revoked ones included.
func (q Queries) ListKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := q.db.Query(ctx, selectKey+" ORDER BY k.created_at, k.id")
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	keys := []APIKey{}
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, mapError(rows.Err())
}

// GetKey returns one key.
func (q Queries) GetKey(ctx context.Context, id uuid.UUID) (APIKey, error) {
	return scanKey(q.db.QueryRow(ctx, selectKey+" WHERE k.id = $1", id))
}

// KeyBySecretHash finds the key belonging to a secret.
func (q Queries) KeyBySecretHash(ctx context.Context, hash []byte) (APIKey, error) {
	return scanKey(q.db.QueryRow(ctx, selectKey+" WHERE k.secret_hash = $1", hash))
}

// InsertKey creates a key with its stream restriction.
func (q Queries) InsertKey(ctx context.Context, k APIKey, hash []byte) (APIKey, error) {
	var id uuid.UUID
	err := q.db.QueryRow(ctx,
		`INSERT INTO api_keys (name, role, prefix, secret_hash, all_streams, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		k.Name, k.Role, k.Prefix, hash, k.AllStreams, k.ExpiresAt).Scan(&id)
	if err != nil {
		return APIKey{}, mapError(err)
	}
	for _, streamID := range k.StreamIDs {
		if _, err := q.db.Exec(ctx,
			`INSERT INTO api_key_streams (key_id, stream_id) VALUES ($1, $2)
			 ON CONFLICT DO NOTHING`, id, streamID); err != nil {
			return APIKey{}, mapError(err)
		}
	}
	return q.GetKey(ctx, id)
}

// RevokeKey revokes a key. Must run in a transaction.
// The last active admin key and the last one without expiry stay.
func (q Queries) RevokeKey(ctx context.Context, id uuid.UUID) (APIKey, error) {
	if err := q.lock(ctx, lockAdminKeys); err != nil {
		return APIKey{}, err
	}
	k, err := q.GetKey(ctx, id)
	if err != nil {
		return APIKey{}, err
	}
	if k.RevokedAt != nil {
		return APIKey{}, ErrNotFound
	}
	if k.Role == RoleAdmin && k.Active(time.Now()) {
		var others, permanent int
		err := q.db.QueryRow(ctx,
			`SELECT count(*), count(*) FILTER (WHERE expires_at IS NULL)
			 FROM api_keys
			 WHERE role = 'admin' AND id <> $1 AND revoked_at IS NULL
			   AND (expires_at IS NULL OR expires_at > now())`, id).Scan(&others, &permanent)
		if err != nil {
			return APIKey{}, mapError(err)
		}
		if others == 0 || (k.ExpiresAt == nil && permanent == 0) {
			return APIKey{}, ErrLastAdminKey
		}
	}
	if err := affected(q.db.Exec(ctx, "UPDATE api_keys SET revoked_at = now() WHERE id = $1", id)); err != nil {
		return APIKey{}, err
	}
	return q.GetKey(ctx, id)
}

// ActiveAdminExists reports whether the database holds a valid admin key.
func (q Queries) ActiveAdminExists(ctx context.Context) (bool, error) {
	var exists bool
	err := q.db.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM api_keys WHERE role = 'admin' AND revoked_at IS NULL
		 AND (expires_at IS NULL OR expires_at > now()))`).Scan(&exists)
	return exists, mapError(err)
}

// TouchKey records that a key was used, at most once a minute.
func (q Queries) TouchKey(ctx context.Context, id uuid.UUID) error {
	_, err := q.db.Exec(ctx,
		`UPDATE api_keys SET last_used_at = now() WHERE id = $1
		 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')`, id)
	return mapError(err)
}
