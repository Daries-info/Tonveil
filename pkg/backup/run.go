package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// job is one run of the backup.
type job struct {
	s        *Service
	t        files
	settings Settings
	key      string
	// recipient is nil for an unencrypted backup.
	recipient *age.X25519Recipient
	// objects are the title files already on the target.
	objects map[string]bool
	// done holds what was decided for a file, so it is read only once.
	done  map[string]copied
	names map[uuid.UUID]string
}

type copied struct {
	title   title
	warning string
}

func (s *Service) run(ctx context.Context, b storage.Backup, settings Settings) (name string, warnings []string, err error) {
	t, err := s.openTarget(ctx, settings.Target, false)
	if err != nil {
		return "", nil, targetError(err)
	}
	defer t.Close()
	owner, found, err := readMarker(t)
	switch {
	case err != nil:
		return "", nil, targetError(err)
	case !found:
		return "", nil, refuse(CodeUnavailable, i18n.ErrBackupNoMarker)
	case owner != b.InstallationID:
		return "", nil, refuse(CodeConflict, i18n.ErrBackupForeign)
	}
	j := &job{s: s, t: t, settings: settings, key: plainKey, done: map[string]copied{}, objects: map[string]bool{}}
	if settings.Encrypted {
		if j.recipient, err = age.ParseX25519Recipient(b.PublicKey); err != nil {
			return "", nil, err
		}
		j.key = b.KeyID
		// The target may have been away when the passphrase changed.
		if err := writeKey(ctx, t, b.KeyID, b.WrappedKey); err != nil {
			return "", nil, targetError(err)
		}
	}
	if err := j.tidy(); err != nil {
		return "", nil, targetError(err)
	}
	entries, err := t.list(path.Join(mediaDir, j.key))
	if err != nil {
		return "", nil, targetError(err)
	}
	for _, e := range entries {
		j.objects[path.Join(mediaDir, j.key, e.name)] = true
	}

	// First copy from the current list: a file replaced while the database is
	// dumped is then already there.
	if _, err := j.copyAll(ctx, s.o.Store.Queries); err != nil {
		return "", nil, err
	}

	name, err = j.snapshotName()
	if err != nil {
		return "", nil, targetError(err)
	}
	dir := path.Join(snapshotsDir, name)
	m := manifest{Format: formatVersion, Created: s.now().UTC().Truncate(time.Second),
		Installation: b.InstallationID, Contents: settings.Contents, Warnings: []string{}}
	var results []copied
	var media []storage.BackupMedia
	err = s.o.Store.InSnapshot(ctx, func(q storage.Queries, id string) error {
		var err error
		if m.Schema, err = q.SchemaVersion(ctx); err != nil {
			return err
		}
		if media, err = q.BackupMediaList(ctx); err != nil {
			return err
		}
		args := []string{"--format=custom", "--snapshot=" + id}
		// The login of the target never goes into a backup.
		for _, table := range append([]string{"backup_secret"}, settings.Contents.excluded()...) {
			args = append(args, "--exclude-table-data="+table)
		}
		m.Dump, err = j.sealed(ctx, dir, dumpName, func(w io.Writer) error {
			return runTool(ctx, s.o.Database, "pg_dump", nil, w, args...)
		})
		return err
	})
	if err != nil {
		return "", nil, targetError(err)
	}
	// Then what was added in between, with the list that fits the dump.
	if results, err = j.copy(ctx, s.o.Store.Queries, media); err != nil {
		return "", nil, err
	}
	var objects []string
	for _, r := range results {
		m.Media = append(m.Media, r.title)
		if r.warning != "" {
			m.Warnings = append(m.Warnings, r.warning)
		}
		if r.title.Object != "" {
			objects = append(objects, r.title.Object)
		}
	}
	slices.Sort(objects)
	objects = slices.Compact(objects)

	if _, err := put(ctx, t, dir, func(w io.Writer) error {
		_, err := w.Write(encodeList(m.Created, j.key, objects))
		return err
	}, func() string { return listName }); err != nil {
		return "", nil, targetError(err)
	}
	// The manifest comes last: with it the snapshot is complete.
	data, err := json.Marshal(m)
	if err != nil {
		return "", nil, err
	}
	if _, err := j.sealed(ctx, dir, manifestName, func(w io.Writer) error {
		_, err := io.Copy(w, bytes.NewReader(data))
		return err
	}); err != nil {
		return "", nil, targetError(err)
	}
	// What concerns the whole run comes first, as the status keeps only so many.
	var first []string
	if unknown, err := s.unknownLocation(ctx, settings.Contents); err != nil {
		return "", nil, err
	} else if unknown != uuid.Nil {
		first = append(first, s.o.Lang.T(i18n.BackupLocationGone, unknown))
	}
	elsewhere, err := j.onlyElsewhere(results)
	switch {
	case err != nil:
		first = append(first, s.o.Lang.T(i18n.BackupPruneFailed, err.Error()))
	case elsewhere:
		first = append(first, s.o.Lang.T(i18n.BackupPruneKept))
	default:
		if err := prune(t, name, settings.Keep, b.KeyID); err != nil {
			first = append(first, s.o.Lang.T(i18n.BackupPruneFailed, err.Error()))
		}
	}
	return name, append(first, m.Warnings...), nil
}

// onlyElsewhere reports whether a title that could not be copied has a copy
// under another key, which must then not be removed.
func (j *job) onlyElsewhere(results []copied) (bool, error) {
	missing := map[string]bool{}
	for _, r := range results {
		if r.title.Object == "" && r.warning != "" {
			missing[r.title.ID.String()] = true
		}
	}
	if len(missing) == 0 {
		return false, nil
	}
	dirs, err := j.t.list(mediaDir)
	if err != nil {
		return false, err
	}
	for _, d := range dirs {
		if d.name == j.key {
			continue
		}
		entries, err := j.t.list(path.Join(mediaDir, d.name))
		if err != nil {
			return false, err
		}
		for _, e := range entries {
			if len(e.name) > 36 && missing[e.name[:36]] {
				return true, nil
			}
		}
	}
	return false, nil
}

// sealed writes a file of a snapshot, encrypted if the backup is.
func (j *job) sealed(ctx context.Context, dir, name string, write func(w io.Writer) error) (stored, error) {
	if j.recipient != nil {
		name += sealedSuffix
	}
	return put(ctx, j.t, dir, func(w io.Writer) error {
		sealed, err := seal(w, j.recipient)
		if err != nil {
			return err
		}
		if err := write(sealed); err != nil {
			return err
		}
		return sealed.Close()
	}, func() string { return name })
}

// tidy removes what an aborted run left: files without their name and
// snapshots without a manifest. Finished title files stay.
func (j *job) tidy() error {
	snapshots, err := j.t.list(snapshotsDir)
	if err != nil {
		return err
	}
	for _, e := range snapshots {
		if !e.dir || !snapshotName.MatchString(e.name) {
			continue
		}
		dir := path.Join(snapshotsDir, e.name)
		if _, complete, err := manifestOf(j.t, dir); err != nil {
			return err
		} else if !complete {
			if err := removeTree(j.t, dir); err != nil {
				return err
			}
		}
	}
	parts := []string{keysDir, path.Join(mediaDir, j.key)}
	for _, dir := range parts {
		entries, err := j.t.list(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if isPart(e.name) {
				if err := j.t.remove(path.Join(dir, e.name)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (j *job) snapshotName() (string, error) {
	base := j.s.now().UTC().Format(timeFormat)
	entries, err := j.t.list(snapshotsDir)
	if err != nil {
		return "", err
	}
	name := base
	for i := 2; slices.ContainsFunc(entries, func(e entry) bool { return e.name == name }); i++ {
		name = base + "-" + strconv.Itoa(i)
	}
	return name, nil
}

func (j *job) copyAll(ctx context.Context, q storage.Queries) ([]copied, error) {
	media, err := q.BackupMediaList(ctx)
	if err != nil {
		return nil, err
	}
	return j.copy(ctx, q, media)
}

func (j *job) copy(ctx context.Context, q storage.Queries, media []storage.BackupMedia) ([]copied, error) {
	locations, err := q.ListLocations(ctx)
	if err != nil {
		return nil, err
	}
	j.names = map[uuid.UUID]string{}
	for _, l := range locations {
		j.names[l.ID] = l.Name
	}
	results := make([]copied, 0, len(media))
	for _, m := range media {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		key := m.ID.String() + "/" + hex.EncodeToString(m.Checksum) + "/" + m.LocationID.String() + "/" + m.Path
		result, known := j.done[key]
		if !known || (result.title.Object == "" && result.warning != "") {
			if result, err = j.file(ctx, m); err != nil {
				return nil, err
			}
			j.done[key] = result
		}
		results = append(results, result)
	}
	return results, nil
}

// file makes sure the audio file of a title is on the target. An error ends the
// run; a file that cannot be read only gives a warning.
func (j *job) file(ctx context.Context, m storage.BackupMedia) (copied, error) {
	result := copied{title: title{ID: m.ID, LocationID: m.LocationID, Path: m.Path, Size: m.Size,
		ModifiedAt: m.ModifiedAt, Checksum: hex.EncodeToString(m.Checksum)}}
	if !j.settings.Contents.selects(m) {
		return result, nil
	}
	have := func(checksum []byte) bool {
		object := objectPath(j.key, m.ID, checksum, m.Path)
		if !j.objects[object] {
			return false
		}
		result.title.Object, result.title.Stored = object, hex.EncodeToString(checksum)
		return true
	}
	// A copy made earlier counts, whatever has happened to the file since.
	if have(m.Checksum) {
		return result, nil
	}
	unreadable := func() (copied, error) {
		result.warning = j.s.o.Lang.T(i18n.BackupUnreadable, m.ID, j.names[m.LocationID]+"/"+m.Path)
		return result, ctx.Err()
	}
	source := storage.Media{ID: m.ID, LocationID: m.LocationID, Path: m.Path}
	in, info, err := j.s.o.Library.Source(ctx, source)
	if err != nil {
		return unreadable()
	}
	defer func() { _ = in.Close() }()
	differs := func() { result.warning = j.s.o.Lang.T(i18n.BackupDiffers, m.ID, j.names[m.LocationID]+"/"+m.Path) }
	// A file changed by hand is known under its own sum, which saves copying
	// it again on every run.
	if info.Size() != m.Size || !info.ModTime().Truncate(time.Microsecond).Equal(m.ModifiedAt) {
		h := sha256.New()
		if _, err := io.Copy(h, ctxReader{ctx, in}); err != nil {
			return unreadable()
		}
		sum := h.Sum(nil)
		if have(sum) {
			if !bytes.Equal(sum, m.Checksum) {
				differs()
			}
			return result, nil
		}
		_ = in.Close()
		if in, _, err = j.s.o.Library.Source(ctx, source); err != nil {
			in = io.NopCloser(bytes.NewReader(nil))
			return unreadable()
		}
	}

	var sum []byte
	var readErr error
	object, err := put(ctx, j.t, path.Join(mediaDir, j.key), func(w io.Writer) error {
		sealed, err := seal(w, j.recipient)
		if err != nil {
			return err
		}
		h := sha256.New()
		from := &faulty{r: ctxReader{ctx, in}}
		if _, err := io.Copy(sealed, io.TeeReader(from, h)); err != nil {
			readErr = from.err
			return err
		}
		sum = h.Sum(nil)
		return sealed.Close()
	}, func() string { return path.Base(objectPath(j.key, m.ID, sum, m.Path)) })
	switch {
	case readErr != nil && ctx.Err() == nil:
		return unreadable()
	case err != nil:
		return result, targetError(err)
	}
	j.objects[object.Name] = true
	result.title.Object, result.title.Stored = object.Name, hex.EncodeToString(sum)
	if !bytes.Equal(sum, m.Checksum) {
		differs()
	}
	return result, nil
}

// faulty remembers whether reading the source failed, as opposed to writing.
type faulty struct {
	r   io.Reader
	err error
}

func (f *faulty) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if err != nil && err != io.EOF {
		f.err = err
	}
	return n, err
}

func readMarker(t files) (uuid.UUID, bool, error) {
	data, err := readAll(t, markerName, 4096)
	if errors.Is(err, fs.ErrNotExist) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, err
	}
	var m marker
	if err := json.Unmarshal(data, &m); err != nil || m.Format != formatVersion {
		return uuid.Nil, false, errors.New("unknown marker on the target")
	}
	return m.Installation, true, nil
}

// writeKey keeps the wrapped key of the target up to date.
func writeKey(ctx context.Context, t files, id string, wrapped []byte) error {
	name := id + sealedSuffix
	current, err := readAll(t, path.Join(keysDir, name), 1<<20)
	if err == nil && bytes.Equal(current, wrapped) {
		return nil
	}
	_, err = put(ctx, t, keysDir, func(w io.Writer) error {
		_, err := w.Write(wrapped)
		return err
	}, func() string { return name })
	return err
}

// targetError turns a failure of the target into one with a message.
func targetError(err error) error {
	var known *Error
	if err == nil || errors.As(err, &known) || errors.Is(err, context.Canceled) {
		return err
	}
	return refuse(CodeUnavailable, i18n.ErrBackupTarget, err.Error())
}
