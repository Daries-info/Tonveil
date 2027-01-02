package storage

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Category groups titles; a title may be in several.
type Category struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Count int       `json:"-"`
	// IsDefault marks the category new music goes into; it cannot be deleted.
	IsDefault bool `json:"-"`
}

const selectCategory = `SELECT c.id, c.name, (SELECT count(*) FROM media_categories mc
	JOIN media m ON m.id = mc.media_id WHERE mc.category_id = c.id AND m.state <> 'removed'),
	c.is_default FROM categories c`

func scanCategory(row pgx.Row) (Category, error) {
	var c Category
	err := row.Scan(&c.ID, &c.Name, &c.Count, &c.IsDefault)
	return c, mapError(err)
}

// ListCategories returns all categories.
func (q Queries) ListCategories(ctx context.Context) ([]Category, error) {
	return collect(ctx, q, scanCategory, selectCategory+" ORDER BY lower(c.name)")
}

// GetCategory returns one category.
func (q Queries) GetCategory(ctx context.Context, id uuid.UUID) (Category, error) {
	return scanCategory(q.db.QueryRow(ctx, selectCategory+" WHERE c.id = $1", id))
}

// CreateCategory creates a category.
func (q Queries) CreateCategory(ctx context.Context, name string) (Category, error) {
	var id uuid.UUID
	if err := q.db.QueryRow(ctx, "INSERT INTO categories (name) VALUES ($1) RETURNING id", name).Scan(&id); err != nil {
		return Category{}, mapError(err)
	}
	return q.GetCategory(ctx, id)
}

// RenameCategory changes the name.
func (q Queries) RenameCategory(ctx context.Context, id uuid.UUID, name string) error {
	return affected(q.db.Exec(ctx, "UPDATE categories SET name = $2 WHERE id = $1", id, name))
}

// DeleteCategory removes a category and its assignments.
func (q Queries) DeleteCategory(ctx context.Context, id uuid.UUID) error {
	return affected(q.db.Exec(ctx, "DELETE FROM categories WHERE id = $1", id))
}

// CategoriesExist reports whether every ID is a category; IDs may repeat.
func (q Queries) CategoriesExist(ctx context.Context, ids []uuid.UUID) (bool, error) {
	var missing bool
	err := q.db.QueryRow(ctx,
		"SELECT EXISTS (SELECT unnest($1::uuid[]) EXCEPT SELECT id FROM categories)", ids).Scan(&missing)
	return !missing, mapError(err)
}

// AddToCategory assigns titles; unknown IDs fail. A missing category is
// ErrNotFound, as the caller names it as the target.
func (q Queries) AddToCategory(ctx context.Context, category uuid.UUID, media []uuid.UUID) error {
	_, err := q.db.Exec(ctx,
		`INSERT INTO media_categories (category_id, media_id)
		 SELECT $1, unnest($2::uuid[]) ON CONFLICT DO NOTHING`, category, media)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.ConstraintName == "media_categories_category_id_fkey" {
		return ErrNotFound
	}
	return mapError(err)
}

// RemoveFromCategory removes assignments.
func (q Queries) RemoveFromCategory(ctx context.Context, category uuid.UUID, media []uuid.UUID) error {
	_, err := q.db.Exec(ctx,
		"DELETE FROM media_categories WHERE category_id = $1 AND media_id = ANY($2)", category, media)
	return mapError(err)
}

// SetMediaCategories replaces the categories of a title.
func (q Queries) SetMediaCategories(ctx context.Context, media uuid.UUID, categories []uuid.UUID) error {
	if _, err := q.db.Exec(ctx, "DELETE FROM media_categories WHERE media_id = $1", media); err != nil {
		return mapError(err)
	}
	_, err := q.db.Exec(ctx,
		`INSERT INTO media_categories (media_id, category_id)
		 SELECT $1, unnest($2::uuid[]) ON CONFLICT DO NOTHING`, media, categories)
	return mapError(err)
}

// DefaultCategory returns the ID of the default category.
func (q Queries) DefaultCategory(ctx context.Context) (uuid.UUID, error) {
	var id uuid.UUID
	err := q.db.QueryRow(ctx, "SELECT id FROM categories WHERE is_default").Scan(&id)
	return id, mapError(err)
}

// AddToDefaultCategory puts a title into the default category.
func (q Queries) AddToDefaultCategory(ctx context.Context, media uuid.UUID) error {
	_, err := q.db.Exec(ctx,
		`INSERT INTO media_categories (media_id, category_id)
		 SELECT $1, id FROM categories WHERE is_default ON CONFLICT DO NOTHING`, media)
	return mapError(err)
}

// RemoveFromDefaultCategory takes a title out of the default category.
func (q Queries) RemoveFromDefaultCategory(ctx context.Context, media uuid.UUID) error {
	_, err := q.db.Exec(ctx,
		`DELETE FROM media_categories WHERE media_id = $1
		 AND category_id IN (SELECT id FROM categories WHERE is_default)`, media)
	return mapError(err)
}

// Levels of the rotation. Without a plan a title has level low.
const (
	LevelLow    = "low"
	LevelMedium = "medium"
	LevelHigh   = "high"
)

// Day is a calendar day as year-month-day.
const Day = time.DateOnly

// PlanRange gives a title a level for the days From to To, both included.
type PlanRange struct {
	From  time.Time
	To    time.Time
	Level string
}

func scanRange(row pgx.Row) (PlanRange, error) {
	var r PlanRange
	err := row.Scan(&r.From, &r.To, &r.Level)
	return r, mapError(err)
}

// RotationPlan returns the ranges of a title from the given day on.
func (q Queries) RotationPlan(ctx context.Context, media uuid.UUID, from time.Time) ([]PlanRange, error) {
	return collect(ctx, q, scanRange,
		"SELECT from_day, to_day, level FROM rotation_plan WHERE media_id = $1 AND to_day >= $2 ORDER BY from_day",
		media, from.Format(Day))
}

// SetRotationPlan replaces all ranges of a title that reach into the time from
// the day start on. Ranges before start are shortened, not removed.
func (q Queries) SetRotationPlan(ctx context.Context, media uuid.UUID, start time.Time, ranges []PlanRange) error {
	day := start.Format(Day)
	before := start.AddDate(0, 0, -1).Format(Day)
	if _, err := q.db.Exec(ctx, "DELETE FROM rotation_plan WHERE media_id = $1 AND from_day >= $2", media, day); err != nil {
		return mapError(err)
	}
	if _, err := q.db.Exec(ctx,
		"UPDATE rotation_plan SET to_day = $3 WHERE media_id = $1 AND to_day >= $2", media, day, before); err != nil {
		return mapError(err)
	}
	for _, r := range ranges {
		if err := q.insertRange(ctx, media, r); err != nil {
			return err
		}
	}
	return nil
}

// SetRotationDay gives one day of a title a level, splitting the range that
// holds it. Level low removes the day from the plan.
func (q Queries) SetRotationDay(ctx context.Context, media uuid.UUID, day time.Time, level string) error {
	ranges, err := collect(ctx, q, scanRange,
		"SELECT from_day, to_day, level FROM rotation_plan WHERE media_id = $1 AND from_day <= $2 AND to_day >= $2",
		media, day.Format(Day))
	if err != nil {
		return err
	}
	for _, r := range ranges {
		if _, err := q.db.Exec(ctx, "DELETE FROM rotation_plan WHERE media_id = $1 AND from_day = $2",
			media, r.From.Format(Day)); err != nil {
			return mapError(err)
		}
		if r.From.Before(day) {
			if err := q.insertRange(ctx, media, PlanRange{From: r.From, To: day.AddDate(0, 0, -1), Level: r.Level}); err != nil {
				return err
			}
		}
		if r.To.After(day) {
			if err := q.insertRange(ctx, media, PlanRange{From: day.AddDate(0, 0, 1), To: r.To, Level: r.Level}); err != nil {
				return err
			}
		}
	}
	if level == LevelLow {
		return nil
	}
	return q.insertRange(ctx, media, PlanRange{From: day, To: day, Level: level})
}

func (q Queries) insertRange(ctx context.Context, media uuid.UUID, r PlanRange) error {
	_, err := q.db.Exec(ctx,
		"INSERT INTO rotation_plan (media_id, from_day, to_day, level) VALUES ($1, $2, $3, $4)",
		media, r.From.Format(Day), r.To.Format(Day), r.Level)
	return mapError(err)
}

// LevelsOn returns the levels of titles that are not low on the given day.
func (q Queries) LevelsOn(ctx context.Context, day time.Time, media []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := q.db.Query(ctx,
		`SELECT media_id, level FROM rotation_plan
		 WHERE from_day <= $1 AND to_day >= $1 AND media_id = ANY($2)`, day.Format(Day), media)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	levels := map[uuid.UUID]string{}
	for rows.Next() {
		var id uuid.UUID
		var level string
		if err := rows.Scan(&id, &level); err != nil {
			return nil, mapError(err)
		}
		levels[id] = level
	}
	return levels, mapError(rows.Err())
}
