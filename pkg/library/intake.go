package library

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// Uploads and imports take a file into the library the same way: choose a
// location, stage a copy there, then place it.

const (
	// hashTimeout bounds reading the audio data of one file.
	hashTimeout = 5 * time.Minute
	// commitTimeout bounds storing a title; that step is not cancelled with the
	// request or a shutdown, so file and entry stay in step.
	commitTimeout = 30 * time.Second
)

// emptyHash is the SHA-256 of nothing.
const emptyHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// errToolFailed says that ffmpeg or ffprobe did not give an answer: it was
// killed, timed out or could not be started. The file may well be fine.
var errToolFailed = errors.New("the audio tool failed")

// toolError tells a file the tool refused from a tool that did not finish.
func toolError(ctx context.Context, err error) error {
	var exit *exec.ExitError
	if ctx.Err() == nil && errors.As(err, &exit) && exit.Exited() {
		return errNoAudio
	}
	return fmt.Errorf("%w: %w", errToolFailed, err)
}

// audioHash is the SHA-256 of the audio data alone. It stays the same when tags
// or the cover of a file change.
func audioHash(ctx context.Context, format string, file *os.File) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, hashTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe",
		"-f", format, "-i", "/proc/self/fd/3", "-map", "0:a:0", "-c", "copy", "-f", "hash", "-hash", "sha256", "-")
	audio.Isolate(cmd)
	cmd.ExtraFiles = []*os.File{file}
	out, err := cmd.Output()
	if err != nil {
		return nil, toolError(ctx, err)
	}
	value, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "SHA256=")
	if !ok {
		return nil, fmt.Errorf("%w: no checksum", errToolFailed)
	}
	if value == emptyHash {
		return nil, errNoAudio
	}
	sum, err := hex.DecodeString(value)
	if err != nil || len(sum) != sha256.Size {
		return nil, fmt.Errorf("%w: no checksum", errToolFailed)
	}
	return sum, nil
}

// target is the storage location a file goes to, with the space reserved.
type target struct {
	loc     storage.Location
	root    *os.Root
	release func()
}

// choose picks the location for a new file, marks it as in use and reserves the
// space. Locations on the same file system share their reservations.
func (l *Library) choose(ctx context.Context, wanted *uuid.UUID, size int64) (target, error) {
	var none target
	var ids []uuid.UUID
	if wanted != nil {
		ids = []uuid.UUID{*wanted}
	} else {
		locations, err := l.o.Store.ListLocations(ctx)
		if err != nil {
			return none, err
		}
		for _, loc := range locations {
			ids = append(ids, loc.ID)
		}
	}

	var best target
	var bestDevice uint64
	var bestFree int64 = -1
	reachable, busy := false, false
	var unavailable error
	drop := func(t target) {
		if t.root != nil {
			_ = t.root.Close()
			t.release()
		}
	}
	for _, id := range ids {
		release, ok := l.use(id)
		if !ok {
			busy = true
			continue
		}
		// Read again: it cannot change from here on.
		loc, err := l.o.Store.GetLocation(ctx, id)
		if err != nil {
			release()
			if errors.Is(err, storage.ErrNotFound) && wanted == nil {
				continue
			}
			drop(best)
			return none, err
		}
		root, err := l.open(ctx, loc)
		if err != nil {
			release()
			unavailable = err
			continue
		}
		s, err := run(&l.guard, ctx, loc.ID, func() (space, error) { return spaceOf(root) })
		if err != nil {
			_ = root.Close()
			release()
			unavailable = refuse(CodeUnavailable, i18n.ErrLocationUnavailable, loc.Name)
			continue
		}
		reachable = true
		l.mu.Lock()
		free := s.free - l.reserved[s.device] - loc.ReserveBytes
		l.mu.Unlock()
		if free >= size && free > bestFree {
			drop(best)
			best, bestDevice, bestFree = target{loc: loc, root: root, release: release}, s.device, free
		} else {
			_ = root.Close()
			release()
		}
	}
	switch {
	case best.root != nil:
	case reachable:
		return none, refuse(CodeNoSpace, i18n.ErrNoSpace)
	case ctx.Err() != nil:
		return none, ctx.Err()
	case busy:
		// Trying again can help.
		return none, refuse(CodeBusy, i18n.ErrFolderBusy)
	case wanted != nil && unavailable != nil:
		return none, unavailable
	case unavailable != nil:
		return none, refuse(CodeUnavailable, i18n.ErrNoLocation)
	default:
		return none, refuse(CodeNoLocation, i18n.ErrNoLocationConfigured)
	}
	l.mu.Lock()
	l.reserved[bestDevice] += size
	l.mu.Unlock()
	unuse := best.release
	best.release = func() {
		l.mu.Lock()
		l.reserved[bestDevice] -= size
		l.mu.Unlock()
		unuse()
	}
	return best, nil
}

// staged is a checked copy of a file in a storage location, not yet part of the
// library.
type staged struct {
	temp      string
	checksum  []byte
	audioHash []byte
	tags      Tags
}

const (
	tempPrefix = ".upload-"
	tempSuffix = ".part"
)

// stage copies a file into the location and checks the copy. The result is
// removed by discard unless it was placed.
// received is passed on to write.
func (l *Library) stage(ctx context.Context, t target, format string, body io.Reader, size int64,
	received func()) (staged, error) {
	s := staged{temp: tempPrefix + l.run + "-" + uuid.NewString() + tempSuffix}
	var err error
	if s.checksum, err = l.write(ctx, t.loc, t.root, s.temp, body, size, received); err != nil {
		l.discard(t, s)
		return staged{}, err
	}
	file, err := run(&l.guard, ctx, t.loc.ID, func() (*os.File, error) { return t.root.Open(s.temp) })
	if err != nil {
		l.discard(t, s)
		return staged{}, refuse(CodeUnavailable, i18n.ErrLocationUnavailable, t.loc.Name)
	}
	defer file.Close()
	if s.tags, err = probe(ctx, format, file); err == nil {
		s.audioHash, err = audioHash(ctx, format, file)
	}
	if err != nil {
		l.discard(t, s)
		return staged{}, err
	}
	return s, nil
}

func (l *Library) discard(t target, s staged) {
	_ = perform(&l.guard, l.ctx, t.loc.ID, func() error { return t.root.Remove(s.temp) })
}

// entry is what is known about a file before it gets its place.
type entry struct {
	id     uuid.UUID
	format string
	// original is the name the file came with.
	original   string
	mediaType  string
	categories []uuid.UUID
	// onlyCategories keeps new music out of the default category.
	onlyCategories bool
	// commit runs inside the transaction that stores the title.
	commit func(ctx context.Context, q storage.Queries, m storage.Media) error
}

// placement says what became of a staged file.
type placement int

const (
	// placedNew added a title.
	placedNew placement = iota
	// placedRestored gave a title its missing file back.
	placedRestored
	// placedRemoved gave a removed title its file back; it stays removed.
	placedRemoved
)

// place makes a staged file part of the library. The same audio is not added
// twice; a title whose file is certainly gone gets this one instead.
func (l *Library) place(ctx context.Context, t target, s staged, e entry) (storage.Media, placement, error) {
	var none storage.Media
	l.insert.Lock()
	defer l.insert.Unlock()

	old, err := l.o.Store.MediaByAudioHash(ctx, s.audioHash)
	exists := err == nil
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return none, 0, err
	}
	if exists {
		switch l.presence(ctx, old) {
		case fileThere:
			return none, 0, duplicate(old)
		case fileUnknown:
			return none, 0, &Error{Code: CodeUnavailable, Key: i18n.ErrDuplicateUnreachable, MediaID: old.ID}
		}
		e.id = old.ID
	}

	// From here on nothing is cancelled with the request or a shutdown: a
	// renamed file must get its entry or be removed again.
	commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	final, err := run(&l.guard, commitCtx, t.loc.ID, func() (string, error) {
		name, err := claim(t.root, e.id.String()+strings.ToLower(path.Ext(e.original)))
		if err != nil {
			return "", err
		}
		if err := t.root.Rename(s.temp, name); err != nil {
			_ = t.root.Remove(name)
			return "", err
		}
		return name, syncDir(t.root, ".")
	})
	if err != nil {
		return none, 0, err
	}
	remove := func() {
		_ = perform(&l.guard, l.ctx, t.loc.ID, func() error { return t.root.Remove(final) })
	}
	info, err := run(&l.guard, commitCtx, t.loc.ID, func() (fs.FileInfo, error) { return t.root.Stat(final) })
	if err != nil {
		remove()
		return none, 0, err
	}

	var stored storage.Media
	how := placedNew
	err = l.commit(commitCtx, func(q storage.Queries) error {
		var err error
		if exists {
			if stored, how, err = restoreWith(commitCtx, q, old.ID, t.loc.ID, final, info, s, e); err != nil {
				return err
			}
		} else {
			m := storage.Media{
				ID: e.id, LocationID: t.loc.ID, Path: final, Size: info.Size(), ModifiedAt: info.ModTime(),
				Checksum: s.checksum, AudioHash: s.audioHash, OriginalName: e.original, Type: e.mediaType,
				State: storage.StatePending, Format: e.format,
			}
			apply(&m, s.tags, e.original)
			if stored, err = q.InsertMedia(commitCtx, m); err != nil {
				return err
			}
			if err := q.SetMediaCategories(commitCtx, stored.ID, e.categories); err != nil {
				return err
			}
			// New music is in the default category, too.
			if m.Type == storage.TypeMusic && !e.onlyCategories {
				if err := q.AddToDefaultCategory(commitCtx, stored.ID); err != nil {
					return err
				}
			}
			if stored, err = q.GetMedia(commitCtx, stored.ID); err != nil {
				return err
			}
		}
		if e.commit != nil && how != placedRemoved {
			return e.commit(commitCtx, q, stored)
		}
		return nil
	})
	if err != nil {
		// The file is only removed when the entry certainly does not use it:
		// a commit can fail although it happened.
		check, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
		defer cancel()
		current, lookup := l.o.Store.GetMedia(check, e.id)
		switch {
		// A restored title keeps its file name, so only size and time tell
		// whether the row holds this copy.
		case lookup == nil && current.LocationID == t.loc.ID && current.Path == final &&
			current.Size == info.Size() && current.ModifiedAt.Equal(info.ModTime().Truncate(time.Microsecond)) &&
			sameContent(current.Checksum, s.checksum):
			stored = current
		case lookup == nil || errors.Is(lookup, storage.ErrNotFound):
			remove()
			if errors.Is(err, storage.ErrConflict) {
				if same, lookup := l.o.Store.MediaByAudioHash(check, s.audioHash); lookup == nil {
					return none, 0, duplicate(same)
				}
			}
			return none, 0, err
		default:
			return none, 0, err
		}
	}
	l.Wake()
	return stored, how, nil
}

func duplicate(m storage.Media) error {
	if m.State == storage.StateRemoved {
		return &Error{Code: CodeDuplicate, Key: i18n.ErrDuplicateRemoved, MediaID: m.ID}
	}
	return &Error{Code: CodeDuplicate, Key: i18n.ErrDuplicate, MediaID: m.ID}
}

// restoreWith gives an existing title the new file. Its texts, cuts, playlists
// and categories stay.
func restoreWith(ctx context.Context, q storage.Queries, id, location uuid.UUID, name string, info fs.FileInfo,
	s staged, e entry) (storage.Media, placement, error) {
	m, err := q.LockMedia(ctx, id)
	if err != nil {
		return m, 0, err
	}
	how := placedRestored
	reanalyse := m.Format != e.format || m.AudioStartMS == nil
	m.LocationID, m.Path, m.Size, m.ModifiedAt = location, name, info.Size(), info.ModTime()
	m.Checksum, m.Format, m.OriginalName = s.checksum, e.format, e.original
	if reanalyse {
		m.AudioStartMS, m.AudioEndMS = nil, nil
	}
	switch {
	case m.State == storage.StateRemoved:
		how = placedRemoved
	case reanalyse:
		m.State, m.Error = storage.StatePending, ""
	default:
		m.State, m.Error = m.StateFor(), ""
	}
	if err := q.UpdateMedia(ctx, m); err != nil {
		return m, 0, err
	}
	stored, err := q.GetMedia(ctx, id)
	return stored, how, err
}

// What presence says about the file of a title.
type presence int

const (
	fileThere presence = iota
	// fileGone: the location answers and the file is not there.
	fileGone
	// fileUnknown: the location does not answer.
	fileUnknown
)

func (l *Library) presence(ctx context.Context, m storage.Media) presence {
	loc, err := l.o.Store.GetLocation(ctx, m.LocationID)
	if err != nil {
		return fileUnknown
	}
	root, err := l.open(ctx, loc)
	if err != nil {
		return fileUnknown
	}
	defer root.Close()
	_, err = run(&l.guard, ctx, loc.ID, func() (fs.FileInfo, error) { return root.Lstat(m.Path) })
	switch {
	case err == nil:
		return fileThere
	case errors.Is(err, fs.ErrNotExist):
		return fileGone
	}
	return fileUnknown
}

// write streams the body into a new file and returns its checksum.
func (l *Library) write(ctx context.Context, loc storage.Location, root *os.Root, name string,
	body io.Reader, size int64, received func()) ([]byte, error) {
	file, err := run(&l.guard, ctx, loc.ID, func() (*os.File, error) {
		return root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	})
	if err != nil {
		return nil, refuse(CodeUnavailable, i18n.ErrLocationUnavailable, loc.Name)
	}
	hash := sha256.New()
	buf := make([]byte, 1<<20)
	var written int64
	for {
		n, readErr := io.ReadFull(body, buf)
		if n > 0 {
			chunk := buf[:n]
			hash.Write(chunk)
			// An abandoned write keeps buf, so the loop must end then.
			if _, err := run(&l.guard, ctx, loc.ID, func() (int, error) { return file.Write(chunk) }); err != nil {
				_ = file.Close()
				return nil, refuse(CodeUnavailable, i18n.ErrLocationUnavailable, loc.Name)
			}
			written += int64(n)
		}
		if written > size {
			break
		}
		if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
			break
		}
		if readErr != nil {
			_ = file.Close()
			return nil, refuse(CodeIncomplete, i18n.ErrUploadIncomplete)
		}
	}
	// Told before the file is synced, which can take long for a large one on
	// a slow disk.
	if written == size && received != nil {
		received()
	}
	err = perform(&l.guard, ctx, loc.ID, func() error {
		if err := file.Sync(); err != nil {
			_ = file.Close()
			return err
		}
		return file.Close()
	})
	if err != nil {
		return nil, refuse(CodeUnavailable, i18n.ErrLocationUnavailable, loc.Name)
	}
	if written != size {
		return nil, refuse(CodeIncomplete, i18n.ErrUploadIncomplete)
	}
	return hash.Sum(nil), nil
}

// syncDir makes a new name in a directory permanent. Some network file systems
// cannot sync directories, which is not an error then.
func syncDir(root *os.Root, dir string) error {
	f, err := root.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	_ = f.Sync()
	return nil
}

// claim creates an empty file with a free name, so the rename that follows
// cannot overwrite anything. O_EXCL also respects file systems that ignore the
// case of names.
func claim(root *os.Root, name string) (string, error) {
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	dir, stem := path.Split(stem)
	stem = clip(stem, 200)
	for i := 1; i <= 100; i++ {
		candidate := dir + stem + ext
		if i > 1 {
			candidate = dir + stem + " (" + strconv.Itoa(i) + ")" + ext
		}
		file, err := root.OpenFile(candidate, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		return candidate, file.Close()
	}
	return "", refuse(CodeOverlap, i18n.ErrNameTaken)
}

// removeLeftovers deletes copies that a crash left unfinished in a location.
func (l *Library) removeLeftovers(ctx context.Context, loc storage.Location) {
	root, err := l.open(ctx, loc)
	if err != nil {
		return
	}
	defer root.Close()
	_ = perform(&l.guard, ctx, loc.ID, func() error {
		dir, err := root.Open(".")
		if err != nil {
			return err
		}
		defer dir.Close()
		names, err := dir.Readdirnames(-1)
		if err != nil {
			return err
		}
		for _, name := range names {
			// Those of this run belong to uploads that are going on.
			if strings.HasPrefix(name, tempPrefix) && strings.HasSuffix(name, tempSuffix) &&
				!strings.HasPrefix(name, tempPrefix+l.run+"-") {
				_ = root.Remove(name)
			}
		}
		return nil
	})
}

// sameContent reports whether two checksums are known and equal.
func sameContent(a, b []byte) bool { return len(a) > 0 && bytes.Equal(a, b) }
