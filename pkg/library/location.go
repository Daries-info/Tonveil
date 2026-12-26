package library

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// marker names the file that proves a location is really there. An
// empty mount point has none, so nothing is mistaken for deleted files.
const marker = ".tonveil-location"

const (
	// accessTimeout bounds every single access to a location.
	accessTimeout = 30 * time.Second
	// maxHanging accesses per location may be stuck before further ones are
	// refused at once; a dead network share must not collect goroutines.
	maxHanging = 4
)

// guard runs file operations with a time limit. A system call on a dead network
// share cannot be cancelled, only abandoned.
type guard struct {
	mu      sync.Mutex
	hanging map[uuid.UUID]int
}

var errTimeout = errors.New("storage does not answer")

// run executes fn and gives up after the timeout. fn must not touch data of the
// caller after run returned an error; results are passed through the return.
func run[T any](g *guard, ctx context.Context, location uuid.UUID, fn func() (T, error)) (T, error) {
	var zero T
	g.mu.Lock()
	stuck := g.hanging[location]
	g.mu.Unlock()
	if stuck >= maxHanging {
		return zero, errTimeout
	}
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	var mu sync.Mutex
	abandoned, finished := false, false
	go func() {
		value, err := fn()
		mu.Lock()
		defer mu.Unlock()
		finished = true
		if abandoned {
			g.mu.Lock()
			g.hanging[location]--
			g.mu.Unlock()
			if closer, ok := any(value).(io.Closer); ok && err == nil {
				_ = closer.Close()
			}
			return
		}
		done <- result{value, err}
	}()
	timer := time.NewTimer(accessTimeout)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.value, r.err
	case <-timer.C:
	case <-ctx.Done():
	}
	mu.Lock()
	defer mu.Unlock()
	if finished {
		r := <-done
		return r.value, r.err
	}
	abandoned = true
	g.mu.Lock()
	g.hanging[location]++
	g.mu.Unlock()
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	return zero, errTimeout
}

// perform is run for work without a result.
func perform(g *guard, ctx context.Context, location uuid.UUID, fn func() error) error {
	_, err := run(g, ctx, location, func() (struct{}, error) { return struct{}{}, fn() })
	return err
}

// cleanPath turns the wanted directory of a location into its stored form.
func cleanPath(p string) (string, error) {
	p = path.Clean(strings.TrimSpace(p))
	if p == "" || path.IsAbs(p) || p == ".." || strings.HasPrefix(p, "../") || strings.Contains(p, "\\") {
		return "", refuse(CodeBadPath, i18n.ErrLocationPath)
	}
	if p != "." {
		for _, part := range strings.Split(p, "/") {
			if strings.HasPrefix(part, ".") {
				return "", refuse(CodeBadPath, i18n.ErrLocationPath)
			}
		}
	}
	return p, nil
}

// overlap reports whether one directory contains the other.
func overlap(a, b string) bool {
	if a == "." || b == "." || a == b {
		return true
	}
	return strings.HasPrefix(a+"/", b+"/") || strings.HasPrefix(b+"/", a+"/")
}

// openDir opens the directory of a location below the media root. Neither ".."
// nor symbolic links lead outside of it.
func (l *Library) openDir(dir string) (*os.Root, error) {
	base, err := os.OpenRoot(l.o.MediaDir)
	if err != nil {
		return nil, err
	}
	if dir == "." {
		return base, nil
	}
	defer base.Close()
	return base.OpenRoot(dir)
}

// open opens a location and checks by its marker that it is really there. The
// check uses the same handle as all following accesses. The caller closes the
// result.
func (l *Library) open(ctx context.Context, loc storage.Location) (*os.Root, error) {
	root, err := run(&l.guard, ctx, loc.ID, func() (*os.Root, error) {
		root, err := l.openDir(loc.Path)
		if err != nil {
			return nil, err
		}
		if err := present(root, loc); err != nil {
			_ = root.Close()
			return nil, err
		}
		return root, nil
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, refuse(CodeUnavailable, i18n.ErrLocationUnavailable, loc.Name)
	}
	return root, nil
}

func present(root *os.Root, loc storage.Location) error {
	data, err := root.ReadFile(marker)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(data)) != loc.ID.String() {
		return errors.New("marker belongs to another location")
	}
	return nil
}

// space describes the file system below a location.
type space struct {
	device uint64
	free   int64
	total  int64
}

func spaceOf(root *os.Root) (space, error) {
	dir, err := root.Open(".")
	if err != nil {
		return space{}, err
	}
	defer dir.Close()
	var stat syscall.Stat_t
	var fsstat syscall.Statfs_t
	if err := syscall.Fstat(int(dir.Fd()), &stat); err != nil {
		return space{}, err
	}
	if err := syscall.Fstatfs(int(dir.Fd()), &fsstat); err != nil {
		return space{}, err
	}
	return space{
		device: uint64(stat.Dev),
		free:   int64(fsstat.Bavail) * int64(fsstat.Bsize),
		total:  int64(fsstat.Blocks) * int64(fsstat.Bsize),
	}, nil
}

// LocationInfo is what a location looks like at the moment.
type LocationInfo struct {
	Available bool
	FreeBytes int64
	// TotalBytes is the size of the file system.
	TotalBytes int64
}

// Info checks a location.
func (l *Library) Info(ctx context.Context, loc storage.Location) LocationInfo {
	root, err := l.open(ctx, loc)
	if err != nil {
		return LocationInfo{}
	}
	defer root.Close()
	s, err := run(&l.guard, ctx, loc.ID, func() (space, error) { return spaceOf(root) })
	if err != nil {
		return LocationInfo{}
	}
	return LocationInfo{Available: true, FreeBytes: s.free, TotalBytes: s.total}
}

// PrepareLocation checks the directory of a new or changed location and writes
// its marker. others are all other locations, imports all import folders. A new
// location, or one moved to another directory, must be empty: only the server
// stores files in it.
func (l *Library) PrepareLocation(ctx context.Context, loc storage.Location, others []storage.Location,
	imports []storage.ImportFolder, fresh bool) (storage.Location, error) {
	dir, err := cleanPath(loc.Path)
	if err != nil {
		return loc, err
	}
	loc.Path = dir
	for _, other := range others {
		if other.ID != loc.ID && overlap(dir, other.Path) {
			return loc, refuse(CodeOverlap, i18n.ErrLocationOverlap, other.Name)
		}
	}
	for _, folder := range imports {
		if overlap(dir, folder.Path) {
			return loc, refuse(CodeOverlap, i18n.ErrImportOverlap, folder.Name)
		}
	}
	unavailable := func(err error) error {
		var known *Error
		if errors.As(err, &known) {
			return known
		}
		return refuse(CodeUnavailable, i18n.ErrLocationUnavailable, loc.Name)
	}
	root, err := run(&l.guard, ctx, loc.ID, func() (*os.Root, error) { return l.openDir(dir) })
	if err != nil {
		return loc, refuse(CodeBadPath, i18n.ErrLocationMissing, dir)
	}
	defer root.Close()
	for _, folder := range imports {
		same, err := l.sameDir(ctx, loc.ID, root, folder.ID, folder.Path)
		if err != nil {
			return loc, unavailable(err)
		}
		if same {
			return loc, refuse(CodeOverlap, i18n.ErrImportOverlap, folder.Name)
		}
	}
	err = perform(&l.guard, ctx, loc.ID, func() error {
		// The marker of this location says that it was here before.
		if fresh && present(root, loc) != nil {
			empty, err := emptyDir(root)
			if err != nil {
				return err
			}
			if !empty {
				return refuse(CodeNotEmpty, i18n.ErrLocationFilled, dir)
			}
		}
		if err := root.WriteFile(marker, []byte(loc.ID.String()+"\n"), 0o644); err != nil {
			return refuse(CodeReadOnly, i18n.ErrLocationNotWritable, dir)
		}
		return nil
	})
	if err != nil {
		return loc, unavailable(err)
	}
	return loc, nil
}

// emptyDir reports whether a directory holds nothing but hidden entries and the
// lost+found of a new file system.
func emptyDir(root *os.Root) (bool, error) {
	dir, err := root.Open(".")
	if err != nil {
		return false, err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return false, err
	}
	for _, name := range names {
		if !strings.HasPrefix(name, ".") && name != "lost+found" {
			return false, nil
		}
	}
	return true, nil
}

// sameDir reports whether a path below the media directory is the directory
// behind root, be it through a link or a mount. Each side is asked under its
// own ID, so one dead share does not block the others; a directory that does
// not answer is not judged, its marker still protects it once it does.
func (l *Library) sameDir(ctx context.Context, id uuid.UUID, root *os.Root, otherID uuid.UUID,
	dir string) (bool, error) {
	own, err := run(&l.guard, ctx, id, func() (fs.FileInfo, error) { return root.Stat(".") })
	if err != nil {
		return false, err
	}
	other, err := run(&l.guard, ctx, otherID, func() (fs.FileInfo, error) {
		r, err := l.openDir(dir)
		if err != nil {
			return nil, err
		}
		defer r.Close()
		return r.Stat(".")
	})
	return err == nil && os.SameFile(own, other), nil
}

// PrepareImportFolder checks the directory of a new or changed import folder.
// It must be apart from all storage locations and other import folders.
func (l *Library) PrepareImportFolder(ctx context.Context, folder storage.ImportFolder,
	locations []storage.Location, others []storage.ImportFolder) (storage.ImportFolder, error) {
	dir, err := cleanPath(folder.Path)
	if err != nil {
		return folder, err
	}
	folder.Path = dir
	for _, loc := range locations {
		if overlap(dir, loc.Path) {
			return folder, refuse(CodeOverlap, i18n.ErrLocationOverlap, loc.Name)
		}
	}
	for _, other := range others {
		if other.ID != folder.ID && overlap(dir, other.Path) {
			return folder, refuse(CodeOverlap, i18n.ErrImportOverlap, other.Name)
		}
	}
	unavailable := func() error { return refuse(CodeUnavailable, i18n.ErrLocationUnavailable, folder.Name) }
	root, err := run(&l.guard, ctx, folder.ID, func() (*os.Root, error) { return l.openDir(dir) })
	if err != nil {
		return folder, refuse(CodeBadPath, i18n.ErrLocationMissing, dir)
	}
	defer root.Close()
	switch err := l.apartFrom(ctx, folder.ID, root, locations); {
	case errors.Is(err, errIsStorage):
		return folder, refuse(CodeOverlap, i18n.ErrImportIsStorage, dir)
	case err != nil:
		return folder, unavailable()
	}
	for _, other := range others {
		if other.ID == folder.ID {
			continue
		}
		same, err := l.sameDir(ctx, folder.ID, root, other.ID, other.Path)
		if err != nil {
			return folder, unavailable()
		}
		if same {
			return folder, refuse(CodeOverlap, i18n.ErrImportOverlap, other.Name)
		}
	}
	err = perform(&l.guard, ctx, folder.ID, func() error {
		// Files have to be moved within it.
		probe := ".tonveil-write-" + folder.ID.String()
		if err := root.WriteFile(probe, nil, 0o644); err != nil {
			return refuse(CodeReadOnly, i18n.ErrImportNotWritable, dir)
		}
		return root.Remove(probe)
	})
	if err != nil {
		var known *Error
		if errors.As(err, &known) {
			return folder, known
		}
		return folder, unavailable()
	}
	return folder, nil
}

// ImportFolderAvailable reports whether the directory of an import folder can
// be read.
func (l *Library) ImportFolderAvailable(ctx context.Context, folder storage.ImportFolder) bool {
	err := perform(&l.guard, ctx, folder.ID, func() error {
		root, err := l.openDir(folder.Path)
		if err != nil {
			return err
		}
		return root.Close()
	})
	return err == nil
}

// ForgetLocation removes the marker of a deleted location, if it is reachable.
func (l *Library) ForgetLocation(ctx context.Context, loc storage.Location) {
	root, err := l.open(ctx, loc)
	if err != nil {
		return
	}
	defer root.Close()
	_ = perform(&l.guard, ctx, loc.ID, func() error { return root.Remove(marker) })
}

// guardedReader reads a file of a location with a time limit per read.
type guardedReader struct {
	ctx      context.Context
	guard    *guard
	location uuid.UUID
	file     fs.File
	buf      []byte
}

func (r *guardedReader) Read(p []byte) (int, error) {
	if len(r.buf) == 0 {
		r.buf = make([]byte, 1<<20)
	}
	// An abandoned read keeps its buffer, so it must not be p.
	buf := r.buf[:min(len(p), len(r.buf))]
	type read struct {
		n   int
		err error
	}
	got, err := run(r.guard, r.ctx, r.location, func() (read, error) {
		n, err := r.file.Read(buf)
		return read{n, err}, nil
	})
	if err != nil {
		r.buf = nil
		return 0, err
	}
	return copy(p, buf[:got.n]), got.err
}
