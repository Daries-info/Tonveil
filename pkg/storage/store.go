// Package storage is the access to PostgreSQL.
package storage

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

//go:embed migrations/*.sql
var migrations embed.FS

var (
	ErrNotFound           = errors.New("not found")
	ErrConflict           = errors.New("entry already exists")
	ErrInvalid            = errors.New("invalid value")
	ErrPortInUse          = errors.New("port in use")
	ErrPortRangeExhausted = errors.New("no free port in range")
	ErrLastAdminKey       = errors.New("last admin key")
)

// Locks held until the end of the transaction.
const (
	lockPorts     int64 = 0x746f6e7665696c01
	lockAdminKeys int64 = 0x746f6e7665696c02
	lockTotals    int64 = 0x746f6e7665696c03
)

type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
}

// Queries runs statements, directly or inside a transaction.
type Queries struct {
	db querier
}

// Store is the database connection.
type Store struct {
	Queries
	pool *pgxpool.Pool
}

// Open connects, waits for the database and migrates the schema.
func Open(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	for attempt := 1; ; attempt++ {
		if err = pool.Ping(ctx); err == nil {
			break
		}
		if attempt >= 30 {
			pool.Close()
			return nil, fmt.Errorf("database not reachable: %w", err)
		}
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("migration: %w", err)
	}
	return &Store{Queries: Queries{db: pool}, pool: pool}, nil
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, files)
	if err != nil {
		return err
	}
	_, err = provider.Up(ctx)
	return err
}

// Close closes all connections.
func (s *Store) Close() { s.pool.Close() }

// Ping checks that the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// InTx runs fn in a transaction; an error rolls everything back.
func (s *Store) InTx(ctx context.Context, fn func(Queries) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return fn(Queries{db: tx})
	})
}

func (q Queries) lock(ctx context.Context, id int64) error {
	_, err := q.db.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", id)
	return err
}

// unknownReferences are the request fields behind the foreign keys a caller can
// get wrong: an entry which was never there or has just been deleted.
var unknownReferences = map[string]string{
	"api_key_streams_stream_id_fkey":            "stream_ids",
	"import_folder_categories_category_id_fkey": "category_ids",
	"media_categories_category_id_fkey":         "category_ids",
	"playlist_categories_category_id_fkey":      "category_ids",
	"playlists_stream_id_fkey":                  "stream_id",
}

// mapError translates database errors into the errors of this package.
func mapError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "22021", "22P05": // e.g. a NUL character in a text
			return i18n.NewError(ErrInvalid, i18n.ErrValidation)
		case "23505":
			return ErrConflict
		case "23503":
			if field, ok := unknownReferences[pgErr.ConstraintName]; ok {
				return i18n.NewError(ErrInvalid, i18n.ErrUnknownReference, field).With(
					map[string]any{"field": field, "rule": "unknown"})
			}
			fallthrough
		case "23514":
			return i18n.NewError(ErrInvalid, i18n.ErrInvalidConstraint, pgErr.ConstraintName)
		}
	}
	return err
}

// affected returns ErrNotFound when no row was touched.
func affected(tag pgconn.CommandTag, err error) error {
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// IsSuperuser reports whether the database user may do everything, including
// running programs on the database server.
func (q Queries) IsSuperuser(ctx context.Context) (super bool, err error) {
	err = q.db.QueryRow(ctx, "SELECT current_setting('is_superuser') = 'on'").Scan(&super)
	return super, err
}
