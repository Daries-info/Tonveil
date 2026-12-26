package backup

import (
	"errors"
	"io"
	"sync/atomic"
	"time"
)

// A network share can hang for good, in a way nothing can interrupt. Every
// access to a target is therefore given up after a while; the abandoned call
// stays behind with its own buffer.

const (
	// ioTimeout bounds one access, syncTimeout writing a file out to the disk.
	ioTimeout   = 2 * time.Minute
	syncTimeout = 10 * time.Minute
	// chunk is the most one access moves.
	chunk = 1 << 20
)

var errHanging = errors.New("the target does not answer")

// timed wraps a target. After one access hung, all further ones fail.
type timed struct {
	inner  files
	broken atomic.Bool
	limit  time.Duration
}

func within[T any](t *timed, limit time.Duration, fn func() (T, error)) (T, error) {
	var zero T
	if t.broken.Load() {
		return zero, errHanging
	}
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		value, err := fn()
		done <- result{value, err}
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.value, r.err
	case <-timer.C:
		t.broken.Store(true)
		// What opens late is closed again.
		go func() {
			if r := <-done; r.err == nil {
				if c, ok := any(r.value).(io.Closer); ok {
					_ = c.Close()
				}
			}
		}()
		return zero, errHanging
	}
}

func (t *timed) do(fn func() error) error {
	_, err := within(t, t.limit, func() (struct{}, error) { return struct{}{}, fn() })
	return err
}

func (t *timed) create(name string) (io.WriteCloser, error) {
	w, err := within(t, t.limit, func() (io.WriteCloser, error) { return t.inner.create(name) })
	if err != nil {
		return nil, err
	}
	return &timedWriter{t: t, w: w}, nil
}

func (t *timed) open(name string) (io.ReadCloser, error) {
	r, err := within(t, t.limit, func() (io.ReadCloser, error) { return t.inner.open(name) })
	if err != nil {
		return nil, err
	}
	return &timedReader{t: t, r: r}, nil
}

func (t *timed) rename(from, to string) error {
	return t.do(func() error { return t.inner.rename(from, to) })
}

func (t *timed) remove(name string) error {
	return t.do(func() error { return t.inner.remove(name) })
}

func (t *timed) list(dir string) ([]entry, error) {
	return within(t, t.limit, func() ([]entry, error) { return t.inner.list(dir) })
}

func (t *timed) mkdirAll(dir string) error {
	return t.do(func() error { return t.inner.mkdirAll(dir) })
}

// Close also closes what hangs, without waiting: that releases a connection.
func (t *timed) Close() error {
	if t.broken.Load() {
		go func() { _ = t.inner.Close() }()
		return errHanging
	}
	return t.do(t.inner.Close)
}

type timedWriter struct {
	t *timed
	w io.WriteCloser
}

func (w *timedWriter) Write(p []byte) (n int, err error) {
	for len(p) > 0 {
		// An abandoned write keeps its copy, so it never sees a reused buffer.
		part := append([]byte(nil), p[:min(len(p), chunk)]...)
		written, err := within(w.t, w.t.limit, func() (int, error) { return w.w.Write(part) })
		n += written
		if err != nil {
			return n, err
		}
		p = p[written:]
	}
	return n, nil
}

func (w *timedWriter) Close() error {
	_, err := within(w.t, syncTimeout, func() (struct{}, error) { return struct{}{}, w.w.Close() })
	return err
}

type timedReader struct {
	t *timed
	r io.ReadCloser
}

func (r *timedReader) Read(p []byte) (int, error) {
	buf := make([]byte, min(len(p), chunk))
	type read struct {
		n   int
		err error
	}
	got, err := within(r.t, r.t.limit, func() (read, error) {
		n, err := r.r.Read(buf)
		return read{n, err}, nil
	})
	if err != nil {
		return 0, err
	}
	return copy(p, buf[:got.n]), got.err
}

func (r *timedReader) Close() error { return r.t.do(r.r.Close) }
