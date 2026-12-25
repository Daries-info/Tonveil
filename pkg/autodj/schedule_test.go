package autodj

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
)

func zoneOf(t *testing.T, name string) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return zone
}

func num(n int) *int { return &n }

func date(y int, m time.Month, d int) *time.Time {
	at := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return &at
}

// hours is a window from and to full hours.
func hours(from, to int, weekdays ...int) storage.TimeWindow {
	return storage.TimeWindow{StartMinute: num(from * 60), EndMinute: num(to * 60), Weekdays: weekdays}
}

func TestWindows(t *testing.T) {
	berlin := zoneOf(t, "Europe/Berlin")
	at := func(day, hour, minute int) time.Time { return time.Date(2030, 6, day, hour, minute, 0, 0, berlin) }
	// 3 June 2030 is a Monday.
	for name, c := range map[string]struct {
		window storage.TimeWindow
		t      time.Time
		want   bool
		day    int
	}{
		"inside":                  {hours(18, 20, 1), at(3, 18, 0), true, 3},
		"at the end":              {hours(18, 20, 1), at(3, 20, 0), false, 0},
		"other weekday":           {hours(18, 20, 1), at(4, 19, 0), false, 0},
		"over midnight, evening":  {hours(22, 2, 1), at(3, 23, 0), true, 3},
		"over midnight, night":    {hours(22, 2, 1), at(4, 1, 59), true, 3},
		"over midnight, too late": {hours(22, 2, 1), at(4, 2, 0), false, 0},
		"night before the day":    {hours(22, 2, 1), at(3, 1, 0), false, 0},
		"whole day":               {storage.TimeWindow{Weekdays: []int{2}}, at(4, 0, 0), true, 4},
		"dates": {storage.TimeWindow{FromDate: date(2030, 6, 3), ToDate: date(2030, 6, 4)},
			at(4, 23, 59), true, 4},
		"after the dates": {storage.TimeWindow{ToDate: date(2030, 6, 4)}, at(5, 0, 0), false, 0},
	} {
		got, ok := windowAt(c.window, c.t, berlin)
		if ok != c.want || (ok && got.day.Day() != c.day) {
			t.Errorf("%s: %v on %d, want %v on %d", name, ok, got.day.Day(), c.want, c.day)
		}
	}
}

// Whole days that follow each other are one window, so counters do not start
// over at midnight.
func TestWindowSince(t *testing.T) {
	berlin := zoneOf(t, "Europe/Berlin")
	at := func(day, hour int) time.Time { return time.Date(2030, 6, day, hour, 0, 0, 0, berlin) }
	since := func(w storage.TimeWindow, t time.Time) time.Time {
		got, _ := windowAt(w, t, berlin)
		return got.since
	}
	if got := since(storage.TimeWindow{}, at(5, 12)); !got.IsZero() {
		t.Errorf("a window without limits began at %v", got)
	}
	// Monday to Friday.
	week := storage.TimeWindow{Weekdays: []int{1, 2, 3, 4, 5}}
	if got := since(week, at(6, 12)); !got.Equal(at(3, 0)) {
		t.Errorf("since %v", got)
	}
	if got := since(hours(10, 14), at(6, 12)); !got.Equal(at(6, 10)) {
		t.Errorf("timed window since %v", got)
	}
}

// The clock of Berlin skips an hour on 31 March 2030 and repeats one on 27
// October 2030.
func TestWindowsAndDaylightSaving(t *testing.T) {
	berlin := zoneOf(t, "Europe/Berlin")
	spring := time.Date(2030, 3, 31, 0, 0, 0, 0, time.UTC) // 01:00 CET
	skipped := hours(2, 3)
	skipped.EndMinute = num(2*60 + 45)
	for at := spring; at.Before(spring.Add(3 * time.Hour)); at = at.Add(time.Minute) {
		if _, ok := windowAt(skipped, at, berlin); ok {
			t.Fatalf("a window inside the skipped hour applied at %v", at.In(berlin))
		}
	}
	// A window that starts inside the skipped hour begins with the change, and
	// the beginning stays the same.
	w := storage.TimeWindow{StartMinute: num(2*60 + 30), EndMinute: num(5 * 60)}
	change := spring.Add(time.Hour)
	for _, after := range []time.Duration{0, time.Minute, 30 * time.Minute, time.Hour} {
		got, ok := windowAt(w, change.Add(after), berlin)
		if !ok || got.since.After(change.Add(after)) {
			t.Fatalf("after %v: %v %v", after, ok, got.since)
		}
		if after >= 30*time.Minute && got.since.Before(change.Add(-time.Hour)) {
			t.Errorf("after %v: since %v", after, got.since)
		}
	}

	autumn := time.Date(2030, 10, 26, 23, 0, 0, 0, time.UTC) // 01:00 CEST
	seen := map[time.Time]bool{}
	for at := autumn.Add(time.Hour); at.Before(autumn.Add(4 * time.Hour)); at = at.Add(time.Minute) {
		got, ok := windowAt(hours(1, 5), at, berlin)
		if !ok || got.since.After(at) {
			t.Fatalf("at %v: %v %v", at.In(berlin), ok, got.since)
		}
		seen[got.since] = true
	}
	if len(seen) != 1 {
		t.Errorf("the beginning moved: %v", seen)
	}
}

func TestWindowsInHalfHourZones(t *testing.T) {
	kolkata := zoneOf(t, "Asia/Kolkata")
	// 10:00 in Kolkata is 04:30 UTC.
	got, ok := windowAt(hours(10, 11), time.Date(2030, 6, 3, 4, 30, 0, 0, time.UTC), kolkata)
	if !ok || got.day.Day() != 3 {
		t.Errorf("%v %v", ok, got)
	}
}

func TestPrograms(t *testing.T) {
	berlin := zoneOf(t, "Europe/Berlin")
	now := time.Date(2030, 6, 3, 12, 0, 0, 0, berlin)
	base := uuid.New()
	schedule := func(name string, priority int, w storage.TimeWindow, age int) storage.Schedule {
		return storage.Schedule{ID: uuid.New(), Name: name, Priority: priority, Enabled: true, TimeWindow: w,
			PlaylistID: uuid.New(), CreatedAt: time.Unix(int64(1000-age), 0)}
	}
	off := schedule("off", 100, storage.TimeWindow{}, 0)
	off.Enabled = false
	list := []storage.Schedule{
		schedule("old", 50, hours(10, 14, 1), 100),
		schedule("new", 50, hours(10, 14, 1), 1),
		schedule("date", 50, storage.TimeWindow{FromDate: date(2030, 6, 1)}, 500),
		schedule("top", 60, storage.TimeWindow{}, 900),
		schedule("later", 90, hours(14, 16), 1),
		off,
	}
	var got []string
	for _, p := range programs(list, base, now, berlin) {
		if p.Schedule == nil {
			got = append(got, "base")
			continue
		}
		got = append(got, p.Schedule.Name)
	}
	if want := []string{"top", "date", "new", "old", "base"}; !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

func TestDue(t *testing.T) {
	utc := time.UTC
	at := func(hour, minute int) time.Time { return time.Date(2030, 6, 3, hour, minute, 0, 0, utc) }
	state := storage.InsertState{Since: at(10, 0), Songs: 3}
	check := func(name string, i storage.Insert, s storage.InsertState, now time.Time, want bool) {
		t.Helper()
		if _, ok := due(i, s, now, utc); ok != want {
			t.Errorf("%s: %v, want %v", name, ok, want)
		}
	}
	songs := storage.Insert{EverySongs: num(3)}
	check("songs", songs, state, at(10, 0), true)
	check("too few songs", storage.Insert{EverySongs: num(4)}, state, at(10, 0), false)
	// A window that began later starts the counter over.
	check("new window", songs, effective(state, at(10, 30)), at(10, 30), false)
	check("old window", songs, effective(state, at(9, 0)), at(10, 30), true)

	minutes := storage.Insert{EveryMinutes: num(20)}
	check("too early", minutes, state, at(10, 19), false)
	check("on time", minutes, state, at(10, 20), true)

	fixed := storage.Insert{AtMinutes: []int{0, 30}}
	check("mark at the beginning", fixed, state, at(10, 0), true)
	check("mark passed", fixed, state, at(10, 45), true)
	served := state
	mark := at(10, 30)
	served.ServedMark = &mark
	check("served mark", fixed, served, at(10, 45), false)
	check("next mark", fixed, served, at(11, 0), true)
	check("mark before the beginning", fixed, storage.InsertState{Since: at(10, 10)}, at(10, 29), false)
}
