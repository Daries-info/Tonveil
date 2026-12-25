package storage

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ImportFolder is a directory below the media root that is emptied into the
// library.
type ImportFolder struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Path string    `json:"path"`
	// Type and CategoryIDs are given to the titles imported from here.
	Type        string         `json:"type"`
	CategoryIDs []uuid.UUID    `json:"category_ids"`
	LastRunAt   *time.Time     `json:"-"`
	LastResult  map[string]any `json:"-"`
	CreatedAt   time.Time      `json:"-"`
}

const selectImportFolder = `SELECT f.id, f.name, f.path, f.type,
	ARRAY(SELECT c.category_id FROM import_folder_categories c WHERE c.folder_id = f.id ORDER BY c.category_id),
	f.last_run_at, f.last_result, f.created_at
	FROM import_folders f`

func scanImportFolder(row pgx.Row) (ImportFolder, error) {
	var f ImportFolder
	err := row.Scan(&f.ID, &f.Name, &f.Path, &f.Type, &f.CategoryIDs, &f.LastRunAt, &f.LastResult, &f.CreatedAt)
	return f, mapError(err)
}

// ListImportFolders returns all import folders.
func (q Queries) ListImportFolders(ctx context.Context) ([]ImportFolder, error) {
	return collect(ctx, q, scanImportFolder, selectImportFolder+" ORDER BY f.created_at, f.id")
}

// GetImportFolder returns one import folder.
func (q Queries) GetImportFolder(ctx context.Context, id uuid.UUID) (ImportFolder, error) {
	return scanImportFolder(q.db.QueryRow(ctx, selectImportFolder+" WHERE f.id = $1", id))
}

// CreateImportFolder stores a new folder; f.ID is set by the caller. Must run
// in a transaction.
func (q Queries) CreateImportFolder(ctx context.Context, f ImportFolder) (ImportFolder, error) {
	_, err := q.db.Exec(ctx, "INSERT INTO import_folders (id, name, path, type) VALUES ($1, $2, $3, $4)",
		f.ID, f.Name, f.Path, f.Type)
	if err != nil {
		return ImportFolder{}, mapError(err)
	}
	if err := q.setFolderCategories(ctx, f.ID, f.CategoryIDs); err != nil {
		return ImportFolder{}, err
	}
	return q.GetImportFolder(ctx, f.ID)
}

// UpdateImportFolder stores the changeable fields. Must run in a transaction.
func (q Queries) UpdateImportFolder(ctx context.Context, f ImportFolder) (ImportFolder, error) {
	err := affected(q.db.Exec(ctx,
		"UPDATE import_folders SET name = $2, path = $3, type = $4, updated_at = now() WHERE id = $1",
		f.ID, f.Name, f.Path, f.Type))
	if err != nil {
		return ImportFolder{}, err
	}
	if err := q.setFolderCategories(ctx, f.ID, f.CategoryIDs); err != nil {
		return ImportFolder{}, err
	}
	return q.GetImportFolder(ctx, f.ID)
}

func (q Queries) setFolderCategories(ctx context.Context, folder uuid.UUID, categories []uuid.UUID) error {
	if _, err := q.db.Exec(ctx, "DELETE FROM import_folder_categories WHERE folder_id = $1", folder); err != nil {
		return mapError(err)
	}
	_, err := q.db.Exec(ctx,
		`INSERT INTO import_folder_categories (folder_id, category_id)
		 SELECT $1, unnest($2::uuid[]) ON CONFLICT DO NOTHING`, folder, categories)
	return mapError(err)
}

// DeleteImportFolder removes a folder; its files stay.
func (q Queries) DeleteImportFolder(ctx context.Context, id uuid.UUID) error {
	return affected(q.db.Exec(ctx, "DELETE FROM import_folders WHERE id = $1", id))
}

// SaveImportResult records the result of a run.
func (q Queries) SaveImportResult(ctx context.Context, id uuid.UUID, result map[string]any) error {
	return affected(q.db.Exec(ctx,
		"UPDATE import_folders SET last_run_at = now(), last_result = $2 WHERE id = $1", id, result))
}
