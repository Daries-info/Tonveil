package storage

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DJ is a DJ account.
type DJ struct {
	ID           uuid.UUID   `json:"id"`
	Username     string      `json:"username"`
	DisplayName  string      `json:"display_name"`
	PasswordHash string      `json:"-"`
	Enabled      bool        `json:"enabled"`
	StreamIDs    []uuid.UUID `json:"stream_ids"`
	CreatedAt    time.Time   `json:"-"`
	UpdatedAt    time.Time   `json:"-"`
}

const selectDJ = `SELECT d.id, d.username, d.display_name, d.password_hash, d.enabled,
	ARRAY(SELECT a.stream_id FROM dj_stream_access a WHERE a.dj_id = d.id ORDER BY a.stream_id),
	d.created_at, d.updated_at
	FROM dj_accounts d`

func scanDJ(row pgx.Row) (DJ, error) {
	var d DJ
	err := row.Scan(&d.ID, &d.Username, &d.DisplayName, &d.PasswordHash, &d.Enabled,
		&d.StreamIDs, &d.CreatedAt, &d.UpdatedAt)
	return d, mapError(err)
}

// ListDJs returns all DJs, or with streamID != nil those of one stream.
func (q Queries) ListDJs(ctx context.Context, streamID *uuid.UUID) ([]DJ, error) {
	rows, err := q.db.Query(ctx, selectDJ+` WHERE $1::uuid IS NULL OR EXISTS (
		SELECT 1 FROM dj_stream_access a WHERE a.dj_id = d.id AND a.stream_id = $1)
		ORDER BY lower(d.username)`, streamID)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	djs := []DJ{}
	for rows.Next() {
		d, err := scanDJ(rows)
		if err != nil {
			return nil, err
		}
		djs = append(djs, d)
	}
	return djs, mapError(rows.Err())
}

// GetDJ returns one account.
func (q Queries) GetDJ(ctx context.Context, id uuid.UUID) (DJ, error) {
	return scanDJ(q.db.QueryRow(ctx, selectDJ+" WHERE d.id = $1", id))
}

// DJByUsername returns the account with this name, ignoring case.
func (q Queries) DJByUsername(ctx context.Context, username string) (DJ, error) {
	return scanDJ(q.db.QueryRow(ctx, selectDJ+" WHERE lower(d.username) = lower($1)", username))
}

// CreateDJ creates an account.
func (q Queries) CreateDJ(ctx context.Context, d DJ) (DJ, error) {
	var id uuid.UUID
	err := q.db.QueryRow(ctx,
		`INSERT INTO dj_accounts (username, display_name, password_hash, enabled)
		 VALUES ($1, $2, $3, $4) RETURNING id`,
		d.Username, d.DisplayName, d.PasswordHash, d.Enabled).Scan(&id)
	if err != nil {
		return DJ{}, mapError(err)
	}
	return q.GetDJ(ctx, id)
}

// UpdateDJ stores the fields of an account.
func (q Queries) UpdateDJ(ctx context.Context, d DJ) (DJ, error) {
	err := affected(q.db.Exec(ctx,
		`UPDATE dj_accounts SET username = $2, display_name = $3, password_hash = $4,
		 enabled = $5, updated_at = now() WHERE id = $1`,
		d.ID, d.Username, d.DisplayName, d.PasswordHash, d.Enabled))
	if err != nil {
		return DJ{}, err
	}
	return q.GetDJ(ctx, d.ID)
}

// LockDJ locks an account until the end of the transaction.
func (q Queries) LockDJ(ctx context.Context, id uuid.UUID) (DJ, error) {
	var found uuid.UUID
	if err := q.db.QueryRow(ctx, "SELECT id FROM dj_accounts WHERE id = $1 FOR UPDATE", id).Scan(&found); err != nil {
		return DJ{}, mapError(err)
	}
	return q.GetDJ(ctx, id)
}

// DeleteDJ removes an account.
func (q Queries) DeleteDJ(ctx context.Context, id uuid.UUID) error {
	return affected(q.db.Exec(ctx, "DELETE FROM dj_accounts WHERE id = $1", id))
}

// GrantDJ allows a DJ on a stream; changed is false if that was already so.
func (q Queries) GrantDJ(ctx context.Context, streamID, djID uuid.UUID) (changed bool, err error) {
	if _, err := q.GetStream(ctx, streamID); err != nil {
		return false, err
	}
	if _, err := q.GetDJ(ctx, djID); err != nil {
		return false, err
	}
	tag, err := q.db.Exec(ctx,
		`INSERT INTO dj_stream_access (dj_id, stream_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		djID, streamID)
	if err != nil {
		return false, mapError(err)
	}
	return tag.RowsAffected() > 0, nil
}

// RevokeDJ withdraws the access.
func (q Queries) RevokeDJ(ctx context.Context, streamID, djID uuid.UUID) error {
	return affected(q.db.Exec(ctx,
		"DELETE FROM dj_stream_access WHERE stream_id = $1 AND dj_id = $2", streamID, djID))
}
