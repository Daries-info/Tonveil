package library

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// Import folders are emptied into the library. A file there is only ever moved
// within its folder, or removed once the library certainly holds it.

const (
	// workDir holds the files being imported, each in a directory named after
	// the ID its title gets. Hidden, so it is not read as new files.
	workDir = ".tonveil-import"
	// duplicatesDir and failedDir take the files that are not imported.
	duplicatesDir = "duplicates"
	failedDir     = "failed"
	// importTick is how often the loop looks whether a run is due.
	importTick = 5 * time.Second
)

// importer is the state of the import folders.
type importer struct {
	trigger chan struct{}
	// run keeps runs from overlapping.
	run sync.Mutex
	// seen remembers how files looked, to tell finished ones from growing
	// ones. Only used within a run.
	seen map[string]sighting
	// running is guarded by Library.mu.
	running bool
	// now and copied are replaced by tests.
	now    func() time.Time
	copied func(path string)
}

func newImporter() importer {
	return importer{
		trigger: make(chan struct{}, 1),
		seen:    map[string]sighting{},
		now:     time.Now,
		copied:  func(string) {},
	}
}

// fileState is what changes while a file is written.
type fileState struct {
	size         int64
	mtime, ctime int64
	inode        uint64
}

func stateOf(info fs.FileInfo) fileState {
	s := fileState{size: info.Size(), mtime: info.ModTime().UnixNano()}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		s.ctime, s.inode = stat.Ctim.Nano(), stat.Ino
	}
	return s
}

type sighting struct {
	state fileState
	// since is when the file was first seen like this, by the own clock: that
	// of a network share may differ.
	since time.Time
}

// ImportResult counts what a run did with the files of one folder.
type ImportResult struct {
	Imported int `json:"imported"`
	// Restored files were given to a title that had lost its own.
	Restored   int `json:"restored"`
	Duplicates int `json:"duplicates"`
	Failed     int `json:"failed"`
	// Waiting files are too new or still being written.
	Waiting int `json:"waiting"`
	Errors  int `json:"errors"`
}

// Map is the result as it is stored and reported.
func (r ImportResult) Map() map[string]any {
	return map[string]any{
		"imported": r.Imported, "restored": r.Restored, "duplicates": r.Duplicates, "failed": r.Failed,
		"waiting": r.Waiting, "errors": r.Errors,
	}
}

// consumed counts the files that left the folder, which the batch limit counts.
func (r ImportResult) consumed() int { return r.Imported + r.Restored + r.Duplicates + r.Failed }

// RunImport asks for a run now. It is done in the background.
func (l *Library) RunImport() {
	select {
	case l.imports.trigger <- struct{}{}:
	default:
	}
}

// Importing reports whether a run is going on.
func (l *Library) Importing() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.imports.running
}

func (l *Library) importLoop() {
	tick := time.NewTicker(importTick)
	defer tick.Stop()
	// again is the second look at files that were too new.
	var last, again time.Time
	for {
		manual := false
		select {
		case <-l.ctx.Done():
			return
		case <-l.imports.trigger:
			manual = true
		case <-tick.C:
		}
		settings, err := l.o.Store.GetSettings(l.ctx)
		if err != nil {
			continue
		}
		now := time.Now()
		interval := time.Duration(settings.ImportIntervalMinutes) * time.Minute
		due := manual || (!again.IsZero() && !now.Before(again)) || (interval > 0 && now.Sub(last) >= interval)
		if !due {
			continue
		}
		waiting := l.importRun(l.ctx, settings, manual)
		last, again = time.Now(), time.Time{}
		if waiting > 0 {
			again = last.Add(time.Duration(settings.ImportSettleSeconds)*time.Second + time.Second)
		}
	}
}

// openFolder is an import folder during a run.
type openFolder struct {
	storage.ImportFolder
	root    *os.Root
	release func()
	result  ImportResult
}

// candidate is a file that may be imported.
type candidate struct {
	folder *openFolder
	path   string
	info   fs.FileInfo
	// id is set for a file that already lies in the work directory.
	id uuid.UUID
}

// importRun imports the oldest finished files of all folders, at most one
// batch. It returns how many files have to be looked at again.
func (l *Library) importRun(ctx context.Context, settings storage.Settings, manual bool) (waiting int) {
	l.imports.run.Lock()
	defer l.imports.run.Unlock()
	l.setImporting(true)
	defer l.setImporting(false)

	folders, err := l.openFolders(ctx)
	defer func() {
		for _, f := range folders {
			_ = f.root.Close()
			f.release()
		}
	}()
	if err != nil {
		l.o.Logger.Error(l.o.Lang.T(i18n.LogLibraryFailed), "error", err)
		return 0
	}

	// Files left in the work directory by a crash go first.
	var left, ready []candidate
	seen := map[string]sighting{}
	settle := time.Duration(settings.ImportSettleSeconds) * time.Second
	for _, f := range folders {
		left = append(left, l.leftBehind(ctx, f)...)
		l.walk(ctx, f.ID, f.root, ".", []string{duplicatesDir, failedDir}, &f.result.Errors,
			func(name string, info fs.FileInfo) {
				if _, ok := audio.FileFormats[strings.ToLower(path.Ext(name))]; !ok {
					return
				}
				key, state, now := f.ID.String()+"/"+name, stateOf(info), l.imports.now()
				s, known := l.imports.seen[key]
				if !known || s.state != state {
					s = sighting{state: state, since: now}
				}
				seen[key] = s
				if known && now.Sub(s.since) >= settle {
					ready = append(ready, candidate{folder: f, path: name, info: info})
					return
				}
				f.result.Waiting++
			})
	}
	l.imports.seen = seen
	slices.SortStableFunc(ready, func(a, b candidate) int {
		if c := a.info.ModTime().Compare(b.info.ModTime()); c != 0 {
			return c
		}
		return strings.Compare(a.path, b.path)
	})
	work := append(left, ready...)
	report := len(work) > 0 || manual
	if report {
		l.publish("library.import", map[string]any{"state": "running"})
	}

	taken := 0
	for _, c := range work {
		if ctx.Err() != nil {
			return 0
		}
		if taken >= settings.ImportBatchSize {
			break
		}
		before := c.folder.result.consumed()
		l.importFile(ctx, settings, c)
		taken += c.folder.result.consumed() - before
	}

	var total ImportResult
	for _, f := range folders {
		// Only succeeds once it is empty.
		l.removeIn(ctx, f, workDir)
		r := f.result
		total.Imported += r.Imported
		total.Restored += r.Restored
		total.Duplicates += r.Duplicates
		total.Failed += r.Failed
		total.Waiting += r.Waiting
		total.Errors += r.Errors
		if err := l.o.Store.SaveImportResult(ctx, f.ID, r.Map()); err != nil && !errors.Is(err, storage.ErrNotFound) &&
			ctx.Err() == nil {
			l.o.Logger.Error(l.o.Lang.T(i18n.LogLibraryFailed), "import", f.ID, "error", err)
		}
	}
	if report {
		data := total.Map()
		data["state"] = "finished"
		l.publish("library.import", data)
	}
	if total.Imported+total.Restored > 0 {
		l.changed()
	}
	return total.Waiting
}

func (l *Library) setImporting(running bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.imports.running = running
}

// openFolders opens the folders that are reachable and not being changed. A
// folder that is a storage location in truth is left alone.
func (l *Library) openFolders(ctx context.Context) ([]*openFolder, error) {
	list, err := l.o.Store.ListImportFolders(ctx)
	if err != nil {
		return nil, err
	}
	locations, err := l.o.Store.ListLocations(ctx)
	if err != nil {
		return nil, err
	}
	var folders []*openFolder
	for _, entry := range list {
		release, ok := l.use(entry.ID)
		if !ok {
			continue
		}
		// Read again: it cannot change from here on.
		folder, err := l.o.Store.GetImportFolder(ctx, entry.ID)
		if err != nil {
			release()
			continue
		}
		root, err := run(&l.guard, ctx, folder.ID, func() (*os.Root, error) { return l.openDir(folder.Path) })
		if err == nil {
			if err = l.apartFrom(ctx, folder.ID, root, locations); err != nil {
				_ = root.Close()
			}
		}
		if err != nil {
			release()
			l.o.Logger.Warn(l.o.Lang.T(i18n.LogLibraryFailed), "import", folder.ID, "error", err)
			result := ImportResult{Errors: 1}
			_ = l.o.Store.SaveImportResult(ctx, folder.ID, result.Map())
			continue
		}
		folders = append(folders, &openFolder{ImportFolder: folder, root: root, release: release})
	}
	return folders, nil
}

var errIsStorage = errors.New("the directory is a storage location")

// apartFrom refuses a directory that is a storage location.
func (l *Library) apartFrom(ctx context.Context, id uuid.UUID, root *os.Root, locations []storage.Location) error {
	_, err := run(&l.guard, ctx, id, func() (fs.FileInfo, error) { return root.Lstat(marker) })
	switch {
	case err == nil:
		return errIsStorage
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	for _, loc := range locations {
		same, err := l.sameDir(ctx, id, root, loc.ID, loc.Path)
		if err != nil {
			return err
		}
		if same {
			return errIsStorage
		}
	}
	return nil
}

// walk visits the regular files below a directory in a fixed order. Hidden
// entries, symbolic links, storage locations and the directories named in skip
// at the top are left out.
func (l *Library) walk(ctx context.Context, lock uuid.UUID, root *os.Root, dir string, skip []string, errs *int,
	visit func(name string, info fs.FileInfo)) {
	entries, err := run(&l.guard, ctx, lock, func() ([]fs.DirEntry, error) {
		f, err := root.Open(dir)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return f.ReadDir(-1)
	})
	if err != nil {
		*errs++
		return
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || (dir == "." && entry.IsDir() && slices.Contains(skip, name)) {
			continue
		}
		full := path.Join(dir, name)
		switch {
		case entry.IsDir():
			// A storage location or a backup target inside is not part of this.
			other := false
			for _, name := range []string{marker, BackupMarker} {
				_, err := run(&l.guard, ctx, lock, func() (fs.FileInfo, error) { return root.Lstat(path.Join(full, name)) })
				other = other || !errors.Is(err, fs.ErrNotExist)
			}
			if !other {
				l.walk(ctx, lock, root, full, skip, errs, visit)
			}
		case entry.Type().IsRegular():
			info, err := run(&l.guard, ctx, lock, func() (fs.FileInfo, error) { return root.Lstat(full) })
			if err != nil {
				*errs++
				continue
			}
			visit(full, info)
		}
	}
}

// leftBehind are the files a crash left in the work directory.
func (l *Library) leftBehind(ctx context.Context, f *openFolder) []candidate {
	var found []candidate
	dirs, err := run(&l.guard, ctx, f.ID, func() ([]fs.DirEntry, error) {
		d, err := f.root.Open(workDir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		defer d.Close()
		return d.ReadDir(-1)
	})
	if err != nil {
		f.result.Errors++
		return nil
	}
	for _, dir := range dirs {
		id, err := uuid.Parse(dir.Name())
		if err != nil || !dir.IsDir() {
			continue
		}
		sub := path.Join(workDir, dir.Name())
		before := len(found)
		l.walk(ctx, f.ID, f.root, sub, nil, &f.result.Errors, func(name string, info fs.FileInfo) {
			found = append(found, candidate{folder: f, path: name, info: info, id: id})
		})
		if len(found) == before {
			l.removeIn(ctx, f, sub)
		}
	}
	return found
}

// importFile takes one file into the library, or moves it aside. Every failure
// that is not certainly the file's fault leaves it to be tried again.
func (l *Library) importFile(ctx context.Context, settings storage.Settings, c candidate) {
	f := c.folder
	name := path.Base(c.path)
	ext := strings.ToLower(path.Ext(name))
	format, ok := audio.FileFormats[ext]
	if !ok {
		return
	}
	recovered := c.id != uuid.Nil
	if recovered && l.finished(ctx, &c) {
		return
	}
	if c.info.Size() > int64(settings.MaxUploadMB)<<20 {
		l.setAside(ctx, f, c.path, failedDir, &f.result.Failed)
		return
	}
	// The space is found first, so a file without room is not touched.
	t, err := l.choose(ctx, nil, c.info.Size())
	if err != nil {
		f.result.Errors++
		return
	}
	defer t.release()
	defer t.root.Close()

	source := c.path
	if !recovered {
		c.id = uuid.New()
		source = path.Join(workDir, c.id.String(), name)
		// Moving it shows that it can be removed later.
		_, err := run(&l.guard, ctx, f.ID, func() (struct{}, error) {
			if err := f.root.MkdirAll(path.Dir(source), 0o755); err != nil {
				return struct{}{}, err
			}
			return struct{}{}, f.root.Rename(c.path, source)
		})
		if err != nil {
			l.o.Logger.Warn(l.o.Lang.T(i18n.LogLibraryFailed), "import", f.ID, "file", c.path, "error", err)
			l.removeIn(ctx, f, path.Dir(source))
			f.result.Errors++
			return
		}
	}
	// Whatever happens: an emptied work directory goes away.
	defer l.removeIn(ctx, f, path.Dir(source))
	// If it cannot go back, the next run finds it in the work directory.
	back := func() {
		if !recovered {
			_ = l.moveIn(ctx, f, source, c.path)
		}
	}

	// Taken after the move, which changes the file times.
	before, file, err := l.openSource(ctx, f, source)
	if err != nil {
		back()
		f.result.Errors++
		return
	}
	defer file.Close()
	copied, err := l.stage(ctx, t, format, &guardedReader{ctx: ctx, guard: &l.guard, location: f.ID, file: file},
		before.Size(), nil)
	if err == nil {
		defer l.discard(t, copied)
	}
	l.imports.copied(c.path)
	after, statErr := run(&l.guard, ctx, f.ID, func() (fs.FileInfo, error) { return f.root.Lstat(source) })
	switch {
	case statErr != nil:
		back()
		f.result.Errors++
		return
	case stateOf(after) != stateOf(before):
		// Still being written: judged later.
		back()
		f.result.Waiting++
		return
	case errors.Is(err, errNoAudio):
		l.setAside(ctx, f, source, failedDir, &f.result.Failed)
		return
	case err != nil:
		l.o.Logger.Warn(l.o.Lang.T(i18n.LogLibraryFailed), "import", f.ID, "file", c.path, "error", err)
		back()
		f.result.Errors++
		return
	}

	original := clip(clean(name), 500)
	stored, how, err := l.place(ctx, t, copied, entry{
		id: c.id, format: format, original: original, mediaType: f.Type, categories: f.CategoryIDs,
	})
	var refused *Error
	switch {
	case errors.As(err, &refused) && refused.Code == CodeDuplicate:
		l.setAside(ctx, f, source, duplicatesDir, &f.result.Duplicates)
		return
	case err != nil:
		l.o.Logger.Warn(l.o.Lang.T(i18n.LogLibraryFailed), "import", f.ID, "file", c.path, "error", err)
		back()
		f.result.Errors++
		return
	}
	if !l.removeSource(ctx, f, source, before, stored) {
		f.result.Errors++
		return
	}
	if how == placedNew {
		f.result.Imported++
	} else {
		f.result.Restored++
	}
}

func (l *Library) openSource(ctx context.Context, f *openFolder, name string) (fs.FileInfo, *os.File, error) {
	info, err := run(&l.guard, ctx, f.ID, func() (fs.FileInfo, error) { return f.root.Lstat(name) })
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("not a regular file")
	}
	file, err := run(&l.guard, ctx, f.ID, func() (*os.File, error) { return f.root.Open(name) })
	return info, file, err
}

// removeSource is the only place that deletes an imported file. It does so only
// if the library certainly holds a copy of exactly this file.
func (l *Library) removeSource(ctx context.Context, f *openFolder, name string, before fs.FileInfo,
	m storage.Media) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	current, err := l.o.Store.GetMedia(ctx, m.ID)
	if err != nil {
		return false
	}
	loc, err := l.o.Store.GetLocation(ctx, current.LocationID)
	if err != nil {
		return false
	}
	root, err := l.open(ctx, loc)
	if err != nil {
		return false
	}
	defer root.Close()
	held, err := run(&l.guard, ctx, loc.ID, func() (fs.FileInfo, error) { return root.Lstat(current.Path) })
	if err != nil || held.Size() != before.Size() {
		return false
	}
	now, err := run(&l.guard, ctx, f.ID, func() (fs.FileInfo, error) { return f.root.Lstat(name) })
	if err != nil {
		return false
	}
	if os.SameFile(held, now) || stateOf(now) != stateOf(before) {
		l.o.Logger.Warn(l.o.Lang.T(i18n.LogImportChanged), "import", f.ID, "file", name, "media", m.ID)
		if !os.SameFile(held, now) {
			_ = l.moveAside(ctx, f, name, failedDir)
		}
		return false
	}
	_, err = run(&l.guard, ctx, f.ID, func() (struct{}, error) { return struct{}{}, f.root.Remove(name) })
	return err == nil
}

// finished handles a file whose title was stored just before a crash. It
// reports whether there is nothing left to import. If there is, but the ID of
// the candidate is taken, it gets another one.
func (l *Library) finished(ctx context.Context, c *candidate) bool {
	f := c.folder
	m, err := l.o.Store.GetMedia(ctx, c.id)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		l.removeOrphan(ctx, c.id.String()+strings.ToLower(path.Ext(c.path)))
		return false
	case err != nil:
		f.result.Errors++
		return true
	}
	// Compared by content: the file may have been written on after the crash.
	info, file, err := l.openSource(ctx, f, c.path)
	if err != nil {
		f.result.Errors++
		return true
	}
	defer file.Close()
	sum, err := l.checksum(ctx, f.ID, file)
	if err != nil {
		f.result.Errors++
		return true
	}
	if !sameContent(sum, m.Checksum) || l.presence(ctx, m) != fileThere {
		c.id = uuid.New()
		return false
	}
	if l.removeSource(ctx, f, c.path, info, m) {
		f.result.Imported++
		l.removeIn(ctx, f, path.Dir(c.path))
	} else {
		f.result.Errors++
	}
	return true
}

// removeOrphan deletes a copy that was renamed into a location without its
// title being stored. Only called when there is certainly no such title.
func (l *Library) removeOrphan(ctx context.Context, name string) {
	locations, err := l.o.Store.ListLocations(ctx)
	if err != nil {
		return
	}
	for _, loc := range locations {
		root, err := l.open(ctx, loc)
		if err != nil {
			continue
		}
		_, _ = run(&l.guard, ctx, loc.ID, func() (struct{}, error) { return struct{}{}, root.Remove(name) })
		_ = root.Close()
	}
}

// setAside moves a file that is not imported into a directory of its folder.
func (l *Library) setAside(ctx context.Context, f *openFolder, name, dir string, count *int) {
	if err := l.moveAside(ctx, f, name, dir); err != nil {
		l.o.Logger.Warn(l.o.Lang.T(i18n.LogLibraryFailed), "import", f.ID, "file", name, "error", err)
		f.result.Errors++
		return
	}
	*count++
	// Only the own work directories are tidied up, never those of the user.
	if strings.HasPrefix(name, workDir+"/") {
		l.removeIn(ctx, f, path.Dir(name))
	}
}

func (l *Library) moveAside(ctx context.Context, f *openFolder, name, dir string) error {
	_, err := run(&l.guard, context.WithoutCancel(ctx), f.ID, func() (struct{}, error) {
		if err := f.root.MkdirAll(dir, 0o755); err != nil {
			return struct{}{}, err
		}
		return struct{}{}, move(f.root, name, path.Join(dir, path.Base(name)))
	})
	return err
}

// Changes in a folder are guarded like reads, so a dead share cannot hang a
// run. A shutdown does not cancel them, so no file is left half way.

// removeIn removes a file or an empty directory, if it can.
func (l *Library) removeIn(ctx context.Context, f *openFolder, name string) {
	_, _ = run(&l.guard, context.WithoutCancel(ctx), f.ID, func() (struct{}, error) {
		return struct{}{}, f.root.Remove(name)
	})
}

// moveIn renames a file within a folder without replacing another one.
func (l *Library) moveIn(ctx context.Context, f *openFolder, from, to string) error {
	_, err := run(&l.guard, context.WithoutCancel(ctx), f.ID, func() (struct{}, error) {
		return struct{}{}, move(f.root, from, to)
	})
	return err
}

// checksum reads a whole file of a folder.
func (l *Library) checksum(ctx context.Context, lock uuid.UUID, file fs.File) ([]byte, error) {
	hash := sha256.New()
	if _, err := io.Copy(hash, &guardedReader{ctx: ctx, guard: &l.guard, location: lock, file: file}); err != nil {
		return nil, err
	}
	return hash.Sum(nil), nil
}

// move renames a file without ever replacing another one.
func move(root *os.Root, from, to string) error {
	final, err := claim(root, to)
	if err != nil {
		return err
	}
	if err := root.Rename(from, final); err != nil {
		_ = root.Remove(final)
		return err
	}
	return nil
}
