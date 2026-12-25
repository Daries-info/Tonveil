package library

import (
	"context"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const (
	// cacheLimit is the largest file copied to the local disk; larger ones are
	// read from their location.
	cacheLimit = 200 << 20
	// cacheReserve stays free on the disk of the cache.
	cacheReserve = 500 << 20
	cachePrefix  = "media-"
)

// Open returns the file of a title, ready to be handed to ffmpeg. It is a local
// copy if possible, so playing does not depend on a network share. release
// closes it and removes the copy.
func (l *Library) Open(ctx context.Context, m storage.Media) (file *os.File, release func(), err error) {
	loc, err := l.o.Store.GetLocation(ctx, m.LocationID)
	if err != nil {
		return nil, nil, err
	}
	root, err := l.open(ctx, loc)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	type opened struct {
		file *os.File
		size int64
	}
	source, err := run(&l.guard, ctx, loc.ID, func() (opened, error) {
		f, err := root.Open(m.Path)
		if err != nil {
			return opened{}, err
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			_ = f.Close()
			return opened{}, os.ErrNotExist
		}
		return opened{f, info.Size()}, nil
	})
	if err != nil {
		return nil, nil, refuse(CodeUnavailable, i18n.ErrMediaUnreadable)
	}
	direct := func() (*os.File, func(), error) {
		return source.file, func() { _ = source.file.Close() }, nil
	}
	if source.size > cacheLimit || !l.cacheHas(source.size) {
		return direct()
	}
	copied, err := os.CreateTemp(l.o.CacheDir, cachePrefix+"*")
	if err != nil {
		return direct()
	}
	drop := func() {
		_ = copied.Close()
		_ = os.Remove(copied.Name())
	}
	reader := &guardedReader{ctx: ctx, guard: &l.guard, location: loc.ID, file: source.file}
	_, err = io.Copy(copied, reader)
	_ = source.file.Close()
	if err == nil {
		_, err = copied.Seek(0, io.SeekStart)
	}
	if err != nil {
		drop()
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, refuse(CodeUnavailable, i18n.ErrMediaUnreadable)
	}
	return copied, drop, nil
}

func (l *Library) cacheHas(size int64) bool {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(l.o.CacheDir, &stat); err != nil {
		return false
	}
	return int64(stat.Bavail)*int64(stat.Bsize) >= size+cacheReserve
}

// clearCache removes copies left over from the last run.
func (l *Library) clearCache() error {
	if err := os.MkdirAll(l.o.CacheDir, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(l.o.CacheDir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(l.o.CacheDir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), cachePrefix) {
			_ = root.Remove(e.Name())
		}
	}
	return nil
}
