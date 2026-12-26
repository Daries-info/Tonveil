package library

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// Replacement is a new file for a title that otherwise stays what it is.
type Replacement struct {
	MediaID uuid.UUID
	Body    io.Reader
	// Size is the exact number of bytes of Body.
	Size     int64
	Filename string
	// Received is called once Body has been read completely; storing, decoding
	// and analysing it may take long. done is called when that is over.
	Received func() (done func())
	// Commit runs inside the transaction that switches the title to the new
	// file; its context is that of the transaction.
	Commit func(ctx context.Context, q storage.Queries, before, after storage.Media) error
}

// Replace gives a title another file. The new file is stored and analysed
// first: until the switch the title plays the old one, and if anything fails
// nothing has changed. Cuts were made for the old file and are cleared.
func (l *Library) Replace(ctx context.Context, r Replacement) (storage.Media, error) {
	var none storage.Media
	// Nothing is read for a title that cannot take a file.
	old, err := l.replaceable(ctx, r.MediaID)
	if err != nil {
		return none, err
	}
	select {
	case l.uploads <- struct{}{}:
	default:
		return none, refuse(CodeBusy, i18n.ErrUploadsBusy)
	}
	received := sync.OnceFunc(func() { <-l.uploads })
	defer received()
	name, format, err := l.accept(ctx, r.Filename, r.Size)
	if err != nil {
		return none, err
	}
	// The title stays in its location if that can take the file.
	t, err := l.choose(ctx, &old.LocationID, r.Size)
	if err != nil {
		t, err = l.choose(ctx, nil, r.Size)
	}
	if err != nil {
		return none, err
	}
	defer t.release()
	defer t.root.Close()

	done := func() {}
	defer func() { done() }()
	file, err := l.stage(ctx, t, format, r.Body, r.Size, func() {
		if r.Received != nil {
			done = r.Received()
		}
	})
	if err != nil {
		if ctx.Err() != nil {
			return none, ctx.Err()
		}
		if errors.Is(err, errNoAudio) {
			return none, refuse(CodeFormat, i18n.ErrMediaFormat)
		}
		return none, err
	}
	defer l.discard(t, file)
	// The analysis has its own queue; it must not hold up uploads.
	received()
	if err := l.unclaimed(ctx, file.audioHash, r.MediaID); err != nil {
		return none, err
	}
	result, err := l.analyseStaged(ctx, storage.Media{ID: r.MediaID, LocationID: t.loc.ID, Path: file.temp, Format: format})
	if err != nil {
		return none, err
	}
	return l.exchange(ctx, r, t, file, result, format, name)
}

// replaceable returns a title that may get another file.
func (l *Library) replaceable(ctx context.Context, id uuid.UUID) (storage.Media, error) {
	m, err := l.o.Store.GetMedia(ctx, id)
	if err == nil && m.State == storage.StateRemoved {
		err = refuse(CodeOverlap, i18n.ErrReplaceRemoved)
	}
	return m, err
}

// unclaimed refuses audio that another title already has.
func (l *Library) unclaimed(ctx context.Context, audioHash []byte, id uuid.UUID) error {
	other, err := l.o.Store.MediaByAudioHash(ctx, audioHash)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		return nil
	case err != nil:
		return err
	case other.ID == id:
		return nil
	}
	return duplicate(other)
}

// analyseStaged analyses a file that is not part of the library yet. The
// request and a shutdown end it.
func (l *Library) analyseStaged(ctx context.Context, m storage.Media) (Analysis, error) {
	var none Analysis
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(l.ctx, cancel)
	defer stop()
	done, err := l.analysisSlot(ctx)
	if err != nil {
		return none, err
	}
	defer done()
	file, release, err := l.Open(ctx, m)
	if err != nil {
		return none, err
	}
	defer release()
	result, err := analyse(ctx, m.Format, file)
	if ctx.Err() != nil {
		return none, ctx.Err()
	}
	if err != nil {
		l.o.Logger.Warn(l.o.Lang.T(i18n.LogMediaFailed), "media", m.ID, "error", err)
		return none, refuse(CodeFormat, i18n.ErrMediaBroken)
	}
	return result, nil
}

// analysisSlot waits until no other title is analysed.
func (l *Library) analysisSlot(ctx context.Context) (done func(), err error) {
	select {
	case l.analysis <- struct{}{}:
		return func() { <-l.analysis }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// exchange switches a title to the analysed file and deletes the old one.
func (l *Library) exchange(ctx context.Context, r Replacement, t target, s staged, a Analysis,
	format, original string) (storage.Media, error) {
	var none, before, stored storage.Media
	unlock := l.LockTitle(r.MediaID)
	defer unlock()
	l.insert.Lock()
	defer l.insert.Unlock()

	old, err := l.replaceable(ctx, r.MediaID)
	if err != nil {
		return none, err
	}
	if err := l.unclaimed(ctx, s.audioHash, r.MediaID); err != nil {
		return none, err
	}
	if ctx.Err() != nil {
		return none, ctx.Err()
	}

	// From here on nothing is cancelled with the request or a shutdown: a
	// renamed file must get its entry or be removed again.
	commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	remove := func(name string) {
		_, _ = run(&l.guard, l.ctx, t.loc.ID, func() (struct{}, error) { return struct{}{}, t.root.Remove(name) })
	}
	final, err := run(&l.guard, commitCtx, t.loc.ID, func() (string, error) {
		name, err := claimNext(t.root, old.Path, r.MediaID, strings.ToLower(path.Ext(original)))
		if err != nil {
			return "", err
		}
		if err := t.root.Rename(s.temp, name); err != nil {
			_ = t.root.Remove(name)
			return "", err
		}
		if err := syncDir(t.root, "."); err != nil {
			_ = t.root.Remove(name)
			return "", err
		}
		return name, nil
	})
	if err != nil {
		return none, err
	}
	info, err := run(&l.guard, commitCtx, t.loc.ID, func() (fs.FileInfo, error) { return t.root.Stat(final) })
	if err != nil {
		remove(final)
		return none, err
	}

	err = l.commit(commitCtx, func(q storage.Queries) error {
		current, err := q.LockMedia(commitCtx, r.MediaID)
		if err != nil {
			return err
		}
		if current.State == storage.StateRemoved {
			return refuse(CodeOverlap, i18n.ErrReplaceRemoved)
		}
		before = current
		m := current
		m.LocationID, m.Path, m.Size, m.ModifiedAt = t.loc.ID, final, info.Size(), info.ModTime()
		m.Checksum, m.AudioHash, m.OriginalName, m.Format = s.checksum, s.audioHash, original, format
		m.StartCutMS, m.EndCutMS, m.Error = nil, nil, ""
		a.apply(&m)
		m.State = m.StateFor()
		if err := q.UpdateMedia(commitCtx, m); err != nil {
			return err
		}
		if stored, err = q.GetMedia(commitCtx, r.MediaID); err != nil {
			return err
		}
		if r.Commit != nil {
			return r.Commit(commitCtx, q, before, stored)
		}
		return nil
	})
	if err != nil {
		// A commit can fail although it happened. A file is only removed when
		// the entry certainly does not use it.
		check, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
		defer cancel()
		current, lookup := l.o.Store.GetMedia(check, r.MediaID)
		switch {
		case lookup == nil && current.LocationID == t.loc.ID && current.Path == final:
			stored = current
		case lookup == nil || errors.Is(lookup, storage.ErrNotFound):
			remove(final)
			if errors.Is(err, storage.ErrConflict) {
				if same := l.unclaimed(check, s.audioHash, r.MediaID); same != nil {
					return none, same
				}
			}
			return none, err
		default:
			return none, err
		}
	}

	l.changed()
	event := "media.ready"
	if stored.State == storage.StateNeedsInfo {
		event = "media.needs_info"
	}
	l.publish(event, map[string]any{"media_id": stored.ID})
	// The title uses the new file now; a leftover old one is only untidy.
	if err := l.DeleteFile(commitCtx, before); err != nil {
		l.o.Logger.Warn(l.o.Lang.T(i18n.LogReplacedLeft), "media", before.ID, "path", before.Path, "error", err)
	}
	return stored, nil
}

// claimNext reserves the name of a further file of a title, <id>~<n>.<ext>.
// A check of the location reads the id from the start of the name.
func claimNext(root *os.Root, current string, id uuid.UUID, ext string) (string, error) {
	n := 0
	stem := strings.TrimSuffix(path.Base(current), path.Ext(current))
	if _, number, ok := strings.Cut(stem, "~"); ok {
		n, _ = strconv.Atoi(number)
	}
	for range 100 {
		n++
		name := id.String() + "~" + strconv.Itoa(n) + ext
		file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		return name, file.Close()
	}
	return "", refuse(CodeOverlap, i18n.ErrNameTaken)
}

type titleLock struct {
	sync.Mutex
	users int
}

// LockTitle keeps others from exchanging or deleting the file of a title until
// unlock is called.
func (l *Library) LockTitle(id uuid.UUID) (unlock func()) {
	l.mu.Lock()
	t := l.titles[id]
	if t == nil {
		t = &titleLock{}
		l.titles[id] = t
	}
	t.users++
	l.mu.Unlock()
	t.Lock()
	return func() {
		t.Unlock()
		l.mu.Lock()
		defer l.mu.Unlock()
		if t.users--; t.users == 0 {
			delete(l.titles, id)
		}
	}
}
