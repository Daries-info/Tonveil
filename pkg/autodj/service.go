package autodj

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const (
	// countAfter is how long a title must play to count for the rotation.
	countAfter = 30 * time.Second
	// resumeWithin: after a longer stop the next title starts instead.
	resumeWithin = 5 * time.Minute
	// recheckAfter is how long a prepared title waits before it is checked.
	recheckAfter = 15 * time.Minute
	// retryEmpty is how long it takes to look again when nothing was found.
	retryEmpty = 5 * time.Second
	// maxBackoff bounds the pause after titles that could not be started.
	maxBackoff = time.Minute
	dbTimeout  = 10 * time.Second
	// attempts bounds how many files are tried in one go.
	attempts = 5
)

// errTitle: the title cannot be played; another one may.
var errTitle = errors.New("title cannot be used")

// Files opens the file of a title; library.Library implements it.
type Files interface {
	Open(ctx context.Context, m storage.Media) (*os.File, func(), error)
}

// Options configure the Service.
type Options struct {
	Store  *storage.Store
	Files  Files
	Hub    *utils.Hub
	Logger *slog.Logger
	Lang   i18n.Lang
}

// Service is the AutoDJ of all streams; it implements stream.AutoDJ.
type Service struct {
	o Options

	mu      sync.Mutex
	feeders map[uuid.UUID]*feeder
}

// New creates the service.
func New(o Options) *Service {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Lang == "" {
		o.Lang = i18n.Default
	}
	return &Service{o: o, feeders: map[uuid.UUID]*feeder{}}
}

// Prune deletes old history entries until ctx ends.
func (s *Service) Prune(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		settings, err := s.o.Store.GetSettings(ctx)
		if err == nil {
			err = s.o.Store.PruneHistory(ctx, time.Now().AddDate(0, 0, -settings.HistoryRetentionDays))
		}
		if err != nil && ctx.Err() == nil {
			s.o.Logger.Error(s.o.Lang.T(i18n.LogAutoDJFailed), "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Changed makes every running stream read its rules and choose its next title
// again, e.g. after titles, playlists or schedules changed.
func (s *Service) Changed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.feeders {
		f.invalidate()
	}
}

// Attach creates the feeder of a starting stream.
func (s *Service) Attach(st *stream.Stream) stream.Feeder {
	f := s.newFeeder(st.ID)
	f.stream, f.cutTitle = st, st.Cut
	s.mu.Lock()
	s.feeders[st.ID] = f
	s.mu.Unlock()
	go f.run()
	return f
}

func (s *Service) newFeeder(id uuid.UUID) *feeder {
	return &feeder{
		s: s, id: id,
		events:     make(chan stream.Event, 256),
		changed:    make(chan struct{}, 1),
		wake:       make(chan struct{}, 1),
		quit:       make(chan struct{}),
		done:       make(chan struct{}),
		metas:      map[uuid.UUID]*taken{},
		failed:     map[file]time.Time{},
		positions:  map[uuid.UUID]*storage.PlaylistPosition{},
		ran:        map[uuid.UUID]bool{},
		insertLast: map[uuid.UUID]uuid.UUID{},
		tooSmall:   map[uuid.UUID]bool{},
		empty:      map[uuid.UUID]bool{},
		random:     rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())),
		now:        time.Now,
		cutTitle:   func(uuid.UUID) bool { return false },
	}
}

// file is one version of the audio file of a title.
type file struct {
	id       uuid.UUID
	checksum string
}

// taken is what belongs to a title beyond its audio.
type taken struct {
	info   stream.TrackInfo
	artist string
	// mediaType is the type of the title, such as storage.TypeMusic.
	mediaType string
	source    string
	// list is the playlist the title was chosen from.
	list uuid.UUID
	// at is the place in a playlist that plays in order.
	at *storage.PlaylistPosition
	// schedule and day belong to a title of a schedule; done counts the
	// entries its run has passed with this title.
	schedule *storage.Schedule
	day      time.Time
	done     int
	// mark is the fixed minute an insert runs for.
	mark  time.Time
	logID *int64
	// cut is where the title starts in its file, offset how much of it was
	// played before this start.
	cut     time.Duration
	offset  time.Duration
	counted bool
	started time.Time
	// takenAt is when the loop took the title; afterDJ says that a DJ was on
	// air since the title before.
	takenAt time.Time
	afterDJ bool
	// accounted says that the counters and places know about the title.
	accounted bool
	// resumed is a title that goes on after a restart; it counts only once.
	resumed bool
	// checksum is that of the file that was opened.
	checksum []byte
}

type prepared struct {
	track *track
	meta  *taken
	// want is what was asked for when the title was chosen.
	want    string
	since   time.Time
	resumed bool
}

type djEntry struct {
	id      int64
	started time.Time
}

type headKey struct{ schedule, playlist uuid.UUID }

// feeder chooses, decodes and records the titles of one stream. Everything but
// the fields below mu belongs to its goroutine.
type feeder struct {
	s      *Service
	stream *stream.Stream
	id     uuid.UUID

	events  chan stream.Event
	changed chan struct{}
	wake    chan struct{}
	quit    chan struct{}
	done    chan struct{}

	// mu is never held while calling the stream.
	mu   sync.Mutex
	next *prepared
	// last is the title handed to the loop most recently, takes counts them.
	last  *taken
	takes int
	// metas are the handed over titles that have not ended.
	metas map[uuid.UUID]*taken
	// djSeen says that a DJ was on air since the last title was taken.
	djSeen bool

	// owned by run
	// stale says that the prepared title has to be chosen again, reload that
	// the rules have to be read again.
	stale  bool
	reload bool
	rules  *storage.Programme
	// inserts and runs are the stored counters, read once; positions are read
	// when they are needed. What is kept here is ahead of the database.
	inserts   map[uuid.UUID]storage.InsertState
	runs      map[uuid.UUID]storage.ScheduleState
	positions map[uuid.UUID]*storage.PlaylistPosition
	zone      *time.Location
	zoneName  string

	// block is the insert that is running.
	block *block
	// ran are the inserts that ran since the last title of a programme.
	ran        map[uuid.UUID]bool
	insertLast map[uuid.UUID]uuid.UUID
	lastMusic  *taken

	// head is the programme that applies now, since headSince if it changed
	// by time. rulesChanged and headBase tell such a change from one through
	// the API.
	head         headKey
	headKnown    bool
	headSince    time.Time
	headBase     uuid.UUID
	rulesChanged bool
	cutID        uuid.UUID

	// failedWant is what nothing could be found for, at failedAt.
	failedWant string
	failedAt   time.Time

	dj       *djEntry
	failed   map[file]time.Time
	backoff  time.Duration
	retryAt  time.Time
	tried    bool // the saved position was looked at
	tooSmall map[uuid.UUID]bool
	empty    map[uuid.UUID]bool
	random   *rand.Rand

	// now and cutTitle are replaced by tests.
	now      func() time.Time
	cutTitle func(playback uuid.UUID) bool
}

func (f *feeder) invalidate() {
	select {
	case f.changed <- struct{}{}:
	default:
	}
}

// Take hands the prepared title to the loop.
func (f *feeder) Take(accept func(stream.TrackInfo) bool) stream.Track {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.next == nil {
		return nil
	}
	if ready, _ := f.next.track.ready(); !ready {
		return nil
	}
	if accept != nil && !accept(f.next.track.info) {
		return nil
	}
	p := f.next
	f.next, f.last = nil, p.meta
	f.takes++
	p.meta.takenAt, p.meta.afterDJ, f.djSeen = f.now(), f.djSeen, false
	f.metas[p.meta.info.PlaybackID] = p.meta
	select {
	case f.wake <- struct{}{}:
	default:
	}
	return p.track
}

// Next describes the prepared title.
func (f *feeder) Next() (stream.TrackInfo, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.next == nil {
		return stream.TrackInfo{}, false
	}
	if ready, _ := f.next.track.ready(); !ready {
		return stream.TrackInfo{}, false
	}
	return f.next.track.info, true
}

// Report records an event without blocking the loop.
func (f *feeder) Report(e stream.Event) {
	if e.Kind == stream.DJTookOver {
		// At once: the next title must know, and events may still wait.
		f.mu.Lock()
		f.djSeen = true
		f.mu.Unlock()
	}
	select {
	case f.events <- e:
	default:
		f.s.o.Logger.Warn(f.s.o.Lang.T(i18n.LogAutoDJFailed), "stream", f.id, "error", "event queue full")
	}
}

// Close records what is left and ends the goroutine.
func (f *feeder) Close() {
	close(f.quit)
	<-f.done
	f.s.mu.Lock()
	if f.s.feeders[f.id] == f {
		delete(f.s.feeders, f.id)
	}
	f.s.mu.Unlock()
}

func (f *feeder) run() {
	defer close(f.done)
	ctx, cancel := context.WithCancel(f.stream.Context())
	defer cancel()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-f.quit:
			// The stream context is gone; save with a detached one.
			saveCtx, saveCancel := context.WithTimeout(context.Background(), dbTimeout)
			defer saveCancel()
			f.drain(saveCtx)
			f.mu.Lock()
			last := f.last
			f.mu.Unlock()
			f.account(saveCtx, last)
			f.drop()
			return
		case e := <-f.events:
			f.record(ctx, e)
		case <-f.changed:
			f.stale, f.reload = true, true
			f.backoff, f.retryAt, f.failedWant = 0, time.Time{}, ""
		case <-f.wake:
		case <-tick.C:
		}
		// What already happened is recorded before anything is decided.
		f.drain(ctx)
		if ctx.Err() == nil {
			f.prepare(ctx, f.stream.Config())
		}
	}
}

func (f *feeder) drain(ctx context.Context) {
	for {
		select {
		case e := <-f.events:
			f.record(ctx, e)
		default:
			return
		}
	}
}

func (f *feeder) drop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.next != nil {
		f.next.track.Close()
		f.next = nil
	}
}

// load reads the rules of the stream when they are needed. Old rules stay if
// that fails.
func (f *feeder) load(ctx context.Context, config storage.Stream) {
	if f.zone == nil || f.zoneName != config.Timezone {
		zone, err := time.LoadLocation(config.Timezone)
		if err != nil {
			zone = time.UTC
		}
		f.zone, f.zoneName, f.rulesChanged = zone, config.Timezone, true
	}
	if (f.rules != nil && !f.reload) || f.now().Before(f.retryAt) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, dbTimeout)
	defer cancel()
	err := func() error {
		store := f.s.o.Store
		rules, err := store.GetProgramme(ctx, f.id)
		if err != nil {
			return err
		}
		if f.inserts == nil {
			inserts, err := store.InsertStates(ctx, f.id)
			if err != nil {
				return err
			}
			runs, err := store.ScheduleStates(ctx, f.id)
			if err != nil {
				return err
			}
			f.inserts, f.runs = inserts, runs
		}
		f.rules, f.reload, f.rulesChanged = &rules, false, true
		return nil
	}()
	if err != nil && ctx.Err() == nil {
		f.s.o.Logger.Error(f.s.o.Lang.T(i18n.LogAutoDJFailed), "stream", f.id, "error", err)
		f.delay()
	}
}

// base is the playlist that plays without a schedule.
func (f *feeder) base(config storage.Stream) uuid.UUID {
	if config.BasePlaylistID != nil {
		return *config.BasePlaylistID
	}
	return f.rules.DefaultPlaylist
}

// watchHead notes when the programme changes by time. A change through the
// API never cuts a running title, so it starts no wait; one that was running
// stays if the programme is still the same.
func (f *feeder) watchHead(now time.Time, base uuid.UUID) {
	first := programs(f.rules.Schedules, base, now, f.zone)[0]
	head := headKey{first.scheduleID(), first.Playlist}
	changed := f.rulesChanged || base != f.headBase
	f.rulesChanged, f.headBase = false, base
	switch {
	case !f.headKnown:
		f.head, f.headKnown, f.headSince = head, true, time.Time{}
	case head != f.head:
		f.head, f.headSince = head, now
		if changed {
			f.headSince = time.Time{}
		}
	}
}

// switching reports whether the title on air belongs to a programme that ended
// while it played, so the maximum wait applies to it.
func (f *feeder) switching(on *taken) bool {
	return on != nil && !f.headSince.IsZero() && on.takenAt.Before(f.headSince) &&
		on.info.InsertID == uuid.Nil && on.info.ScheduleID != f.head.schedule && on.list != f.head.playlist
}

// expectedStart is when the next title will start, about.
func (f *feeder) expectedStart(now time.Time, config storage.Stream, on *taken) time.Time {
	if on == nil {
		return now
	}
	end := on.takenAt.Add(on.info.Duration - on.info.Offset - time.Duration(config.CrossfadeMS)*time.Millisecond)
	if wait := config.MaxWaitSeconds; wait != nil && f.switching(on) {
		if limit := f.headSince.Add(time.Duration(*wait) * time.Second); limit.Before(end) {
			end = limit
		}
	}
	if end.After(now) {
		return end
	}
	return now
}

// cutWhenDue ends the title on air once the programme that began meanwhile has
// waited long enough and its title can follow.
func (f *feeder) cutWhenDue(config storage.Stream, now time.Time, on *taken, next *prepared) {
	wait := config.MaxWaitSeconds
	if wait == nil || next == nil || !config.AutoDJEnabled || !f.switching(on) || f.cutID == on.info.PlaybackID ||
		now.Before(f.headSince.Add(time.Duration(*wait)*time.Second)) {
		return
	}
	if ready, _ := next.track.ready(); !ready {
		return
	}
	info := next.meta.info
	if info.InsertID == uuid.Nil && (info.ScheduleID != f.head.schedule || next.meta.list != f.head.playlist) {
		return
	}
	if f.cutTitle(on.info.PlaybackID) {
		f.cutID = on.info.PlaybackID
	}
}

// wish is what should play next, before looking into any playlist.
type wish struct {
	// fresh are the inserts that are due, again those that ran already since
	// the last title of a programme.
	fresh, again []dueInsert
	programs     []Program
	key          string
}

func (f *feeder) wanted(config storage.Stream, at time.Time, djSeen bool) wish {
	var w wish
	if !djSeen {
		w.fresh, w.again = f.dueInserts(at)
	}
	w.programs = programs(f.rules.Schedules, f.base(config), at, f.zone)

	var key strings.Builder
	if f.block != nil {
		key.WriteString("block " + f.block.insert.String() + " " + strconv.Itoa(f.block.left))
	}
	for _, list := range [][]dueInsert{w.fresh, w.again} {
		key.WriteString("|")
		for _, d := range list {
			key.WriteString(d.insert.ID.String() + " ")
		}
	}
	for _, p := range w.programs {
		key.WriteString("|" + p.scheduleID().String() + " " + p.Playlist.String() + " " + p.Day.Format(storage.Day))
	}
	w.key = key.String()
	return w
}

// prepare makes sure the next title is decoding. A prepared title that has to
// be chosen again stays available until the new one can play: opening a file
// may take long, and a change must never cause silence.
func (f *feeder) prepare(ctx context.Context, config storage.Stream) {
	f.load(ctx, config)
	f.mu.Lock()
	next, last, takes, djSeen := f.next, f.last, f.takes, f.djSeen
	// The title handed over last, as long as it has not ended.
	var on *taken
	if last != nil && f.metas[last.info.PlaybackID] != nil {
		on = last
	}
	f.mu.Unlock()
	f.account(ctx, last)
	if djSeen {
		f.block = nil
	}
	if f.rules == nil {
		return
	}
	now := f.now()
	f.watchHead(now, f.base(config))
	start := f.expectedStart(now, config, on)
	want := f.wanted(config, start, djSeen)
	f.cutWhenDue(config, now, on, next)

	if next != nil {
		_, failed := next.track.ready()
		switch {
		case failed:
			f.failTitle(next.meta.info.MediaID, next.meta.checksum, "no audio")
			f.drop()
			return
		case !config.AutoDJEnabled:
			f.drop()
			return
		case next.resumed:
			// The title that goes on where it stopped is not chosen again, unless
			// its file was replaced.
			if !f.stale || f.sameFile(ctx, next.meta) {
				f.stale = false
				return
			}
		case next.want != want.key:
			f.stale = true
		case now.Sub(next.since) > recheckAfter:
			m, err := f.s.o.Store.GetMedia(ctx, next.meta.info.MediaID)
			if err != nil || m.State != storage.StateReady {
				f.stale = true
			} else {
				next.since = now
			}
		}
		if !f.stale {
			return
		}
	}
	if !config.AutoDJEnabled || now.Before(f.retryAt) {
		return
	}
	if next == nil && want.key == f.failedWant && now.Sub(f.failedAt) < retryEmpty {
		return
	}

	p, err := f.choose(ctx, config, want, start, last)
	if err != nil {
		if ctx.Err() == nil {
			f.s.o.Logger.Error(f.s.o.Lang.T(i18n.LogAutoDJFailed), "stream", f.id, "error", err)
			f.delay()
		}
		return
	}
	if p == nil {
		f.failedWant, f.failedAt = want.key, now
		// Nothing to choose from: the old choice must not stay. After a file
		// that would not open it does, until another one is found.
		if !f.now().Before(f.retryAt) {
			f.drop()
			f.stale = false
		}
		return
	}
	p.want, f.failedWant = want.key, ""
	f.backoff, f.retryAt = 0, time.Time{}
	if next != nil && !f.await(ctx, p) {
		p.track.Close()
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.takes != takes {
		// The old choice went on air meanwhile; this one was made without
		// knowing that.
		p.track.Close()
		return
	}
	if f.next != nil {
		f.next.track.Close()
	}
	f.next, f.stale = p, false
}

// sameFile reports false once the title of a prepared file has another one.
func (f *feeder) sameFile(ctx context.Context, meta *taken) bool {
	m, err := f.s.o.Store.GetMedia(ctx, meta.info.MediaID)
	return err != nil || bytes.Equal(m.Checksum, meta.checksum)
}

// await waits until a title can play; false if it never will.
func (f *feeder) await(ctx context.Context, p *prepared) bool {
	deadline := time.Now().Add(dbTimeout)
	for ctx.Err() == nil && time.Now().Before(deadline) {
		ready, failed := p.track.ready()
		switch {
		case ready:
			return true
		case failed:
			f.failTitle(p.meta.info.MediaID, p.meta.checksum, "no audio")
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

func (f *feeder) delay() {
	f.backoff = min(maxBackoff, max(time.Second, 2*f.backoff))
	f.retryAt = f.now().Add(f.backoff)
}

func (f *feeder) failTitle(id uuid.UUID, checksum []byte, reason string) {
	f.failed[file{id, string(checksum)}] = f.now().Add(10 * time.Minute)
	f.s.o.Logger.Warn(f.s.o.Lang.T(i18n.LogMediaFailed), "stream", f.id, "media", id, "error", reason)
	f.delay()
}

func (f *feeder) usable(m storage.Media) bool {
	key := file{m.ID, string(m.Checksum)}
	until, failed := f.failed[key]
	if failed && f.now().After(until) {
		delete(f.failed, key)
		failed = false
	}
	return m.State == storage.StateReady && !failed
}

// choose picks the next title: the saved one after a restart, then those of
// the running insert and of due ones, then the programme that applies.
func (f *feeder) choose(ctx context.Context, config storage.Stream, want wish, start time.Time,
	last *taken) (*prepared, error) {
	ctx, cancel := context.WithTimeout(ctx, dbTimeout)
	defer cancel()
	settings, err := f.s.o.Store.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	if !f.tried {
		p, err := f.resume(ctx, settings)
		if err != nil {
			return nil, err
		}
		f.tried = true
		if p != nil {
			return p, nil
		}
	}
	for range attempts {
		p, err := f.pick(ctx, config, settings, want, start, last)
		if !errors.Is(err, errTitle) {
			return p, err
		}
	}
	return nil, nil
}

func (f *feeder) pick(ctx context.Context, config storage.Stream, settings storage.Settings, want wish,
	start time.Time, last *taken) (*prepared, error) {
	f.mu.Lock()
	djSeen := f.djSeen
	f.mu.Unlock()
	if f.block != nil && !djSeen {
		if insert := f.insert(f.block.insert); insert != nil && insert.Enabled {
			p, err := f.fromInsert(ctx, settings, dueInsert{insert: insert})
			if p != nil || err != nil {
				return p, err
			}
		}
		// Nothing left to play, or the insert is gone.
		f.block = nil
	}
	for _, d := range want.fresh {
		if p, err := f.fromInsert(ctx, settings, d); p != nil || err != nil {
			return p, err
		}
	}
	for _, program := range want.programs {
		if p, err := f.fromProgram(ctx, config, settings, program, start, last); p != nil || err != nil {
			return p, err
		}
	}
	for _, d := range want.again {
		if p, err := f.fromInsert(ctx, settings, d); p != nil || err != nil {
			return p, err
		}
	}
	return nil, nil
}

// titlesOf returns a playlist and its titles that can play; nil titles if
// there are none.
func (f *feeder) titlesOf(ctx context.Context, id uuid.UUID) (storage.Playlist, map[uuid.UUID]storage.Media, error) {
	list, err := f.s.o.Store.GetPlaylist(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return list, nil, nil
	}
	if err != nil {
		return list, nil, err
	}
	all, err := f.s.o.Store.PlayableMedia(ctx, id)
	if err != nil {
		return list, nil, err
	}
	titles := map[uuid.UUID]storage.Media{}
	for _, m := range all {
		if f.usable(m) {
			titles[m.ID] = m
		}
	}
	// Reported once that there is nothing to play.
	if len(titles) == 0 {
		if !f.empty[id] {
			f.publish("error", map[string]any{"code": "playlist_empty", "playlist_id": id})
		}
		f.empty[id] = true
		return list, nil, nil
	}
	delete(f.empty, id)
	return list, titles, nil
}

func ordered(list storage.Playlist) bool {
	return list.Kind == storage.KindTracks && !list.Shuffle
}

// fromProgram takes a title of the playlist of a schedule or of the base.
func (f *feeder) fromProgram(ctx context.Context, config storage.Stream, settings storage.Settings,
	program Program, start time.Time, last *taken) (*prepared, error) {
	list, titles, err := f.titlesOf(ctx, program.Playlist)
	if titles == nil {
		return nil, err
	}
	meta := &taken{source: storage.SourceAutoDJ, list: program.Playlist, schedule: program.Schedule, day: program.Day}
	meta.info.ScheduleID = program.scheduleID()
	if ordered(list) {
		return f.inOrder(ctx, settings, titles, meta)
	}
	return f.draw(ctx, settings, config, titles, meta, start, last)
}

// position is where the stream is in a playlist, nil at its beginning.
func (f *feeder) position(ctx context.Context, playlist uuid.UUID) (*storage.PlaylistPosition, error) {
	if at, ok := f.positions[playlist]; ok {
		return at, nil
	}
	stored, found, err := f.s.o.Store.GetPosition(ctx, f.id, playlist)
	if err != nil {
		return nil, err
	}
	var at *storage.PlaylistPosition
	if found {
		at = &stored
	}
	f.positions[playlist] = at
	return at, nil
}

// after is the index of the entry that follows at.
func after(items []storage.PlaylistItem, at *storage.PlaylistPosition) int {
	if at == nil {
		return 0
	}
	for i, item := range items {
		if item.ID == at.ItemID {
			return i + 1
		}
	}
	return at.Position // the entry is gone: continue at its place
}

// hasRun reports whether a schedule keeps its own place in the playlist.
func hasRun(s *storage.Schedule) bool { return s != nil && (s.FromStart || !s.Repeat) }

// startOf is the minute the window of a schedule starts, -1 for all day.
func startOf(s *storage.Schedule) int {
	if s.StartMinute == nil {
		return -1
	}
	return *s.StartMinute
}

// sameRun reports whether the stored run is still the one of the schedule: a
// new day, another playlist or a window moved to another time start over.
func sameRun(run storage.ScheduleState, s *storage.Schedule, meta *taken) bool {
	return run.Day.Equal(meta.day) && run.PlaylistID == meta.list && run.StartMinute == startOf(s)
}

// inOrder takes the entry after the last one of the playlist.
func (f *feeder) inOrder(ctx context.Context, settings storage.Settings,
	titles map[uuid.UUID]storage.Media, meta *taken) (*prepared, error) {
	items, err := f.s.o.Store.PlaylistItems(ctx, meta.list)
	if err != nil {
		return nil, err
	}
	var at *storage.PlaylistPosition
	done, shared := 0, true
	if schedule := meta.schedule; hasRun(schedule) {
		if run, ok := f.runs[schedule.ID]; ok && sameRun(run, schedule, meta) {
			at, done, shared = &storage.PlaylistPosition{ItemID: run.ItemID, Position: run.Position}, run.Done, false
		} else if schedule.FromStart {
			shared = false
		}
	}
	if shared {
		if at, err = f.position(ctx, meta.list); err != nil {
			return nil, err
		}
	}
	once := meta.schedule != nil && !meta.schedule.Repeat
	start := after(items, at)
	for i := range len(items) {
		if once && done+i >= len(items) {
			return nil, nil // the run is through
		}
		index := (start + i) % len(items)
		if m, ok := titles[items[index].MediaID]; ok {
			meta.at = &storage.PlaylistPosition{ItemID: items[index].ID, Position: index}
			meta.done = done + i + 1
			return f.open(ctx, settings, m, meta, 0)
		}
	}
	return nil, nil
}

// draw picks by the rotation rules.
func (f *feeder) draw(ctx context.Context, settings storage.Settings, config storage.Stream,
	titles map[uuid.UUID]storage.Media, meta *taken, start time.Time, last *taken) (*prepared, error) {
	rules := RulesOf(settings)
	now := f.now()
	day := dayOf(start, config.Timezone)

	ids := make([]uuid.UUID, 0, len(titles))
	for id := range titles {
		ids = append(ids, id)
	}
	levels, err := f.s.o.Store.LevelsOn(ctx, day, ids)
	if err != nil {
		return nil, err
	}
	plays, err := f.s.o.Store.LastPlays(ctx, f.id, ids, now.Add(-rules.ArtistDistance))
	if err != nil {
		return nil, err
	}
	history := NewHistory()
	for _, p := range plays {
		history.Add(p.MediaID, p.Artist, p.At)
	}
	// The titles on air count already, although they may not be recorded yet.
	// A jingle in between does not let the song before it play again.
	before := last
	if f.lastMusic != nil && (last == nil || last.mediaType != storage.TypeMusic) {
		before = f.lastMusic
	}
	if last != nil {
		history.Add(last.info.MediaID, last.artist, now)
	}
	if before != nil {
		history.Add(before.info.MediaID, before.artist, now)
		history.Follows(before.info.MediaID, before.artist)
	}
	candidates := make([]Candidate, 0, len(ids))
	for _, m := range titles {
		level := levels[m.ID]
		if level == "" {
			level = storage.LevelLow
		}
		candidates = append(candidates, Candidate{ID: m.ID, Artist: m.Artist, Music: m.Type == storage.TypeMusic, Level: level})
	}
	choice, ok := Draw(candidates, history, start, rules, f.random)
	if !ok {
		return nil, nil
	}
	if choice.TooSmall && !f.tooSmall[meta.list] {
		f.publish("error", map[string]any{"code": "playlist_too_small", "playlist_id": meta.list})
	}
	f.tooSmall[meta.list] = choice.TooSmall
	return f.open(ctx, settings, titles[choice.ID], meta, 0)
}

// dayOf is the calendar day at a time in the zone of a stream, as the rotation
// plan stores days.
func dayOf(at time.Time, timezone string) time.Time {
	zone, err := time.LoadLocation(timezone)
	if err != nil {
		zone = time.UTC
	}
	year, month, day := at.In(zone).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// resume continues the title that played when the stream stopped.
func (f *feeder) resume(ctx context.Context, settings storage.Settings) (*prepared, error) {
	state, found, err := f.s.o.Store.Resume(ctx, f.id)
	if err != nil || !found {
		return nil, err
	}
	if f.now().Sub(state.SavedAt) > resumeWithin {
		return nil, f.s.o.Store.ClearResume(ctx, f.id)
	}
	m, err := f.s.o.Store.GetMedia(ctx, state.MediaID)
	if err != nil || !f.usable(m) || !bytes.Equal(m.Checksum, state.Checksum) {
		return nil, f.s.o.Store.ClearResume(ctx, f.id)
	}
	meta := &taken{source: state.Source, logID: state.LogID, resumed: true}
	if state.ScheduleID != nil {
		meta.info.ScheduleID = *state.ScheduleID
	}
	if state.InsertID != nil {
		meta.info.InsertID = *state.InsertID
	}
	p, err := f.open(ctx, settings, m, meta, time.Duration(state.PositionMS)*time.Millisecond)
	if p != nil {
		p.resumed = true
	}
	if errors.Is(err, errTitle) {
		return nil, nil
	}
	return p, err
}

// open starts decoding a title from the given position in its file. meta says
// which rule chose it.
func (f *feeder) open(ctx context.Context, settings storage.Settings, m storage.Media,
	meta *taken, resumeAt time.Duration) (*prepared, error) {
	start, end := Cuts(m, settings.SkipSilence)
	position := max(start, resumeAt)
	if position >= end {
		f.failTitle(m.ID, m.Checksum, "nothing left to play")
		return nil, errTitle
	}
	file, release, err := f.s.o.Files.Open(ctx, m)
	if err != nil {
		// A stream that stops cancels the work; the file is not at fault.
		if errors.Is(err, context.Canceled) {
			return nil, nil
		}
		f.failTitle(m.ID, m.Checksum, err.Error())
		return nil, errTitle
	}
	// A resume jumps in the file; a start cut is made on the samples.
	seek, skip := time.Duration(0), position
	if position > start {
		seek, skip = position, 0
	}
	decoder, err := audio.NewFileDecoder(m.Format, file, seek)
	if err != nil {
		release()
		return nil, err
	}
	gain := float32(1)
	if settings.LoudnessNormalization {
		gain = gainFor(settings.LoudnessTargetLUFS, m.LoudnessLUFS, m.PeakDB)
	}
	info := stream.TrackInfo{
		PlaybackID: uuid.New(), MediaID: m.ID, Artist: m.Artist, Title: m.Title,
		MediaType: m.Type, Duration: end - start, Offset: position - start,
		Blend:  m.Type != storage.TypeJingle && m.Type != storage.TypeAd,
		Source: meta.source, ScheduleID: meta.info.ScheduleID, InsertID: meta.info.InsertID,
	}
	if info.Blend {
		info.Display = m.Title
		if m.Artist != "" {
			info.Display = m.Artist + " - " + m.Title
		}
	}
	meta.info, meta.artist, meta.cut, meta.offset = info, m.Artist, start, position-start
	meta.checksum = m.Checksum
	meta.mediaType = m.Type
	part := cut{skip: audio.Frames(skip), length: audio.Frames(end - position)}
	return &prepared{track: newTrack(info, gain, decoder, part, release), meta: meta, since: f.now()}, nil
}

// Cuts is the part of a title that plays: the cuts set through the API, else
// the audible part the analysis found.
func Cuts(m storage.Media, skipSilence bool) (start, end time.Duration) {
	ms := func(v int) time.Duration { return time.Duration(v) * time.Millisecond }
	end = ms(m.DurationMS)
	if skipSilence && m.AudioStartMS != nil && m.AudioEndMS != nil {
		start, end = ms(*m.AudioStartMS), ms(*m.AudioEndMS)
	}
	if m.StartCutMS != nil {
		start = ms(*m.StartCutMS)
	}
	if m.EndCutMS != nil {
		end = min(ms(*m.EndCutMS), ms(m.DurationMS))
	}
	return start, end
}

func (f *feeder) publish(eventType string, data map[string]any) {
	f.s.o.Hub.Publish(utils.Event{Type: eventType, StreamID: &f.id, Data: data})
}

// account moves the counters and places on for a title that was taken, once.
func (f *feeder) account(ctx context.Context, meta *taken) {
	if meta == nil || meta.accounted || f.rules == nil {
		return
	}
	meta.accounted = true
	if meta.mediaType == storage.TypeMusic {
		f.lastMusic = meta
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
	defer cancel()
	if meta.afterDJ {
		f.resetInserts(ctx, meta.takenAt)
	}
	if meta.resumed {
		return
	}
	if meta.info.InsertID != uuid.Nil {
		f.ranInsert(ctx, meta)
		return
	}
	f.block = nil
	clear(f.ran)
	if meta.at != nil {
		f.savePlace(ctx, meta)
	}
	if meta.mediaType == storage.TypeMusic {
		f.countSong(ctx, meta.takenAt)
	}
}

// savePlace stores how far a title of a playlist in order got.
func (f *feeder) savePlace(ctx context.Context, meta *taken) {
	if schedule := meta.schedule; hasRun(schedule) {
		run := storage.ScheduleState{
			ScheduleID: schedule.ID, Day: meta.day, PlaylistID: meta.list, StartMinute: startOf(schedule),
			ItemID: meta.at.ItemID, Position: meta.at.Position, Done: meta.done,
		}
		f.runs[schedule.ID] = run
		f.logFailed(f.s.o.Store.SaveScheduleState(ctx, run))
		if schedule.FromStart {
			return
		}
	}
	f.positions[meta.list] = meta.at
	f.logFailed(f.s.o.Store.SavePosition(ctx, f.id, meta.list, *meta.at))
}

// logFailed reports an error of saving a counter or place. The schedule or
// playlist may just have been deleted.
func (f *feeder) logFailed(err error) {
	if err != nil && !errors.Is(err, storage.ErrNotFound) && !errors.Is(err, storage.ErrInvalid) {
		f.s.o.Logger.Error(f.s.o.Lang.T(i18n.LogAutoDJFailed), "stream", f.id, "error", err)
	}
}

// record stores what happened.
func (f *feeder) record(ctx context.Context, e stream.Event) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
	defer cancel()
	store := f.s.o.Store
	f.mu.Lock()
	meta := f.metas[e.Track.PlaybackID]
	if e.Kind == stream.TrackEnded {
		delete(f.metas, e.Track.PlaybackID)
	}
	f.mu.Unlock()
	var err error
	switch e.Kind {
	case stream.TrackStarted:
		if meta != nil {
			err = f.started(ctx, e, meta)
		}
	case stream.TrackProgress, stream.StreamStopping:
		if meta == nil {
			break
		}
		err = f.played(ctx, e, meta)
		if err == nil {
			err = store.SaveResume(ctx, storage.ResumeState{
				StreamID: f.id, MediaID: e.Track.MediaID, Checksum: meta.checksum, LogID: meta.logID, SavedAt: e.At,
				PositionMS: int((meta.cut + meta.offset + e.Played).Milliseconds()),
				Source:     meta.source, ScheduleID: optional(meta.info.ScheduleID), InsertID: optional(meta.info.InsertID),
			})
		}
	case stream.TrackEnded:
		if meta == nil {
			break
		}
		err = f.played(ctx, e, meta)
		if err == nil {
			err = store.ClearResume(ctx, f.id)
		}
	case stream.DJTookOver:
		err = store.ClearResume(ctx, f.id)
	case stream.DJEnded:
		f.endDJ(ctx, e.At)
	case stream.DJTitle:
		f.endDJ(ctx, e.At)
		var id int64
		id, err = store.AddLog(ctx, storage.LogEntry{
			StreamID: f.id, Source: storage.SourceDJ, Title: e.Title, DJName: e.DJName, StartedAt: e.At,
		})
		if err == nil {
			f.dj = &djEntry{id: id, started: e.At}
		}
	}
	if e.Kind == stream.StreamStopping {
		f.endDJ(ctx, e.At)
	}
	// ErrInvalid: the title on air was deleted for good in the meantime.
	f.logFailed(err)
}

func optional(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func (f *feeder) endDJ(ctx context.Context, at time.Time) {
	if f.dj == nil {
		return
	}
	if err := f.s.o.Store.SetPlayed(ctx, f.dj.id, int(at.Sub(f.dj.started).Milliseconds())); err != nil {
		f.s.o.Logger.Error(f.s.o.Lang.T(i18n.LogAutoDJFailed), "stream", f.id, "error", err)
	}
	f.dj = nil
}

// started logs a title, then moves the counters and places on.
func (f *feeder) started(ctx context.Context, e stream.Event, meta *taken) error {
	f.endDJ(ctx, e.At)
	meta.started = e.At
	defer f.account(ctx, meta)
	data := map[string]any{
		"playback_id": e.Track.PlaybackID, "media_id": e.Track.MediaID, "artist": e.Track.Artist, "title": e.Track.Title,
		"duration_ms": e.Track.Duration.Milliseconds(), "source": meta.source, "media_type": meta.mediaType,
	}
	if id := meta.info.ScheduleID; id != uuid.Nil {
		data["schedule_id"] = id
	}
	if id := meta.info.InsertID; id != uuid.Nil {
		data["insert_id"] = id
	}
	f.publish("track.started", data)
	if meta.logID != nil {
		return nil // continues after a restart
	}
	id, err := f.s.o.Store.AddLog(ctx, storage.LogEntry{
		StreamID: f.id, MediaID: &meta.info.MediaID, MediaType: &meta.mediaType, Source: meta.source,
		Artist: meta.info.Artist, Title: meta.info.Title, StartedAt: e.At,
	})
	if err != nil {
		return err
	}
	meta.logID = &id
	return nil
}

// played updates the log and counts the use once it played long enough.
func (f *feeder) played(ctx context.Context, e stream.Event, meta *taken) error {
	total := meta.offset + e.Played
	if meta.logID != nil {
		if err := f.s.o.Store.SetPlayed(ctx, *meta.logID, int(total.Milliseconds())); err != nil {
			return err
		}
	}
	short := meta.info.Duration < countAfter && total >= meta.info.Duration-time.Second
	if meta.counted || (total < countAfter && !short) {
		return nil
	}
	meta.counted = true
	return f.s.o.Store.RecordPlay(ctx, f.id, meta.info.MediaID, meta.started)
}
