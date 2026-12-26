package stats

import (
	"context"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/storage/storagetest"
)

const address = "192.0.2.7"

type rig struct {
	t       *testing.T
	store   *storage.Store
	db      *pgx.Conn
	service *Service
	now     time.Time
	ports   int
}

func newRig(t *testing.T, start string) *rig {
	t.Helper()
	store, cfg := storagetest.New(t)
	db, err := pgx.Connect(context.Background(), cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(context.Background()) })
	r := &rig{t: t, store: store, db: db, ports: 20000}
	if r.now, err = time.Parse(time.RFC3339, start); err != nil {
		t.Fatal(err)
	}
	r.restart()
	return r
}

// restart is a new server on the same database, without closing the old one.
func (r *rig) restart() {
	r.t.Helper()
	r.service = New(Options{
		Store:   r.store,
		Now:     func() time.Time { return r.now },
		Country: func(netip.Addr) string { return "DE" },
	})
	if err := r.service.Load(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) stream(name, zone string) uuid.UUID {
	r.t.Helper()
	var created storage.Stream
	err := r.store.InTx(context.Background(), func(q storage.Queries) error {
		var err error
		created, err = q.CreateStream(context.Background(),
			storage.Stream{Name: name, Timezone: zone, DefaultBitrate: 128, DJBufferMS: 2000},
			storage.PortRequest{RangeMin: r.ports, RangeMax: r.ports + 9, Free: func(int) bool { return true }})
		return err
	})
	if err != nil {
		r.t.Fatal(err)
	}
	r.ports += 10
	return created.ID
}

func (r *rig) listen(stream uuid.UUID, player string) *Conn {
	return r.service.Listen(stream, "mp3", 128, address, player)
}

// pass moves the clock and writes at every full minute, as the server does.
func (r *rig) pass(d time.Duration) {
	until := r.now.Add(d)
	for r.now.Before(until) {
		next := r.now.Truncate(time.Minute).Add(time.Minute)
		if next.After(until) {
			next = until
		}
		r.now = next
		r.service.Flush(context.Background())
	}
}

// count writes and counts the listeners right away.
func (r *rig) count() {
	r.service.daysCounted, r.service.monthsCounted = time.Time{}, time.Time{}
	r.service.Flush(context.Background())
}

// rows returns the result of a query as "a|b" lines.
func (r *rig) rows(query string, args ...any) string {
	r.t.Helper()
	rows, err := r.db.Query(context.Background(), query, args...)
	if err != nil {
		r.t.Fatal(err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			r.t.Fatal(err)
		}
		lines = append(lines, line)
	}
	if err := rows.Err(); err != nil {
		r.t.Fatal(err)
	}
	return strings.Join(lines, " ")
}

func (r *rig) expect(what, got, want string) {
	r.t.Helper()
	if got != want {
		r.t.Errorf("%s: %q, want %q", what, got, want)
	}
}

const (
	sums = `SELECT concat_ws('|', sum(sessions), sum(seconds), sum(bytes)) FROM listener_hours WHERE stream_id = $1`
	days = `SELECT concat_ws('|', day, listeners, returning_listeners) FROM listener_days
		WHERE stream_id = $1 ORDER BY day`
	months = `SELECT concat_ws('|', month, listeners, returning_listeners) FROM listener_months
		WHERE stream_id = $1 ORDER BY month`
	sessions = `SELECT concat_ws('|', to_char(started_at AT TIME ZONE 'UTC', 'HH24:MI:SS'),
		to_char(ended_at AT TIME ZONE 'UTC', 'HH24:MI:SS'), bytes, is_returning)
		FROM listener_sessions WHERE stream_id = $1 ORDER BY started_at`
)

func TestShortAndLongConnections(t *testing.T) {
	r := newRig(t, "2026-03-10T12:00:00Z")
	id := r.stream("one", "UTC")

	long := r.listen(id, "player")
	short := r.listen(id, "probe")
	r.pass(5 * time.Second)
	short.Sent(500)
	short.Close()
	r.pass(15 * time.Second)
	long.Sent(1000)
	long.Close()
	long.Close() // twice must not count twice
	r.pass(2 * time.Minute)
	r.count()

	r.expect("sums", r.rows(sums, id), "1|20|1500")
	r.expect("sessions", r.rows(sessions, id), "12:00:00|12:00:20|1000|f")
	r.expect("days", r.rows(days, id), "2026-03-10|1|0")
	r.expect("peak", r.rows("SELECT listeners::text FROM listener_peaks WHERE stream_id = $1", id), "2")
	r.expect("country", r.rows("SELECT DISTINCT country FROM listener_hours WHERE stream_id = $1", id), "DE")

	// Neither the database nor the memory keeps the address.
	stored := r.rows("SELECT row_to_json(s)::text FROM listener_sessions s")
	if stored == "" || strings.Contains(stored, address) {
		t.Errorf("stored session %q", stored)
	}
}

func TestRejoinStaysOneSession(t *testing.T) {
	r := newRig(t, "2026-03-10T12:00:00Z")
	id := r.stream("one", "UTC")

	c := r.listen(id, "player")
	r.pass(20 * time.Second)
	c.Close()
	r.pass(20 * time.Second)
	c = r.listen(id, "player")
	r.pass(20 * time.Second)
	c.Close()
	r.pass(2 * time.Minute)
	r.count()

	r.expect("sums", r.rows(sums, id), "1|40|0")
	r.expect("sessions", r.rows(sessions, id), "12:00:00|12:01:00|0|f")

	// Two connections at once are one listener and twice the time.
	a, b := r.listen(id, "player"), r.listen(id, "player")
	r.pass(30 * time.Second)
	a.Close()
	b.Close()
	r.pass(2 * time.Minute)
	r.count()
	r.expect("sums of two", r.rows(sums, id), "2|100|0")
	r.expect("days", r.rows(days, id), "2026-03-10|1|0")
}

func TestReturningInAHalfHourZone(t *testing.T) {
	r := newRig(t, "2026-03-10T18:00:00Z") // 23:30 in India
	id := r.stream("india", "Asia/Kolkata")
	visit := func() {
		c := r.listen(id, "player")
		r.pass(time.Minute)
		c.Close()
		r.pass(time.Minute)
	}
	visit()
	r.pass(8 * time.Minute)
	visit() // the same day, so not returning
	r.pass(28 * time.Minute)
	visit() // 00:10 the next day
	r.count()

	r.expect("days", r.rows(days, id), "2026-03-10|1|0 2026-03-11|1|1")
	r.expect("month", r.rows(months, id), "2026-03-01|1|1")
	stat, err := r.store.ListenerStats(context.Background(), id, r.now.Add(-24*time.Hour), r.now, "hour", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(stat) != 2 || stat[0].Start.UTC().Format("15:04") != "17:30" || stat[1].Start.UTC().Format("15:04") != "18:30" {
		t.Fatalf("hours %+v", stat)
	}
	if stat[0].Sessions != 2 || stat[1].Sessions != 1 || stat[0].Peak == nil || *stat[0].Peak != 1 || stat[0].Listeners != nil {
		t.Errorf("hour values %+v", stat)
	}
	stat, err = r.store.ListenerStats(context.Background(), id, r.now.Add(-48*time.Hour), r.now, "day", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(stat) != 2 || stat[1].Listeners == nil || *stat[1].Listeners != 1 || *stat[1].Returning != 1 {
		t.Errorf("days %+v", stat)
	}
	stat, err = r.store.ListenerStats(context.Background(), id, r.now.Add(-48*time.Hour), r.now, "month", "country", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(stat) != 1 || stat[0].Group != "DE" || stat[0].Sessions != 3 || stat[0].Peak != nil || stat[0].Listeners != nil {
		t.Errorf("months by country %+v", stat)
	}
}

func TestAcrossMidnightAndMonth(t *testing.T) {
	r := newRig(t, "2026-01-31T23:59:55Z")
	id := r.stream("one", "UTC")
	c := r.listen(id, "player")
	r.pass(20 * time.Second) // stored after midnight
	r.count()
	r.expect("days", r.rows(days, id), "2026-01-31|1|0 2026-02-01|1|0")
	r.expect("months", r.rows(months, id), "2026-01-01|1|0 2026-02-01|1|0")
	c.Close()
}

func TestDatabaseOutage(t *testing.T) {
	r := newRig(t, "2026-03-10T12:59:00Z")
	id := r.stream("one", "UTC")
	c := r.listen(id, "player")
	r.pass(30 * time.Second)

	away, cancel := context.WithCancel(context.Background())
	cancel()
	for range 3 {
		r.now = r.now.Truncate(time.Minute).Add(time.Minute)
		r.service.Flush(away)
	}
	if len(r.service.queue) == 0 {
		t.Fatal("nothing was kept")
	}
	r.pass(time.Minute)
	c.Close()
	r.pass(2 * time.Minute)
	r.count()

	r.expect("hours", r.rows(`SELECT concat_ws('|', to_char(hour AT TIME ZONE 'UTC', 'HH24'), seconds)
		FROM listener_hours WHERE stream_id = $1 ORDER BY hour`, id), "12|60 13|180")
	if len(r.service.queue) != 0 {
		t.Errorf("%d batches are left", len(r.service.queue))
	}
}

func TestBatchCountsOnce(t *testing.T) {
	r := newRig(t, "2026-03-10T12:00:00Z")
	id := r.stream("one", "UTC")
	batch := storage.ListenerBatch{
		Stream: id, Number: 5, At: r.now,
		Hours: []storage.ListenerHour{{Format: "mp3", Bitrate: 128, Bytes: 100}},
	}
	for range 2 {
		err := r.store.InTx(context.Background(), func(q storage.Queries) error {
			return q.ApplyListenerBatch(context.Background(), batch, 90*24*time.Hour)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	r.expect("sums", r.rows(sums, id), "0|0|100")
}

func TestCrashAndRestart(t *testing.T) {
	r := newRig(t, "2026-03-10T12:00:00Z")
	id := r.stream("one", "UTC")
	r.listen(id, "player")
	r.pass(time.Minute)
	r.expect("running", r.rows(sessions, id), "12:00:00|0|f")

	// The clock was set back; new batches must still count.
	r.now = r.now.Add(-time.Hour)
	r.restart()
	r.expect("closed", r.rows(sessions, id), "12:00:00|12:01:00|0|f")
	c := r.listen(id, "player")
	r.pass(time.Minute)
	r.expect("sums", r.rows(sums, id), "2|120|0")

	// Stopping the server ends what still runs.
	c.Sent(10)
	r.now = r.now.Add(15 * time.Second)
	r.service.flush(context.Background(), true)
	r.expect("stopped", r.rows(sessions, id), "11:01:00|11:02:15|10|f 12:00:00|12:01:00|0|f")
	c.Close()
}

func TestCrashAfterTheEndOfAMonth(t *testing.T) {
	r := newRig(t, "2026-01-31T23:10:00Z")
	id := r.stream("one", "UTC")
	r.pass(time.Minute) // the month is counted
	r.now = r.now.Add(19 * time.Minute)
	c := r.listen(id, "player")
	r.pass(2 * time.Minute)
	c.Close()
	r.pass(2 * time.Minute)
	// Nothing more is written until just after midnight.
	r.now = time.Date(2026, 2, 1, 0, 5, 0, 0, time.UTC)
	if err := r.store.SetStatsFlushed(context.Background(), r.now); err != nil {
		t.Fatal(err)
	}
	r.expect("before the crash", r.rows(months, id), "")

	r.restart()
	r.count()
	r.expect("January", r.rows(months+" LIMIT 1", id), "2026-01-01|1|0")
}

func TestDeletedStreamAndRetention(t *testing.T) {
	r := newRig(t, "2026-03-10T12:00:00Z")
	kept, gone := r.stream("kept", "UTC"), r.stream("gone", "UTC")
	a, b := r.listen(kept, "player"), r.listen(gone, "player")
	r.pass(20 * time.Second)
	if err := r.store.InTx(context.Background(), func(q storage.Queries) error {
		return q.DeleteStream(context.Background(), gone)
	}); err != nil {
		t.Fatal(err)
	}
	r.pass(time.Minute)
	a.Close()
	b.Close()
	r.pass(2 * time.Minute)
	r.count()
	r.expect("kept", r.rows(sums, kept), "1|80|0")
	r.expect("gone", r.rows(sums, gone), "")
	if len(r.service.queue) != 0 {
		t.Errorf("%d batches are left", len(r.service.queue))
	}

	r.now = r.now.Add(91 * 24 * time.Hour)
	r.count()
	r.expect("old sessions", r.rows(sessions, kept), "")
	r.expect("sums stay", r.rows(days, kept), "2026-03-10|1|0")
}

func TestSessionsPerAddressAreLimited(t *testing.T) {
	r := newRig(t, "2026-03-10T12:00:00Z")
	id := r.stream("one", "UTC")
	for i := range sessionsPerAddress + 5 {
		defer r.listen(id, strconv.Itoa(i)).Close()
	}
	r.pass(20 * time.Second)
	r.expect("sessions", r.rows("SELECT count(*)::text FROM listener_sessions"), strconv.Itoa(sessionsPerAddress))
}
