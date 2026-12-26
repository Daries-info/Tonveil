package library

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// A check compares a storage location with the database. It never deletes,
// moves or adds anything.

// CheckProgress counts what a check found so far.
type CheckProgress struct {
	Missing  int `json:"missing"`
	Restored int `json:"restored"`
	// Moved files were moved here by hand from another storage location.
	Moved int `json:"moved"`
	// Foreign files belong to no title.
	Foreign int `json:"foreign"`
	Errors  int `json:"errors"`
	// Complete says that the whole location was read without errors; only
	// then titles count as missing.
	Complete bool `json:"complete"`
}

// Map is the progress as it is stored and reported.
func (p CheckProgress) Map() map[string]any {
	return map[string]any{
		"missing": p.Missing, "restored": p.Restored, "moved": p.Moved, "foreign": p.Foreign,
		"errors": p.Errors, "complete": p.Complete,
	}
}

// Checking returns the progress of a running check.
func (l *Library) Checking(id uuid.UUID) (CheckProgress, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, ok := l.checking[id]
	if !ok {
		return CheckProgress{}, false
	}
	return *p, true
}

// Check looks in the background for missing, returned and moved files.
func (l *Library) Check(ctx context.Context, loc storage.Location) error {
	release, ok := l.use(loc.ID)
	if !ok {
		return refuse(CodeBusy, i18n.ErrFolderBusy)
	}
	root, err := l.open(ctx, loc)
	if err != nil {
		release()
		return err
	}
	l.mu.Lock()
	if _, running := l.checking[loc.ID]; running || l.ctx.Err() != nil {
		l.mu.Unlock()
		_ = root.Close()
		release()
		return refuse(CodeBusy, i18n.ErrCheckRunning)
	}
	progress := &CheckProgress{}
	l.checking[loc.ID] = progress
	l.mu.Unlock()

	l.wg.Go(func() {
		defer release()
		defer root.Close()
		l.publish("library.check", map[string]any{"location_id": loc.ID, "state": "running"})
		err := l.check(l.ctx, loc, root, progress)
		l.mu.Lock()
		result := *progress
		l.mu.Unlock()
		// Stored while the check still counts as running: whoever sees it as
		// over must not read the result of the one before.
		if l.ctx.Err() == nil {
			if err != nil {
				l.o.Logger.Error(l.o.Lang.T(i18n.LogLibraryFailed), "location", loc.ID, "error", err)
			}
			err = l.o.Store.SaveCheck(l.ctx, loc.ID, result.Map())
			if err != nil && !errors.Is(err, storage.ErrNotFound) {
				l.o.Logger.Error(l.o.Lang.T(i18n.LogLibraryFailed), "location", loc.ID, "error", err)
			}
		}
		l.mu.Lock()
		delete(l.checking, loc.ID)
		l.mu.Unlock()
		if l.ctx.Err() != nil {
			return
		}
		data := result.Map()
		data["location_id"], data["state"] = loc.ID, "finished"
		l.publish("library.check", data)
		l.Wake()
		l.changed()
	})
	return nil
}

func (l *Library) count(progress *CheckProgress, change func(*CheckProgress)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	change(progress)
}

func (l *Library) check(ctx context.Context, loc storage.Location, root *os.Root, progress *CheckProgress) error {
	type found struct {
		path string
		info fs.FileInfo
	}
	var files []found
	errs := 0
	l.walk(ctx, loc.ID, root, ".", nil, &errs, func(name string, info fs.FileInfo) {
		files = append(files, found{name, info})
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	l.count(progress, func(p *CheckProgress) { p.Errors += errs })

	known, err := l.o.Store.MediaOfLocation(ctx, loc.ID)
	if err != nil {
		return err
	}
	byPath := map[string]storage.Media{}
	for _, m := range known {
		byPath[m.Path] = m
	}
	for _, f := range files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		m, exists := byPath[f.path]
		if exists {
			delete(byPath, f.path)
			if m.State != storage.StateMissing {
				continue
			}
		} else {
			// The server names files after their title; a replaced file has a
			// suffix behind the id.
			name := path.Base(f.path)
			id, err := uuid.Parse(name[:min(len(name), 36)])
			if err == nil {
				m, err = l.o.Store.GetMedia(ctx, id)
			}
			// Only a file that is certainly gone from its place was moved.
			if err != nil || l.presence(ctx, m) != fileGone {
				l.count(progress, func(p *CheckProgress) { p.Foreign++ })
				continue
			}
		}
		if err := l.takeBack(ctx, loc, root, f.path, f.info, m, progress); err != nil {
			return err
		}
	}

	if errs > 0 {
		return nil
	}
	for _, m := range byPath {
		if m.State == storage.StateRemoved || m.State == storage.StateMissing {
			continue
		}
		marked := false
		// Locked, so changes made through the API meanwhile are kept.
		err := l.o.Store.InTx(ctx, func(q storage.Queries) error {
			current, err := q.LockMedia(ctx, m.ID)
			if errors.Is(err, storage.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if current.LocationID != loc.ID || current.Path != m.Path || current.State == storage.StateRemoved {
				return nil
			}
			// An upload may have put it there since the list was read.
			if _, err := run(&l.guard, ctx, loc.ID, func() (fs.FileInfo, error) { return root.Lstat(m.Path) }); !errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			current.State = storage.StateMissing
			marked = true
			return q.UpdateMedia(ctx, current)
		})
		if err != nil {
			return err
		}
		if marked {
			l.count(progress, func(p *CheckProgress) { p.Missing++ })
		}
	}
	l.count(progress, func(p *CheckProgress) { p.Complete = true })
	return nil
}

// takeBack gives a title the file found for it, if it holds the same audio.
func (l *Library) takeBack(ctx context.Context, loc storage.Location, root *os.Root, name string,
	info fs.FileInfo, m storage.Media, progress *CheckProgress) error {
	format, ok := audio.FileFormats[strings.ToLower(path.Ext(name))]
	if !ok {
		l.count(progress, func(p *CheckProgress) { p.Foreign++ })
		return nil
	}
	moved := m.LocationID != loc.ID || m.Path != name
	checksum := m.Checksum
	if moved || info.Size() != m.Size || !info.ModTime().Truncate(time.Microsecond).Equal(m.ModifiedAt) {
		file, err := run(&l.guard, ctx, loc.ID, func() (*os.File, error) { return root.Open(name) })
		if err != nil {
			l.count(progress, func(p *CheckProgress) { p.Errors++ })
			return nil
		}
		defer file.Close()
		if checksum, err = l.checksum(ctx, loc.ID, file); err != nil {
			l.count(progress, func(p *CheckProgress) { p.Errors++ })
			return nil
		}
		if !sameContent(checksum, m.Checksum) {
			sum, err := audioHash(ctx, format, file)
			switch {
			case errors.Is(err, errNoAudio) || (err == nil && !sameContent(sum, m.AudioHash)):
				l.count(progress, func(p *CheckProgress) { p.Foreign++ })
				return nil
			case err != nil:
				l.count(progress, func(p *CheckProgress) { p.Errors++ })
				return nil
			}
		}
	}

	err := l.o.Store.InTx(ctx, func(q storage.Queries) error {
		current, err := q.LockMedia(ctx, m.ID)
		if errors.Is(err, storage.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		// Changed by someone else meanwhile: the next check looks again.
		if current.LocationID != m.LocationID || current.Path != m.Path {
			return nil
		}
		reanalyse := current.Format != format || current.AudioStartMS == nil
		current.LocationID, current.Path, current.Format, current.Checksum = loc.ID, name, format, checksum
		current.Size, current.ModifiedAt = info.Size(), info.ModTime()
		if reanalyse {
			current.AudioStartMS, current.AudioEndMS = nil, nil
		}
		switch {
		case current.State == storage.StateRemoved:
		case reanalyse:
			current.State, current.Error = storage.StatePending, ""
		default:
			current.State, current.Error = current.StateFor(), ""
		}
		return q.UpdateMedia(ctx, current)
	})
	if err != nil {
		return err
	}
	l.count(progress, func(p *CheckProgress) {
		if moved {
			p.Moved++
		} else {
			p.Restored++
		}
	})
	return nil
}

// DeleteFile removes the file of a title from its location.
func (l *Library) DeleteFile(ctx context.Context, m storage.Media) error {
	release, ok := l.use(m.LocationID)
	if !ok {
		return refuse(CodeBusy, i18n.ErrFolderBusy)
	}
	defer release()
	loc, err := l.o.Store.GetLocation(ctx, m.LocationID)
	if err != nil {
		return err
	}
	root, err := l.open(ctx, loc)
	if err != nil {
		return err
	}
	defer root.Close()
	_, err = run(&l.guard, ctx, loc.ID, func() (struct{}, error) { return struct{}{}, root.Remove(m.Path) })
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return refuse(CodeUnavailable, i18n.ErrLocationUnavailable, loc.Name)
	}
	return nil
}
