package api

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// usableMedia returns the titles with these IDs; unknown and removed ones are
// refused.
func usableMedia(ctx context.Context, q storage.Queries, ids []uuid.UUID) (map[uuid.UUID]storage.Media, error) {
	media, err := q.MediaByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if m, ok := media[id]; !ok || m.State == storage.StateRemoved {
			e := badRequest(i18n.ErrUnknownMedia)
			e.details = map[string]any{"media_id": id}
			return nil, e
		}
	}
	return media, nil
}

func toCategory(c storage.Category) Category {
	return Category{Id: c.ID, Name: c.Name, MediaCount: c.Count, IsDefault: c.IsDefault}
}

func (s *Server) ListCategories(c echo.Context) error {
	categories, err := s.store.ListCategories(c.Request().Context())
	if err != nil {
		return err
	}
	items := make([]Category, 0, len(categories))
	for _, category := range categories {
		items = append(items, toCategory(category))
	}
	return c.JSON(http.StatusOK, map[string]any{"items": items})
}

func (s *Server) CreateCategory(c echo.Context) error {
	req, err := decode[CategoryWrite](c)
	if err != nil {
		return err
	}
	name, err := notBlank("name", req.Name)
	if err != nil {
		return err
	}
	ctx := c.Request().Context()
	var created storage.Category
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		var err error
		if created, err = q.CreateCategory(ctx, name); err != nil {
			return err
		}
		return audit(ctx, q, c, "category.create", "category", created.ID.String(), map[string]any{"after": created})
	})
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, toCategory(created))
}

func (s *Server) UpdateCategory(c echo.Context, categoryID CategoryId) error {
	req, err := decode[CategoryWrite](c)
	if err != nil {
		return err
	}
	name, err := notBlank("name", req.Name)
	if err != nil {
		return err
	}
	ctx := c.Request().Context()
	var updated storage.Category
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		old, err := q.GetCategory(ctx, categoryID)
		if err != nil {
			return err
		}
		if err := q.RenameCategory(ctx, categoryID, name); err != nil {
			return err
		}
		if updated, err = q.GetCategory(ctx, categoryID); err != nil {
			return err
		}
		changes := diff(old, updated)
		if len(changes) == 0 {
			return nil
		}
		return audit(ctx, q, c, "category.update", "category", categoryID.String(), changes)
	})
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, toCategory(updated))
}

func (s *Server) DeleteCategory(c echo.Context, categoryID CategoryId) error {
	ctx := c.Request().Context()
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		old, err := q.GetCategory(ctx, categoryID)
		if err != nil {
			return err
		}
		if old.IsDefault {
			return fail(http.StatusConflict, codeConflict, i18n.ErrDefaultCategory)
		}
		if err := q.DeleteCategory(ctx, categoryID); err != nil {
			return err
		}
		return audit(ctx, q, c, "category.delete", "category", categoryID.String(), map[string]any{"before": old})
	})
	if err != nil {
		return err
	}
	s.changed()
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) AssignCategory(c echo.Context, categoryID CategoryId) error {
	req, err := decode[CategoryMedia](c)
	if err != nil {
		return err
	}
	add, remove := valueOr(req.Add, nil), valueOr(req.Remove, nil)
	ctx := c.Request().Context()
	var category storage.Category
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		if _, err := q.GetCategory(ctx, categoryID); err != nil {
			return err
		}
		if _, err := usableMedia(ctx, q, add); err != nil {
			return err
		}
		if err := q.AddToCategory(ctx, categoryID, add); err != nil {
			return err
		}
		if err := q.RemoveFromCategory(ctx, categoryID, remove); err != nil {
			return err
		}
		if category, err = q.GetCategory(ctx, categoryID); err != nil {
			return err
		}
		return audit(ctx, q, c, "category.assign", "category", categoryID.String(),
			map[string]any{"add": add, "remove": remove})
	})
	if err != nil {
		return err
	}
	s.changed()
	return c.JSON(http.StatusOK, toCategory(category))
}

// today is the current day in UTC.
func today() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

func (s *Server) answerRotation(c echo.Context, mediaID uuid.UUID) error {
	ctx := c.Request().Context()
	if _, err := s.store.GetMedia(ctx, mediaID); err != nil {
		return err
	}
	day := today()
	plan, err := s.store.RotationPlan(ctx, mediaID, day)
	if err != nil {
		return err
	}
	result := Rotation{Level: RotationLevel(storage.LevelLow), Ranges: []RotationRange{}}
	for _, r := range plan {
		if !r.From.After(day) {
			result.Level = RotationLevel(r.Level)
			// Days that are over are not of interest.
			r.From = day
		}
		if r.Level == storage.LevelLow {
			continue
		}
		result.Ranges = append(result.Ranges, RotationRange{
			From: openapi_types.Date{Time: r.From}, To: openapi_types.Date{Time: r.To}, Level: RotationLevel(r.Level),
		})
	}
	return c.JSON(http.StatusOK, result)
}

func (s *Server) GetRotation(c echo.Context, mediaID MediaId) error {
	return s.answerRotation(c, mediaID)
}

// planRanges lays the segments one after the other from the start day on. Days
// with level low need no entry.
func planRanges(start time.Time, segments []RotationSegment) []storage.PlanRange {
	var ranges []storage.PlanRange
	day := start
	for _, segment := range segments {
		next := day.AddDate(0, 0, segment.Days)
		if level := string(segment.Level); level != storage.LevelLow {
			ranges = append(ranges, storage.PlanRange{From: day, To: next.AddDate(0, 0, -1), Level: level})
		}
		day = next
	}
	return ranges
}

// setPlan replaces the plan of the titles from a day on.
func (s *Server) setPlan(c echo.Context, media []uuid.UUID, start *openapi_types.Date, segments []RotationSegment) error {
	day := today()
	if start != nil {
		day = start.Time
	}
	ranges := planRanges(day, segments)
	// Sorted locks cannot block each other; each title only once.
	media = slices.Clone(media)
	slices.SortFunc(media, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	media = slices.Compact(media)

	ctx := c.Request().Context()
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		if _, err := usableMedia(ctx, q, media); err != nil {
			return err
		}
		for _, id := range media {
			// The lock keeps two plans of one title from being mixed.
			if _, err := q.LockMedia(ctx, id); err != nil {
				return err
			}
			if err := q.SetRotationPlan(ctx, id, day, ranges); err != nil {
				return err
			}
		}
		resource := ""
		if len(media) == 1 {
			resource = media[0].String()
		}
		return audit(ctx, q, c, "media.rotation", "media", resource, map[string]any{
			"media_ids": media, "start_date": day.Format(storage.Day), "segments": segments,
		})
	})
	if err != nil {
		return err
	}
	s.changed()
	return nil
}

func (s *Server) SetRotation(c echo.Context, mediaID MediaId) error {
	req, err := decode[RotationSet](c)
	if err != nil {
		return err
	}
	if _, err := s.store.GetMedia(c.Request().Context(), mediaID); err != nil {
		return err
	}
	if err := s.setPlan(c, []uuid.UUID{mediaID}, req.StartDate, req.Segments); err != nil {
		return err
	}
	return s.answerRotation(c, mediaID)
}

func (s *Server) SetRotationBulk(c echo.Context) error {
	req, err := decode[RotationBulk](c)
	if err != nil {
		return err
	}
	if err := s.setPlan(c, req.MediaIds, req.StartDate, req.Segments); err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) SetRotationDay(c echo.Context, mediaID MediaId, date Date) error {
	req, err := decode[RotationDay](c)
	if err != nil {
		return err
	}
	ctx := c.Request().Context()
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		if _, err := q.LockMedia(ctx, mediaID); err != nil {
			return err
		}
		if err := q.SetRotationDay(ctx, mediaID, date.Time, string(req.Level)); err != nil {
			return err
		}
		return audit(ctx, q, c, "media.rotation", "media", mediaID.String(),
			map[string]any{"date": date.Format(storage.Day), "level": req.Level})
	})
	if err != nil {
		return err
	}
	s.changed()
	return s.answerRotation(c, mediaID)
}
