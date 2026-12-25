package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"github.com/oapi-codegen/nullable"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// maxRules bounds how many schedules, and how many inserts, a stream has.
const maxRules = 200

// clock turns minutes since midnight into HH:MM.
func clock(minute *int) nullable.Nullable[string] {
	if minute == nil {
		return nullable.NewNullNullable[string]()
	}
	return nullable.NewNullableWithValue(fmt.Sprintf("%02d:%02d", *minute/60, *minute%60))
}

// minuteOf reads HH:MM; the API description checks the form.
func minuteOf(v *string) (*int, error) {
	if v == nil {
		return nil, nil
	}
	t, err := time.Parse("15:04", *v)
	if err != nil {
		return nil, badRequest(i18n.ErrTimes)
	}
	minute := t.Hour()*60 + t.Minute()
	return &minute, nil
}

func dayOf(d *time.Time) nullable.Nullable[openapi_types.Date] {
	if d == nil {
		return nullable.NewNullNullable[openapi_types.Date]()
	}
	return nullable.NewNullableWithValue(openapi_types.Date{Time: *d})
}

func timeOf(d *openapi_types.Date) *time.Time {
	if d == nil {
		return nil
	}
	return &d.Time
}

// windowPatch are the fields of a time window in a request; nil leaves one as
// it is.
type windowPatch struct {
	weekdays           *[]int
	startTime, endTime nullable.Nullable[string]
	fromDate, toDate   nullable.Nullable[openapi_types.Date]
}

// apply merges a request into a window and checks the result.
func (p windowPatch) apply(w *storage.TimeWindow) error {
	if p.weekdays != nil {
		w.Weekdays = *p.weekdays
	}
	var err error
	if p.startTime.IsSpecified() {
		if w.StartMinute, err = minuteOf(pointerOf(p.startTime)); err != nil {
			return err
		}
	}
	if p.endTime.IsSpecified() {
		if w.EndMinute, err = minuteOf(pointerOf(p.endTime)); err != nil {
			return err
		}
	}
	if p.fromDate.IsSpecified() {
		w.FromDate = timeOf(pointerOf(p.fromDate))
	}
	if p.toDate.IsSpecified() {
		w.ToDate = timeOf(pointerOf(p.toDate))
	}
	if (w.StartMinute == nil) != (w.EndMinute == nil) || (w.StartMinute != nil && *w.StartMinute == *w.EndMinute) {
		return badRequest(i18n.ErrTimes)
	}
	if w.FromDate != nil && w.ToDate != nil && w.ToDate.Before(*w.FromDate) {
		return badRequest(i18n.ErrDateRange)
	}
	return nil
}

func weekdaysOf(days []int) []int {
	if days == nil {
		return []int{}
	}
	return days
}

func toSchedule(s storage.Schedule) Schedule {
	return Schedule{
		Id: s.ID, StreamId: s.StreamID, Name: s.Name, PlaylistId: s.PlaylistID, Priority: s.Priority,
		Enabled: s.Enabled, Weekdays: weekdaysOf(s.Weekdays), StartTime: clock(s.StartMinute),
		EndTime: clock(s.EndMinute), FromDate: dayOf(s.FromDate), ToDate: dayOf(s.ToDate),
		FromStart: s.FromStart, Repeat: s.Repeat, CreatedAt: s.CreatedAt.UTC(), UpdatedAt: s.UpdatedAt.UTC(),
	}
}

func toInsert(i storage.Insert) Insert {
	minutes := i.AtMinutes
	if minutes == nil {
		minutes = []int{}
	}
	return Insert{
		Id: i.ID, StreamId: i.StreamID, Name: i.Name, PlaylistId: i.PlaylistID, Priority: i.Priority,
		Enabled: i.Enabled, Weekdays: weekdaysOf(i.Weekdays), StartTime: clock(i.StartMinute),
		EndTime: clock(i.EndMinute), FromDate: dayOf(i.FromDate), ToDate: dayOf(i.ToDate), Count: i.Count,
		EveryMinutes: nullableOf(i.EveryMinutes), EverySongs: nullableOf(i.EverySongs), AtMinutes: minutes,
		CreatedAt: i.CreatedAt.UTC(), UpdatedAt: i.UpdatedAt.UTC(),
	}
}

// checkRule accepts an insert with exactly one way of being due.
func checkRule(i storage.Insert) error {
	set := 0
	for _, has := range []bool{i.EveryMinutes != nil, i.EverySongs != nil, len(i.AtMinutes) > 0} {
		if has {
			set++
		}
	}
	if set != 1 {
		return badRequest(i18n.ErrInsertRule)
	}
	return nil
}

// changeRules runs a change of the schedules or inserts of a stream. The
// stream is locked, which also keeps the limit of rules.
func (s *Server) changeRules(c echo.Context, streamID uuid.UUID,
	change func(ctx context.Context, q storage.Queries) error) error {
	ctx := c.Request().Context()
	err := s.store.InTx(ctx, func(q storage.Queries) error {
		if _, err := q.LockStream(ctx, streamID); err != nil {
			return err
		}
		return change(ctx, q)
	})
	if err != nil {
		return err
	}
	s.changed()
	return nil
}

func tooMany(n int) error {
	if n >= maxRules {
		return fail(http.StatusConflict, codeConflict, i18n.ErrTooManyRules, maxRules)
	}
	return nil
}

func (s *Server) ListSchedules(c echo.Context, streamID StreamId) error {
	if err := s.streamExists(c, streamID); err != nil {
		return err
	}
	schedules, err := s.store.Schedules(c.Request().Context(), streamID)
	if err != nil {
		return err
	}
	items := make([]Schedule, 0, len(schedules))
	for _, schedule := range schedules {
		items = append(items, toSchedule(schedule))
	}
	return c.JSON(http.StatusOK, map[string]any{"items": items})
}

func (s *Server) CreateSchedule(c echo.Context, streamID StreamId) error {
	req, err := decode[ScheduleCreate](c)
	if err != nil {
		return err
	}
	name, err := notBlank(req.Name)
	if err != nil {
		return err
	}
	next := storage.Schedule{
		StreamID: streamID, Name: name, PlaylistID: req.PlaylistId, Priority: valueOr(req.Priority, 50),
		Enabled: valueOr(req.Enabled, true), FromStart: valueOr(req.FromStart, false),
		Repeat: valueOr(req.Repeat, true),
	}
	window := windowPatch{req.Weekdays, req.StartTime, req.EndTime, req.FromDate, req.ToDate}
	if err := window.apply(&next.TimeWindow); err != nil {
		return err
	}
	var created storage.Schedule
	err = s.changeRules(c, streamID, func(ctx context.Context, q storage.Queries) error {
		existing, err := q.Schedules(ctx, streamID)
		if err != nil {
			return err
		}
		if err := tooMany(len(existing)); err != nil {
			return err
		}
		if err := checkBase(ctx, q, streamID, &next.PlaylistID); err != nil {
			return err
		}
		if created, err = q.CreateSchedule(ctx, next); err != nil {
			return err
		}
		return audit(ctx, q, c, "schedule.create", "schedule", created.ID.String(), map[string]any{"after": created})
	})
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, toSchedule(created))
}

func (s *Server) UpdateSchedule(c echo.Context, streamID StreamId, scheduleID ScheduleId) error {
	req, err := decode[ScheduleUpdate](c)
	if err != nil {
		return err
	}
	if req.Name != nil {
		name, err := notBlank(*req.Name)
		if err != nil {
			return err
		}
		req.Name = &name
	}
	var updated storage.Schedule
	err = s.changeRules(c, streamID, func(ctx context.Context, q storage.Queries) error {
		old, err := q.GetSchedule(ctx, streamID, scheduleID)
		if err != nil {
			return err
		}
		next := old
		next.Name = valueOr(req.Name, old.Name)
		next.PlaylistID = valueOr(req.PlaylistId, old.PlaylistID)
		next.Priority = valueOr(req.Priority, old.Priority)
		next.Enabled = valueOr(req.Enabled, old.Enabled)
		next.FromStart = valueOr(req.FromStart, old.FromStart)
		next.Repeat = valueOr(req.Repeat, old.Repeat)
		window := windowPatch{req.Weekdays, req.StartTime, req.EndTime, req.FromDate, req.ToDate}
		if err := window.apply(&next.TimeWindow); err != nil {
			return err
		}
		if err := checkBase(ctx, q, streamID, &next.PlaylistID); err != nil {
			return err
		}
		if err := q.UpdateSchedule(ctx, next); err != nil {
			return err
		}
		if updated, err = q.GetSchedule(ctx, streamID, scheduleID); err != nil {
			return err
		}
		changes := diff(old, updated)
		if len(changes) == 0 {
			return nil
		}
		return audit(ctx, q, c, "schedule.update", "schedule", scheduleID.String(), changes)
	})
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, toSchedule(updated))
}

func (s *Server) DeleteSchedule(c echo.Context, streamID StreamId, scheduleID ScheduleId) error {
	err := s.changeRules(c, streamID, func(ctx context.Context, q storage.Queries) error {
		old, err := q.GetSchedule(ctx, streamID, scheduleID)
		if err != nil {
			return err
		}
		if err := q.DeleteSchedule(ctx, streamID, scheduleID); err != nil {
			return err
		}
		return audit(ctx, q, c, "schedule.delete", "schedule", scheduleID.String(), map[string]any{"before": old})
	})
	if err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) ListInserts(c echo.Context, streamID StreamId) error {
	if err := s.streamExists(c, streamID); err != nil {
		return err
	}
	inserts, err := s.store.Inserts(c.Request().Context(), streamID)
	if err != nil {
		return err
	}
	items := make([]Insert, 0, len(inserts))
	for _, insert := range inserts {
		items = append(items, toInsert(insert))
	}
	return c.JSON(http.StatusOK, map[string]any{"items": items})
}

func (s *Server) CreateInsert(c echo.Context, streamID StreamId) error {
	req, err := decode[InsertCreate](c)
	if err != nil {
		return err
	}
	name, err := notBlank(req.Name)
	if err != nil {
		return err
	}
	next := storage.Insert{
		StreamID: streamID, Name: name, PlaylistID: req.PlaylistId, Priority: valueOr(req.Priority, 50),
		Enabled: valueOr(req.Enabled, true), Count: valueOr(req.Count, 1),
		EveryMinutes: pointerOf(req.EveryMinutes), EverySongs: pointerOf(req.EverySongs),
		AtMinutes: valueOr(req.AtMinutes, nil),
	}
	window := windowPatch{req.Weekdays, req.StartTime, req.EndTime, req.FromDate, req.ToDate}
	if err := window.apply(&next.TimeWindow); err != nil {
		return err
	}
	if err := checkRule(next); err != nil {
		return err
	}
	var created storage.Insert
	err = s.changeRules(c, streamID, func(ctx context.Context, q storage.Queries) error {
		existing, err := q.Inserts(ctx, streamID)
		if err != nil {
			return err
		}
		if err := tooMany(len(existing)); err != nil {
			return err
		}
		if err := checkBase(ctx, q, streamID, &next.PlaylistID); err != nil {
			return err
		}
		if created, err = q.CreateInsert(ctx, next); err != nil {
			return err
		}
		return audit(ctx, q, c, "insert.create", "insert", created.ID.String(), map[string]any{"after": created})
	})
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, toInsert(created))
}

func (s *Server) UpdateInsert(c echo.Context, streamID StreamId, insertID InsertId) error {
	req, err := decode[InsertUpdate](c)
	if err != nil {
		return err
	}
	if req.Name != nil {
		name, err := notBlank(*req.Name)
		if err != nil {
			return err
		}
		req.Name = &name
	}
	var updated storage.Insert
	err = s.changeRules(c, streamID, func(ctx context.Context, q storage.Queries) error {
		old, err := q.GetInsert(ctx, streamID, insertID)
		if err != nil {
			return err
		}
		next := old
		next.Name = valueOr(req.Name, old.Name)
		next.PlaylistID = valueOr(req.PlaylistId, old.PlaylistID)
		next.Priority = valueOr(req.Priority, old.Priority)
		next.Enabled = valueOr(req.Enabled, old.Enabled)
		next.Count = valueOr(req.Count, old.Count)
		if req.EveryMinutes.IsSpecified() {
			next.EveryMinutes = pointerOf(req.EveryMinutes)
		}
		if req.EverySongs.IsSpecified() {
			next.EverySongs = pointerOf(req.EverySongs)
		}
		next.AtMinutes = valueOr(req.AtMinutes, old.AtMinutes)
		window := windowPatch{req.Weekdays, req.StartTime, req.EndTime, req.FromDate, req.ToDate}
		if err := window.apply(&next.TimeWindow); err != nil {
			return err
		}
		if err := checkRule(next); err != nil {
			return err
		}
		if err := checkBase(ctx, q, streamID, &next.PlaylistID); err != nil {
			return err
		}
		if err := q.UpdateInsert(ctx, next); err != nil {
			return err
		}
		if updated, err = q.GetInsert(ctx, streamID, insertID); err != nil {
			return err
		}
		changes := diff(old, updated)
		if len(changes) == 0 {
			return nil
		}
		return audit(ctx, q, c, "insert.update", "insert", insertID.String(), changes)
	})
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, toInsert(updated))
}

func (s *Server) DeleteInsert(c echo.Context, streamID StreamId, insertID InsertId) error {
	err := s.changeRules(c, streamID, func(ctx context.Context, q storage.Queries) error {
		old, err := q.GetInsert(ctx, streamID, insertID)
		if err != nil {
			return err
		}
		if err := q.DeleteInsert(ctx, streamID, insertID); err != nil {
			return err
		}
		return audit(ctx, q, c, "insert.delete", "insert", insertID.String(), map[string]any{"before": old})
	})
	if err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}
