package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// baseDir holds everything on a target.
const baseDir = "tonveil-backup"

// partPrefix starts the name of a file that is not complete yet.
const partPrefix = ".part-"

type entry struct {
	name string
	dir  bool
	size int64
}

// files is a place that holds backups; names are relative to its base
// directory and use slashes.
type files interface {
	create(name string) (io.WriteCloser, error)
	open(name string) (io.ReadCloser, error)
	rename(from, to string) error
	// remove deletes a file or an empty directory.
	remove(name string) error
	// list returns nothing for a directory that does not exist.
	list(dir string) ([]entry, error)
	mkdirAll(dir string) error
	Close() error
}

// folder is a target in a directory of this machine.
type folder struct{ root *os.Root }

// openFolder opens the base directory of a folder target. With create it is
// made if it is missing.
func openFolder(root, sub string, create bool) (files, error) {
	t := &timed{limit: ioTimeout}
	inner, err := within(t, t.limit, func() (files, error) { return openDir(root, sub, create) })
	if err != nil {
		return nil, err
	}
	t.inner = inner
	return t, nil
}

func openDir(root, sub string, create bool) (files, error) {
	outer, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer outer.Close()
	dir := path.Join(sub, baseDir)
	if create {
		if err := outer.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	inner, err := outer.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return folder{inner}, nil
}

type synced struct{ *os.File }

// Close makes sure the content is on the disk before the file gets its name.
func (s synced) Close() error { return errors.Join(s.Sync(), s.File.Close()) }

func (f folder) create(name string) (io.WriteCloser, error) {
	file, err := f.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	return synced{file}, nil
}

func (f folder) open(name string) (io.ReadCloser, error) { return f.root.Open(name) }

func (f folder) rename(from, to string) error {
	if err := f.root.Rename(from, to); err != nil {
		return err
	}
	dir, err := f.root.Open(path.Dir(to))
	if err != nil {
		return err
	}
	defer dir.Close()
	// Not every file system can sync a directory.
	_ = dir.Sync()
	return nil
}

func (f folder) remove(name string) error { return f.root.Remove(name) }

func (f folder) list(dir string) ([]entry, error) {
	d, err := f.root.Open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer d.Close()
	found, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var entries []entry
	for _, e := range found {
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry{name: e.Name(), dir: e.IsDir(), size: info.Size()})
	}
	return entries, nil
}

// mkdirAll makes a directory; empty is the base directory, which exists.
func (f folder) mkdirAll(dir string) error {
	if dir == "" {
		return nil
	}
	return f.root.MkdirAll(dir, 0o700)
}

func (f folder) Close() error { return f.root.Close() }

// ctxReader ends a copy when the context ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

type counter struct {
	hash hash.Hash
	size int64
}

func (c *counter) Write(p []byte) (int, error) {
	c.size += int64(len(p))
	return c.hash.Write(p)
}

// stored describes a file on the target.
type stored struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// put writes a file under a temporary name, reads it back and only then gives
// it its name. name is asked after writing, as it can depend on the content.
func put(ctx context.Context, t files, dir string, write func(w io.Writer) error, name func() string) (stored, error) {
	var none stored
	if err := t.mkdirAll(dir); err != nil {
		return none, err
	}
	temp := path.Join(dir, partPrefix+uuid.NewString())
	out, err := t.create(temp)
	if err != nil {
		return none, err
	}
	written := &counter{hash: sha256.New()}
	err = write(io.MultiWriter(out, written))
	err = errors.Join(err, out.Close())
	if err == nil {
		err = verify(ctx, t, temp, written.size, written.hash.Sum(nil))
	}
	if err == nil {
		final := path.Join(dir, name())
		if err = t.rename(temp, final); err == nil {
			return stored{Name: final, Size: written.size, SHA256: hex.EncodeToString(written.hash.Sum(nil))}, nil
		}
	}
	_ = t.remove(temp)
	return none, err
}

var errDamaged = errors.New("the file on the target differs from what was written")

func verify(ctx context.Context, t files, name string, size int64, sum []byte) error {
	in, err := t.open(name)
	if err != nil {
		return err
	}
	defer in.Close()
	h := sha256.New()
	n, err := io.Copy(h, ctxReader{ctx, in})
	if err != nil {
		return err
	}
	if n != size || string(h.Sum(nil)) != string(sum) {
		return errDamaged
	}
	return nil
}

func readAll(t files, name string, limit int64) ([]byte, error) {
	in, err := t.open(name)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	return io.ReadAll(io.LimitReader(in, limit))
}

// removeTree deletes a directory that only holds files.
func removeTree(t files, dir string) error {
	entries, err := t.list(dir)
	if err != nil {
		return err
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		rank := func(e entry) int {
			if strings.HasPrefix(e.name, manifestName) {
				return 0
			}
			return 1
		}
		return rank(a) - rank(b)
	})
	for _, e := range entries {
		if err := t.remove(path.Join(dir, e.name)); err != nil {
			return err
		}
	}
	return t.remove(dir)
}

func isPart(name string) bool { return strings.HasPrefix(name, partPrefix) }
