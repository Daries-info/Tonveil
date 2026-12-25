package autodj

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"os"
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
	// maxBackoff bounds the pause after titles that could not be started.
	maxBackoff = time.Minute
	dbTimeout  = 10 * time.Second
)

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

// Changed makes every running stream choose its next title again, e.g. after
// titles, playlists or the queue changed.
func (s *Service) Changed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range s.feeders {
		f.invalidate()
	}
}

// Attach creates the feeder of a starting stream.
func (s *Service) Attach(st *stream.Stream) stream.Feeder {
	f := &feeder{
		s: s, stream: st, id: st.ID,
		events:  make(chan stream.Event, 256),
		changed: make(chan struct{}, 1),
		wake:    make(chan struct{}, 1),
		quit:    make(chan struct{}),
		done:    make(chan struct{}),
		failed:  map[uuid.UUID]time.Time{},
		random:  rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())),
	}
	s.mu.Lock()
	s.feeders[st.ID] = f
	s.mu.Unlock()
	go f.run()
	return f
}

// taken is what belongs to a title beyond its audio.
type taken struct {
	info   stream.TrackInfo
	artist string
	source string
	entry  *uuid.UUID // queue entry
	list   uuid.UUID  // playlist that plays in order
	at     *storage.PlaylistPosition
	logID  *int64
	// cut is where the title starts in its file, offset how much of it was
	// played before this start.
	cut     time.Duration
	offset  time.Duration
	counted bool
	started time.Time
}

type prepared struct {
	track *track
	meta  *taken
	// base is the playlist the title was chosen from.
	base    uuid.UUID
	since   time.Time
	resumed bool
}

type djEntry struct {
	id      int64
	started time.Time
}

// feeder chooses, decodes and records the titles of one stream. Everything but
// the slot of the next title belongs to its goroutine.
type feeder struct {
	s      *Service
	stream *stream.Stream
	id     uuid.UUID

	events  chan stream.Event
	changed chan struct{}
	wake    chan struct{}
	quit    chan struct{}
	done    chan struct{}

	mu   sync.Mutex
	next *prepared
	// last is the title handed to the loop most recently, takes counts them.
	last  *taken
	takes int

	// owned by run
	// stale says that the prepared title has to be chosen again.
	stale    bool
	onAir    *taken
	dj       *djEntry
	failed   map[uuid.UUID]time.Time
	backoff  time.Duration
	retryAt  time.Time
	tried    bool // the saved position was looked at
	tooSmall bool
	empty    bool
	random   *rand.Rand
}

func (f *feeder) invalidate() {
	select {
	case f.changed <- struct{}{}:
	default:
	}
}

// Take hands the prepared title to the loop.
func (f *feeder) Take() stream.Track {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.next == nil {
		return nil
	}
	if ready, _ := f.next.track.ready(); !ready {
		return nil
	}
	p := f.next
	f.next, f.last = nil, p.meta
	f.takes++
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
			for {
				select {
				case e := <-f.events:
					f.record(saveCtx, e)
				default:
					f.drop()
					return
				}
			}
		case e := <-f.events:
			f.record(ctx, e)
		case <-f.changed:
			f.stale = true
			f.backoff, f.retryAt = 0, time.Time{}
		case <-f.wake:
		case <-tick.C:
		}
		if ctx.Err() == nil {
			f.prepare(ctx, f.stream.Config())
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

// prepare makes sure the next title is decoding. A prepared title that has to
// be chosen again stays available until the new one can play: opening a file
// may take long, and a change must never cause silence.
func (f *feeder) prepare(ctx context.Context, config storage.Stream) {
	base := uuid.Nil
	if config.BasePlaylistID != nil {
		base = *config.BasePlaylistID
	}

	f.mu.Lock()
	next, last, takes := f.next, f.last, f.takes
	f.mu.Unlock()
	if next != nil {
		_, failed := next.track.ready()
		switch {
		case failed:
			f.failTitle(next.meta.info.MediaID, "no audio")
			f.drop()
			return
		case !config.AutoDJEnabled:
			f.drop()
			return
		case next.resumed:
			// The title that goes on where it stopped is not chosen again.
			f.stale = false
			return
		case next.base != base:
			f.stale = true
		case time.Since(next.since) > recheckAfter:
			m, err := f.s.o.Store.GetMedia(ctx, next.meta.info.MediaID)
			if err != nil || m.State != storage.StateReady {
				f.stale = true
			} else {
				next.since = time.Now()
			}
		}
		if !f.stale {
			return
		}
	}
	if !config.AutoDJEnabled || time.Now().Before(f.retryAt) {
		return
	}

	p, err := f.choose(ctx, config, base, last)
	if err != nil {
		if ctx.Err() == nil {
			f.s.o.Logger.Error(f.s.o.Lang.T(i18n.LogAutoDJFailed), "stream", f.id, "error", err)
			f.delay()
		}
		return
	}
	if p == nil {
		// Nothing to choose from: the old choice must not stay. After a file
		// that would not open it does, until another one is found.
		if !time.Now().Before(f.retryAt) {
			f.drop()
			f.stale = false
		}
		return
	}
	f.backoff = 0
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

// await waits until a title can play; false if it never will.
func (f *feeder) await(ctx context.Context, p *prepared) bool {
	deadline := time.Now().Add(dbTimeout)
	for ctx.Err() == nil && time.Now().Before(deadline) {
		ready, failed := p.track.ready()
		switch {
		case ready:
			return true
		case failed:
			f.failTitle(p.meta.info.MediaID, "no audio")
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

func (f *feeder) delay() {
	f.backoff = min(maxBackoff, max(time.Second, 2*f.backoff))
	f.retryAt = time.Now().Add(f.backoff)
}

func (f *feeder) failTitle(id uuid.UUID, reason string) {
	f.failed[id] = time.Now().Add(10 * time.Minute)
	f.s.o.Logger.Warn(f.s.o.Lang.T(i18n.LogMediaFailed), "stream", f.id, "media", id, "error", reason)
	f.delay()
}

func (f *feeder) usable(m storage.Media) bool {
	until, failed := f.failed[m.ID]
	if failed && time.Now().After(until) {
		delete(f.failed, m.ID)
		failed = false
	}
	return m.State == storage.StateReady && !failed
}

// choose picks the next title: the saved one after a restart, then requested
// ones, then the base playlist.
func (f *feeder) choose(ctx context.Context, config storage.Stream, base uuid.UUID, last *taken) (*prepared, error) {
	ctx, cancel := context.WithTimeout(ctx, dbTimeout)
	defer cancel()
	settings, err := f.s.o.Store.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	if !f.tried {
		p, err := f.resume(ctx, settings, base)
		if err != nil {
			return nil, err
		}
		f.tried = true
		if p != nil {
			return p, nil
		}
	}

	queue, err := f.s.o.Store.Queue(ctx, f.id)
	if err != nil {
		return nil, err
	}
	for _, entry := range queue {
		if last != nil && last.entry != nil && *last.entry == entry.ID {
			continue // on air, removed from the queue in a moment
		}
		m, err := f.s.o.Store.GetMedia(ctx, entry.MediaID)
		if err != nil {
			return nil, err
		}
		if f.usable(m) {
			id := entry.ID
			return f.open(ctx, settings, base, m, &taken{source: storage.SourceQueue, entry: &id}, 0)
		}
	}

	if base == uuid.Nil {
		f.nothing(true)
		return nil, nil
	}
	list, err := f.s.o.Store.GetPlaylist(ctx, base)
	if errors.Is(err, storage.ErrNotFound) {
		f.nothing(true)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	all, err := f.s.o.Store.PlayableMedia(ctx, base)
	if err != nil {
		return nil, err
	}
	titles := map[uuid.UUID]storage.Media{}
	for _, m := range all {
		if f.usable(m) {
			titles[m.ID] = m
		}
	}
	if len(titles) == 0 {
		f.nothing(true)
		return nil, nil
	}
	f.nothing(false)
	if list.Kind == storage.KindTracks && !list.Shuffle {
		return f.inOrder(ctx, settings, base, titles, last)
	}
	return f.draw(ctx, settings, config, base, titles, last)
}

// nothing reports once that there is nothing to play.
func (f *feeder) nothing(empty bool) {
	if empty && !f.empty {
		f.publish("error", map[string]any{"code": "playlist_empty"})
	}
	f.empty = empty
}

// inOrder takes the entry after the last one of the playlist.
func (f *feeder) inOrder(ctx context.Context, settings storage.Settings, base uuid.UUID,
	titles map[uuid.UUID]storage.Media, last *taken) (*prepared, error) {
	items, err := f.s.o.Store.PlaylistItems(ctx, base)
	if err != nil {
		return nil, err
	}
	var at *storage.PlaylistPosition
	if last != nil && last.at != nil && last.list == base {
		at = last.at // not yet stored
	} else if stored, found, err := f.s.o.Store.GetPosition(ctx, f.id, base); err != nil {
		return nil, err
	} else if found {
		at = &stored
	}
	start := 0
	if at != nil {
		start = at.Position // the entry is gone: continue at its place
		for i, item := range items {
			if item.ID == at.ItemID {
				start = i + 1
				break
			}
		}
	}
	for i := range len(items) {
		item := items[(start+i)%len(items)]
		if m, ok := titles[item.MediaID]; ok {
			position := storage.PlaylistPosition{ItemID: item.ID, Position: (start + i) % len(items)}
			return f.open(ctx, settings, base, m, &taken{source: storage.SourceAutoDJ, list: base, at: &position}, 0)
		}
	}
	return nil, nil
}

// draw picks by the rotation rules.
func (f *feeder) draw(ctx context.Context, settings storage.Settings, config storage.Stream, base uuid.UUID,
	titles map[uuid.UUID]storage.Media, last *taken) (*prepared, error) {
	rules := RulesOf(settings)
	now := time.Now()
	// The title starts when the one on air ends.
	start := now
	if last != nil {
		start = now.Add(last.info.Duration - last.info.Offset)
	}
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
	// The title on air counts already, although it is not recorded yet.
	if last != nil {
		history.Add(last.info.MediaID, last.artist, now)
		history.Follows(last.info.MediaID, last.artist)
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
	if choice.TooSmall && !f.tooSmall {
		f.publish("error", map[string]any{"code": "playlist_too_small"})
	}
	f.tooSmall = choice.TooSmall
	return f.open(ctx, settings, base, titles[choice.ID], &taken{source: storage.SourceAutoDJ}, 0)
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
func (f *feeder) resume(ctx context.Context, settings storage.Settings, base uuid.UUID) (*prepared, error) {
	state, found, err := f.s.o.Store.Resume(ctx, f.id)
	if err != nil || !found {
		return nil, err
	}
	if time.Since(state.SavedAt) > resumeWithin {
		return nil, f.s.o.Store.ClearResume(ctx, f.id)
	}
	m, err := f.s.o.Store.GetMedia(ctx, state.MediaID)
	if err != nil || !f.usable(m) {
		return nil, f.s.o.Store.ClearResume(ctx, f.id)
	}
	meta := &taken{source: storage.SourceAutoDJ, logID: state.LogID}
	p, err := f.open(ctx, settings, base, m, meta, time.Duration(state.PositionMS)*time.Millisecond)
	if p != nil {
		p.resumed = true
	}
	return p, err
}

// open starts decoding a title from the given position in its file.
func (f *feeder) open(ctx context.Context, settings storage.Settings, base uuid.UUID, m storage.Media,
	meta *taken, resumeAt time.Duration) (*prepared, error) {
	start, end := Cuts(m, settings.SkipSilence)
	position := max(start, resumeAt)
	if position >= end {
		f.failTitle(m.ID, "nothing left to play")
		return nil, nil
	}
	file, release, err := f.s.o.Files.Open(ctx, m)
	if err != nil {
		// A stream that stops cancels the work; the file is not at fault.
		if !errors.Is(err, context.Canceled) {
			f.failTitle(m.ID, err.Error())
		}
		return nil, nil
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
		MediaID: m.ID, Artist: m.Artist, Title: m.Title, Duration: end - start, Offset: position - start,
	}
	if m.Type != storage.TypeJingle && m.Type != storage.TypeAd {
		info.Display = m.Title
		if m.Artist != "" {
			info.Display = m.Artist + " - " + m.Title
		}
	}
	meta.info, meta.artist, meta.cut, meta.offset = info, m.Artist, start, position-start
	part := cut{skip: audio.Frames(skip), length: audio.Frames(end - position)}
	return &prepared{track: newTrack(info, gain, decoder, part, release), meta: meta, base: base, since: time.Now()}, nil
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
	if f.s.o.Hub != nil {
		f.s.o.Hub.Publish(utils.Event{Type: eventType, StreamID: &f.id, Data: data})
	}
}

// record stores what happened.
func (f *feeder) record(ctx context.Context, e stream.Event) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dbTimeout)
	defer cancel()
	store := f.s.o.Store
	var err error
	switch e.Kind {
	case stream.TrackStarted:
		err = f.started(ctx, e)
	case stream.TrackProgress, stream.StreamStopping:
		if f.onAir == nil || f.onAir.info.MediaID != e.Track.MediaID {
			break
		}
		err = f.played(ctx, e)
		if err == nil {
			err = store.SaveResume(ctx, storage.ResumeState{
				StreamID: f.id, MediaID: e.Track.MediaID, LogID: f.onAir.logID, SavedAt: e.At,
				PositionMS: int((f.onAir.cut + f.onAir.offset + e.Played).Milliseconds()),
			})
		}
		if e.Kind == stream.StreamStopping {
			f.onAir = nil
		}
	case stream.TrackEnded:
		if f.onAir == nil || f.onAir.info.MediaID != e.Track.MediaID {
			break
		}
		err = f.played(ctx, e)
		if err == nil {
			err = store.ClearResume(ctx, f.id)
		}
		f.onAir = nil
	case stream.DJTookOver:
		err = store.ClearResume(ctx, f.id)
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
	if err != nil && !errors.Is(err, storage.ErrNotFound) && !errors.Is(err, storage.ErrInvalid) {
		f.s.o.Logger.Error(f.s.o.Lang.T(i18n.LogAutoDJFailed), "stream", f.id, "error", err)
	}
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

func (f *feeder) started(ctx context.Context, e stream.Event) error {
	f.endDJ(ctx, e.At)
	f.mu.Lock()
	meta := f.last
	f.mu.Unlock()
	if meta == nil || meta.info.MediaID != e.Track.MediaID {
		return nil
	}
	f.onAir, meta.started = meta, e.At
	store := f.s.o.Store
	if meta.entry != nil {
		if err := store.Dequeue(ctx, f.id, *meta.entry); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return err
		}
		f.publish("autodj.queue", map[string]any{})
	}
	if meta.at != nil {
		if err := store.SavePosition(ctx, f.id, meta.list, *meta.at); err != nil {
			return err
		}
	}
	f.publish("track.started", map[string]any{
		"media_id": e.Track.MediaID, "artist": e.Track.Artist, "title": e.Track.Title,
		"duration_ms": e.Track.Duration.Milliseconds(),
	})
	if meta.logID != nil {
		return nil // continues after a restart
	}
	id, err := store.AddLog(ctx, storage.LogEntry{
		StreamID: f.id, MediaID: &meta.info.MediaID, Source: meta.source,
		Artist: meta.info.Artist, Title: meta.info.Title, StartedAt: e.At,
	})
	if err != nil {
		return err
	}
	meta.logID = &id
	return nil
}

// played updates the log and counts the use once it played long enough.
func (f *feeder) played(ctx context.Context, e stream.Event) error {
	meta := f.onAir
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
