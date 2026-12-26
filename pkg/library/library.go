// Package library manages the titles on disk: storage locations, uploads,
// import folders and the analysis.
package library

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// maxUploads is how many uploads run at the same time.
const maxUploads = 4

// Options configure a Library.
type Options struct {
	Store  *storage.Store
	Hub    *utils.Hub
	Logger *slog.Logger
	Lang   i18n.Lang
	// MediaDir is the directory that holds all storage locations.
	MediaDir string
	// CacheDir holds local copies of titles being analysed or played.
	CacheDir string
	// OnChange is called when titles change their state.
	OnChange func()
}

// Library manages the titles.
type Library struct {
	o     Options
	guard guard
	// run tells the unfinished copies of this process from older ones.
	run string

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	wake   chan struct{}

	uploads chan struct{}
	// insert keeps uploads and imports from adding the same file twice.
	insert sync.Mutex

	mu sync.Mutex
	// reserved counts the bytes of files being copied per file system.
	reserved map[uint64]int64
	// folders counts the work in each folder; -1 marks one being changed.
	folders  map[uuid.UUID]int
	checking map[uuid.UUID]*CheckProgress

	// commit runs a transaction; tests replace it to provoke failures.
	commit func(ctx context.Context, fn func(storage.Queries) error) error
	// analysis is held while a title is analysed.
	analysis chan struct{}
	titles   map[uuid.UUID]*titleLock
	imports  importer
}

// New creates a library. Call Start to run the analysis.
func New(o Options) *Library {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Lang == "" {
		o.Lang = i18n.Default
	}
	ctx, cancel := context.WithCancel(context.Background())
	l := &Library{
		o:        o,
		guard:    guard{hanging: map[uuid.UUID]int{}},
		run:      uuid.NewString()[:8],
		ctx:      ctx,
		cancel:   cancel,
		wake:     make(chan struct{}, 1),
		uploads:  make(chan struct{}, maxUploads),
		reserved: map[uint64]int64{},
		folders:  map[uuid.UUID]int{},
		checking: map[uuid.UUID]*CheckProgress{},
		imports:  newImporter(),
		analysis: make(chan struct{}, 1),
		titles:   map[uuid.UUID]*titleLock{},
	}
	l.commit = func(ctx context.Context, fn func(storage.Queries) error) error { return o.Store.InTx(ctx, fn) }
	return l
}

// Start empties the cache, removes unfinished copies, and then analyses waiting
// titles and reads the import folders in the background.
func (l *Library) Start() error {
	if err := l.clearCache(); err != nil {
		return err
	}
	locations, err := l.o.Store.ListLocations(l.ctx)
	if err != nil {
		return err
	}
	// In the background: a dead network share must not delay the start.
	l.wg.Go(func() {
		for _, loc := range locations {
			l.removeLeftovers(l.ctx, loc)
		}
	})
	l.wg.Go(l.work)
	l.wg.Go(l.importLoop)
	return nil
}

// Close stops checks, imports and the analysis.
func (l *Library) Close() {
	l.cancel()
	l.wg.Wait()
}

// Wake lets the analysis look for new titles.
func (l *Library) Wake() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

func (l *Library) changed() {
	if l.o.OnChange != nil {
		l.o.OnChange()
	}
}

func (l *Library) publish(eventType string, data map[string]any) {
	if l.o.Hub != nil {
		l.o.Hub.Publish(utils.Event{Type: eventType, Data: data})
	}
}

// work analyses one title after the other. The queue is the state in the
// database, so it survives restarts.
func (l *Library) work() {
	retry := time.NewTicker(time.Minute)
	defer retry.Stop()
	// unreachable titles are tried again on the next tick.
	skip := map[uuid.UUID]bool{}
	for l.ctx.Err() == nil {
		pending, err := l.o.Store.PendingMedia(l.ctx, len(skip)+1)
		if err != nil && l.ctx.Err() == nil {
			l.o.Logger.Error(l.o.Lang.T(i18n.LogLibraryFailed), "error", err)
		}
		var next *storage.Media
		for _, m := range pending {
			if !skip[m.ID] {
				next = &m
				break
			}
		}
		if next != nil && err == nil {
			if !l.analyseOne(*next) {
				skip[next.ID] = true
			}
			continue
		}
		select {
		case <-l.ctx.Done():
		case <-l.wake:
		case <-retry.C:
			clear(skip)
		}
	}
}

// analyseOne reports false if the title cannot be handled right now.
func (l *Library) analyseOne(m storage.Media) bool {
	done, err := l.analysisSlot(l.ctx)
	if err != nil {
		return false
	}
	defer done()
	file, release, err := l.Open(l.ctx, m)
	if err != nil {
		return false
	}
	defer release()
	result, err := analyse(l.ctx, m.Format, file)
	if l.ctx.Err() != nil {
		return false
	}
	if err != nil {
		m.State, m.Error = storage.StateFailed, err.Error()
	} else {
		m.State, m.Error = storage.StateReady, ""
		result.apply(&m)
	}
	state, saveErr := l.o.Store.SaveAnalysis(l.ctx, m)
	if saveErr != nil {
		l.o.Logger.Error(l.o.Lang.T(i18n.LogLibraryFailed), "media", m.ID, "error", saveErr)
		return false
	}
	switch state {
	case "":
		return true
	case storage.StateReady:
		l.publish("media.ready", map[string]any{"media_id": m.ID})
	case storage.StateNeedsInfo:
		l.publish("media.needs_info", map[string]any{"media_id": m.ID})
	default:
		l.o.Logger.Warn(l.o.Lang.T(i18n.LogMediaFailed), "media", m.ID, "error", err)
		l.publish("media.failed", map[string]any{"media_id": m.ID, "reason": m.Error})
	}
	l.changed()
	return true
}
