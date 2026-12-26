package library

import (
	"context"
	"io"
	"io/fs"
	"os"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// BackupMarker names the file of a backup target. A directory holding one is
// never read as music, in case it lies inside the media directory.
const BackupMarker = ".tonveil-backup"

// Source opens the file of a title where it lies, without a local copy. The
// location cannot change until the file is closed.
func (l *Library) Source(ctx context.Context, m storage.Media) (io.ReadCloser, fs.FileInfo, error) {
	release, ok := l.use(m.LocationID)
	if !ok {
		return nil, nil, refuse(CodeBusy, i18n.ErrFolderBusy)
	}
	loc, err := l.o.Store.GetLocation(ctx, m.LocationID)
	if err != nil {
		release()
		return nil, nil, err
	}
	root, err := l.open(ctx, loc)
	if err != nil {
		release()
		return nil, nil, err
	}
	defer root.Close()
	type opened struct {
		file *os.File
		info fs.FileInfo
	}
	o, err := run(&l.guard, ctx, loc.ID, func() (opened, error) {
		f, err := root.Open(m.Path)
		if err != nil {
			return opened{}, err
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			_ = f.Close()
			return opened{}, fs.ErrNotExist
		}
		return opened{f, info}, nil
	})
	if err != nil {
		release()
		return nil, nil, refuse(CodeUnavailable, i18n.ErrMediaUnreadable)
	}
	reader := &guardedReader{ctx: ctx, guard: &l.guard, location: loc.ID, file: o.file}
	return &source{Reader: reader, close: func() error {
		defer release()
		return o.file.Close()
	}}, o.info, nil
}

type source struct {
	io.Reader
	close func() error
}

func (s *source) Close() error { return s.close() }
