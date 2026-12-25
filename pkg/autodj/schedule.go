package autodj

import (
	"cmp"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
)

// occurrence says whether a window applies at a time.
type occurrence struct {
	// since is when the window began to apply without interruption; zero if it
	// has applied for longer than a week.
	since time.Time
	// day is the day the occurrence started, at midnight UTC.
	day time.Time
}

// matchesDay reports whether the window starts on the day.
func matchesDay(w storage.TimeWindow, day time.Time) bool {
	if w.FromDate != nil && day.Before(*w.FromDate) {
		return false
	}
	if w.ToDate != nil && day.After(*w.ToDate) {
		return false
	}
	if len(w.Weekdays) == 0 {
		return true
	}
	weekday := int(day.Weekday()+6)%7 + 1 // Monday is 1
	return slices.Contains(w.Weekdays, weekday)
}

// windowAt reports whether the window applies at t. It compares the wall clock
// of the zone, so a change of the daylight saving time needs no special case.
func windowAt(w storage.TimeWindow, t time.Time, zone *time.Location) (occurrence, bool) {
	local := t.In(zone)
	year, month, date := local.Date()
	today := time.Date(year, month, date, 0, 0, 0, 0, time.UTC)

	if w.StartMinute == nil || w.EndMinute == nil {
		if !matchesDay(w, today) {
			return occurrence{}, false
		}
		// Whole days that follow each other are one window.
		first := today
		for range 7 {
			before := first.AddDate(0, 0, -1)
			if !matchesDay(w, before) {
				return occurrence{since: instant(first, 0, t, zone), day: today}, true
			}
			first = before
		}
		return occurrence{day: today}, true
	}

	start, end := *w.StartMinute, *w.EndMinute
	minute := local.Hour()*60 + local.Minute()
	day := today
	switch {
	case start < end:
		if minute < start || minute >= end {
			return occurrence{}, false
		}
	case minute >= start:
	case minute < end:
		day = today.AddDate(0, 0, -1) // started yesterday
	default:
		return occurrence{}, false
	}
	if !matchesDay(w, day) {
		return occurrence{}, false
	}
	return occurrence{since: instant(day, start, t, zone), day: day}, true
}

// instant is the time of a wall clock minute of a day, never after t. A wall
// clock time that the zone skips or repeats has no single instant.
func instant(day time.Time, minute int, t time.Time, zone *time.Location) time.Time {
	year, month, date := day.Date()
	at := time.Date(year, month, date, 0, minute, 0, 0, zone)
	if at.After(t) {
		// The same for every t after the change of the clock.
		if change, _ := t.In(zone).ZoneBounds(); !change.IsZero() && !change.After(t) {
			return change
		}
		return t
	}
	return at
}

// Program is a playlist that may play, from a schedule or the base.
type Program struct {
	// Schedule is nil for the base playlist.
	Schedule *storage.Schedule
	Playlist uuid.UUID
	// Day is when the run of the schedule started.
	Day time.Time
}

func (p Program) scheduleID() uuid.UUID {
	if p.Schedule == nil {
		return uuid.Nil
	}
	return p.Schedule.ID
}

func dated(w storage.TimeWindow) int {
	if w.FromDate != nil || w.ToDate != nil {
		return 1
	}
	return 0
}

// programs returns what may play at t, the most important first, the base
// playlist last. Between equal priorities a date wins over a weekday, then the
// newer schedule.
func programs(schedules []storage.Schedule, base uuid.UUID, t time.Time, zone *time.Location) []Program {
	var list []Program
	for i := range schedules {
		s := &schedules[i]
		if !s.Enabled {
			continue
		}
		if at, ok := windowAt(s.TimeWindow, t, zone); ok {
			list = append(list, Program{Schedule: s, Playlist: s.PlaylistID, Day: at.day})
		}
	}
	slices.SortStableFunc(list, func(a, b Program) int {
		x, y := a.Schedule, b.Schedule
		return cmp.Or(
			cmp.Compare(y.Priority, x.Priority),
			cmp.Compare(dated(y.TimeWindow), dated(x.TimeWindow)),
			y.CreatedAt.Compare(x.CreatedAt),
			cmp.Compare(x.ID.String(), y.ID.String()),
		)
	})
	if base != uuid.Nil {
		list = append(list, Program{Playlist: base})
	}
	return list
}

// effective starts the counters over if the window began after they did.
func effective(s storage.InsertState, since time.Time) storage.InsertState {
	if s.Since.Before(since) {
		s.Since, s.Songs = since, 0
	}
	return s
}

// due reports whether an insert has to run before a title that starts at t.
// state must be effective. mark is the fixed minute that made it due.
func due(i storage.Insert, state storage.InsertState, t time.Time, zone *time.Location) (mark time.Time, ok bool) {
	switch {
	case i.EverySongs != nil:
		return time.Time{}, state.Songs >= *i.EverySongs
	case i.EveryMinutes != nil:
		return time.Time{}, t.Sub(state.Since) >= time.Duration(*i.EveryMinutes)*time.Minute
	}
	// The latest of the fixed minutes that has passed.
	minute := t.Truncate(time.Minute)
	for n := range 60 {
		at := minute.Add(-time.Duration(n) * time.Minute)
		if !slices.Contains(i.AtMinutes, at.In(zone).Minute()) {
			continue
		}
		if at.Before(state.Since.Truncate(time.Minute)) || (state.ServedMark != nil && !at.After(*state.ServedMark)) {
			return time.Time{}, false
		}
		return at, true
	}
	return time.Time{}, false
}
