package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// nameDrift is how far apart the name of a snapshot and the time in its
// manifest may be; both are taken at the start of a run.
const nameDrift = 10 * time.Minute

// locationMarker is the file the library keeps in every storage location.
const locationMarker = ".tonveil-location"

// RestoreOptions say what to bring back and how to ask for what is missing.
type RestoreOptions struct {
	Database utils.Config
	MediaDir string
	// BackupDir holds folder targets; Path is below it, or absolute.
	BackupDir string
	// Path is a folder target, or an SFTP one as
	// sftp://user@host[:port]/path, where /~/ stands for the login directory.
	Path string
	// The rest is for SFTP. PrivateKey or else Password logs in; without a
	// HostKey, ConfirmHostKey is asked about the one the server presents.
	HostKey        string
	PrivateKey     string
	Password       func(account string) (string, error)
	ConfirmHostKey func(server string, key HostKey) bool
	// Snapshot is its name; empty takes the newest.
	Snapshot     string
	EmergencyKey string
	// Passphrase is asked for only when one is needed.
	Passphrase func() (string, error)
	// Force replaces a database that is not empty.
	Force bool
	// AllowUnencrypted accepts a snapshot that is not encrypted. Nothing shows
	// who made one, so anyone who can write to the target could have.
	AllowUnencrypted bool
	// Confirm answers a question with yes or no.
	Confirm func(question string) bool
	Out     io.Writer
	Lang    i18n.Lang
}

func (o RestoreOptions) say(key i18n.Key, args ...any) {
	fmt.Fprintln(o.Out, o.Lang.T(key, args...))
}

func (o RestoreOptions) open(ctx context.Context) (files, error) {
	if strings.HasPrefix(o.Path, "sftp://") {
		return o.openRemote(ctx)
	}
	dir := o.Path
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(o.BackupDir, dir)
	}
	t, err := openFolder(dir, "", false)
	if err != nil {
		return nil, targetError(err)
	}
	return t, nil
}

// parseSFTP reads an SFTP target from an address.
func parseSFTP(address string) (Target, error) {
	var none Target
	u, err := url.Parse(address)
	if err != nil || u.User == nil {
		return none, invalid("target")
	}
	// A password in the address would show in the list of processes.
	if _, set := u.User.Password(); set {
		return none, invalid("target.password")
	}
	port := 0
	if p := u.Port(); p != "" {
		if port, err = strconv.Atoi(p); err != nil {
			return none, invalid("target.port")
		}
	}
	dir := u.Path
	switch {
	case dir == "/~":
		dir = ""
	case strings.HasPrefix(dir, "/~/"):
		dir = dir[len("/~/"):]
	}
	t := Target{Type: TargetSFTP, Path: dir, Host: u.Hostname(), Port: port, User: u.User.Username()}
	return t, t.check()
}

func (o RestoreOptions) openRemote(ctx context.Context) (files, error) {
	t, err := parseSFTP(o.Path)
	if err != nil {
		return nil, err
	}
	if t.HostKey = o.HostKey; t.HostKey == "" {
		seen, err := probeHostKey(ctx, t)
		if err != nil {
			return nil, targetError(err)
		}
		if o.ConfirmHostKey == nil || !o.ConfirmHostKey(t.address(), seen) {
			return nil, refuse(CodeConflict, i18n.ErrBackupHostKeyUnconfirmed, seen.Fingerprint, seen.Type)
		}
		t.HostKey = seen.Fingerprint
	}
	if t.Login.PrivateKey = o.PrivateKey; t.Login.PrivateKey == "" {
		if o.Password == nil {
			return nil, refuse(CodeConflict, i18n.ErrBackupLogin)
		}
		if t.Login.Password, err = o.Password(t.User + "@" + t.Host); err != nil {
			return nil, err
		}
	}
	f, err := openSFTP(ctx, t, false)
	if err != nil {
		return nil, targetError(err)
	}
	return f, nil
}

// List prints the snapshots of a target.
func List(ctx context.Context, o RestoreOptions) error {
	t, err := o.open(ctx)
	if err != nil {
		return err
	}
	defer t.Close()
	found, err := describe(t)
	if err != nil {
		return targetError(err)
	}
	if len(found) == 0 {
		return refuse(CodeConflict, i18n.ErrBackupNoSnapshot)
	}
	for _, s := range found {
		o.say(i18n.CLISnapshot, s.Name, s.Files, s.Encrypted)
	}
	return nil
}

type loaded struct {
	t        files
	dir      string
	manifest manifest
	identity *age.X25519Identity
	dumpFile string
}

// load opens a snapshot and, if it is encrypted, its key.
func (o RestoreOptions) load(ctx context.Context) (*loaded, error) {
	t, err := o.open(ctx)
	if err != nil {
		return nil, err
	}
	s := &loaded{t: t}
	fail := func(err error) (*loaded, error) {
		_ = t.Close()
		return nil, err
	}
	names, err := snapshots(t)
	if err != nil {
		return fail(targetError(err))
	}
	name := o.Snapshot
	if name == "" && len(names) > 0 {
		name = names[0]
	}
	if !snapshotName.MatchString(name) {
		return fail(refuse(CodeConflict, i18n.ErrBackupNoSnapshot))
	}
	s.dir = path.Join(snapshotsDir, name)
	file, complete, err := manifestOf(t, s.dir)
	if err != nil {
		return fail(targetError(err))
	}
	if !complete {
		return fail(refuse(CodeConflict, i18n.ErrBackupNoSnapshot))
	}
	s.dumpFile = dumpName
	switch {
	case strings.HasSuffix(file, sealedSuffix):
		s.dumpFile += sealedSuffix
		if s.identity, err = o.identity(t, name); err != nil {
			return fail(err)
		}
	case !o.AllowUnencrypted:
		return fail(refuse(CodeConflict, i18n.ErrBackupUnencrypted, name))
	}
	in, err := t.open(path.Join(s.dir, file))
	if err != nil {
		return fail(targetError(err))
	}
	defer in.Close()
	r, err := unseal(ctxReader{ctx, in}, s.identity)
	if err != nil {
		return fail(refuse(CodeInvalid, i18n.ErrBackupWrongPassphrase))
	}
	if err := json.NewDecoder(r).Decode(&s.manifest); err != nil || s.manifest.Format != formatVersion {
		return fail(refuse(CodeConflict, i18n.ErrBackupDamaged, file))
	}
	// The name decides which snapshot is the newest, but only the manifest is
	// protected: an old one under a new name would bring old keys back.
	named, err := time.Parse(timeFormat, name[:len(timeFormat)])
	if err != nil || named.Sub(s.manifest.Created).Abs() > nameDrift {
		return fail(refuse(CodeConflict, i18n.ErrBackupRenamed, name,
			s.manifest.Created.UTC().Format("2006-01-02 15:04 MST")))
	}
	o.say(i18n.CLIRestoreSnapshot, name, s.manifest.Created.Format("2006-01-02 15:04 MST"))
	return s, nil
}

// identity is the private key of a snapshot, from the emergency key or from the
// wrapped key on the target and its passphrase.
func (o RestoreOptions) identity(t files, snapshot string) (*age.X25519Identity, error) {
	if o.EmergencyKey != "" {
		return emergency(o.EmergencyKey, "")
	}
	var candidates []string
	if l, err := listOf(t, snapshot); err == nil {
		candidates = []string{l.key + sealedSuffix}
	} else {
		entries, err := t.list(keysDir)
		if err != nil {
			return nil, targetError(err)
		}
		for _, e := range entries {
			candidates = append(candidates, e.name)
		}
	}
	passphrase, err := o.Passphrase()
	if err != nil {
		return nil, err
	}
	for _, name := range candidates {
		wrapped, err := readAll(t, path.Join(keysDir, name), 1<<20)
		if err != nil {
			return nil, targetError(err)
		}
		if identity, err := unwrap(wrapped, passphrase); err == nil {
			return identity, nil
		}
	}
	return nil, errPassphrase
}

// readObject decrypts a file of the target into w and returns its sum.
func (s *loaded) readObject(ctx context.Context, name string, w io.Writer) (string, error) {
	in, err := s.t.open(name)
	if err != nil {
		return "", err
	}
	defer in.Close()
	identity := s.identity
	if !strings.HasSuffix(name, sealedSuffix) {
		identity = nil
	}
	r, err := unseal(ctxReader{ctx, in}, identity)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(w, h), r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Verify reads everything a snapshot needs and changes nothing.
func Verify(ctx context.Context, o RestoreOptions) error {
	s, err := o.load(ctx)
	if err != nil {
		return err
	}
	defer s.t.Close()
	dump := path.Join(s.dir, s.dumpFile)
	bad := 0
	damaged := func(what string) {
		o.say(i18n.CLIVerifyDamaged, what)
		bad++
	}
	if err := verifyStored(ctx, s.t, dump, s.manifest.Dump); err != nil {
		damaged(dump)
	} else if _, err := s.readObject(ctx, dump, io.Discard); err != nil {
		damaged(dump)
	}
	checked, absent := map[string]bool{}, 0
	for _, m := range s.manifest.Media {
		switch {
		case m.Object == "":
			absent++
		case !checked[m.Object]:
			checked[m.Object] = true
			if sum, err := s.readObject(ctx, m.Object, io.Discard); err != nil || sum != m.Stored {
				damaged(m.Object)
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	o.say(i18n.CLIVerifyDone, len(checked), absent)
	if bad > 0 {
		return refuse(CodeConflict, i18n.ErrBackupDamagedFiles, bad)
	}
	return nil
}

func verifyStored(ctx context.Context, t files, name string, want stored) error {
	sum, err := hex.DecodeString(want.SHA256)
	if err != nil {
		return err
	}
	return verify(ctx, t, name, want.Size, sum)
}

// fetchStored copies a file of the target into a temporary one and checks the
// copy. What was checked is then what gets used, whatever happens on the target
// in the meantime. The caller removes the file.
func fetchStored(ctx context.Context, t files, name string, want stored) (*os.File, error) {
	in, err := t.open(name)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	out, err := os.CreateTemp("", "tonveil-restore-*")
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), ctxReader{ctx, in})
	if err == nil && (n != want.Size || hex.EncodeToString(h.Sum(nil)) != want.SHA256) {
		err = errDamaged
	}
	if err == nil {
		_, err = out.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = out.Close()
		_ = os.Remove(out.Name())
		return nil, err
	}
	return out, nil
}

// Restore brings a snapshot back. The database is built beside the current one
// and only takes its place when everything is done; the current one is kept
// under another name. No file is ever overwritten.
func Restore(ctx context.Context, o RestoreOptions) error {
	s, err := o.load(ctx)
	if err != nil {
		return err
	}
	defer s.t.Close()
	if latest := storage.LatestSchema(); s.manifest.Schema > latest {
		return refuse(CodeConflict, i18n.ErrBackupNewer, s.manifest.Schema, latest)
	}
	dump := path.Join(s.dir, s.dumpFile)
	local, err := fetchStored(ctx, s.t, dump, s.manifest.Dump)
	switch {
	case errors.Is(err, errDamaged), errors.Is(err, fs.ErrNotExist):
		return refuse(CodeConflict, i18n.ErrBackupDamaged, dump)
	case err != nil:
		// E.g. no room for the local copy: the backup may well be fine.
		return err
	}
	defer func() {
		_ = local.Close()
		_ = os.Remove(local.Name())
	}()

	target := o.Database.DBName
	maintenance := o.Database
	maintenance.DBName = "postgres"
	admin, err := pgx.Connect(ctx, maintenance.DSN())
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close(context.WithoutCancel(ctx)) }()
	// The dump is SQL the database runs as this user.
	var super bool
	if err := admin.QueryRow(ctx, "SELECT current_setting('is_superuser') = 'on'").Scan(&super); err != nil {
		return err
	}
	if super {
		o.say(i18n.LogSuperuser)
	}
	exists, err := o.free(ctx, admin)
	if err != nil {
		return err
	}

	stamp := s.manifest.Created.Format("20060102150405") + "_" + uuid.NewString()[:4]
	fresh := o.Database
	fresh.DBName = clipName(target, "_restore_"+stamp)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident(fresh.DBName)); err != nil {
		return err
	}
	swapped := false
	defer func() {
		if !swapped {
			drop, cancel := context.WithTimeout(context.WithoutCancel(ctx), targetTimeout)
			defer cancel()
			_, _ = admin.Exec(drop, "DROP DATABASE IF EXISTS "+ident(fresh.DBName)+" WITH (FORCE)")
		}
	}()

	plainDump, err := unseal(ctxReader{ctx, local}, s.identity)
	if err != nil {
		return refuse(CodeConflict, i18n.ErrBackupDamaged, dump)
	}
	o.say(i18n.CLIRestoreDatabase)
	if err := runTool(ctx, fresh, "pg_restore", plainDump, nil, "--single-transaction", "--exit-on-error",
		"--no-owner", "--no-privileges"); err != nil {
		return err
	}

	// Opening it migrates an older schema, so the rows below fit this program.
	store, err := storage.Open(ctx, fresh.DSN())
	if err != nil {
		return err
	}
	defer store.Close()
	o.say(i18n.CLIRestoreFiles)
	if err := o.media(ctx, s, store); err != nil {
		return err
	}
	// The passphrase may have changed after the snapshot: the key the target
	// holds is the current one, and a later run would write the older one back.
	var wrapped []byte
	b, found, err := store.GetBackup(ctx)
	if err != nil {
		return err
	}
	if found && b.KeyID != "" {
		wrapped, err = readAll(s.t, path.Join(keysDir, b.KeyID+sealedSuffix), 1<<20)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return targetError(err)
		}
	}
	err = store.InTx(ctx, func(q storage.Queries) error {
		if len(wrapped) > 0 {
			if err := q.SetBackupWrappedKey(ctx, b.KeyID, wrapped); err != nil {
				return err
			}
		}
		if err := q.RestoredBackup(ctx); err != nil {
			return err
		}
		return q.ClearResumeAll(ctx)
	})
	if err != nil {
		return err
	}
	store.Close()

	before := clipName(target, "_before_"+stamp)
	err = pgx.BeginFunc(ctx, admin, func(tx pgx.Tx) error {
		if exists {
			if _, err := tx.Exec(ctx, "ALTER DATABASE "+ident(target)+" RENAME TO "+ident(before)); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, "ALTER DATABASE "+ident(fresh.DBName)+" RENAME TO "+ident(target))
		return err
	})
	if err != nil {
		return err
	}
	swapped = true
	if exists {
		o.say(i18n.CLIRestoreOld, before, ident(before))
	}
	o.say(i18n.CLIRestoreDone)
	return nil
}

func ident(name string) string { return pgx.Identifier{name}.Sanitize() }

// clipName keeps a database name within the limit of PostgreSQL.
func clipName(name, suffix string) string { return name[:min(len(name), 63-len(suffix))] + suffix }

// free makes sure no server uses the database and that nothing gets lost.
func (o RestoreOptions) free(ctx context.Context, admin *pgx.Conn) (exists bool, err error) {
	name := o.Database.DBName
	err = admin.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)", name).Scan(&exists)
	if err != nil || !exists {
		return exists, err
	}
	var others int
	// Sessions have a user, the helpers of the database none. The backend type
	// would not do: it is hidden for the sessions of other roles.
	err = admin.QueryRow(ctx,
		"SELECT count(*) FROM pg_stat_activity WHERE datname = $1 AND usesysid IS NOT NULL", name).
		Scan(&others)
	if err != nil {
		return true, err
	}
	if others > 0 {
		return true, refuse(CodeConflict, i18n.ErrBackupServerRunning)
	}
	if o.Force {
		return true, nil
	}
	current, err := pgx.Connect(ctx, o.Database.DSN())
	if err != nil {
		return true, err
	}
	defer func() { _ = current.Close(context.WithoutCancel(ctx)) }()
	for _, table := range []string{"streams", "media", "api_keys"} {
		var there, filled bool
		if err := current.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&there); err != nil {
			return true, err
		}
		if !there {
			continue
		}
		if err := current.QueryRow(ctx, "SELECT EXISTS (SELECT FROM "+ident(table)+")").Scan(&filled); err != nil {
			return true, err
		}
		if filled {
			return true, refuse(CodeConflict, i18n.ErrBackupNotEmpty)
		}
	}
	return true, nil
}

// media puts the audio files back where the restored database expects them.
func (o RestoreOptions) media(ctx context.Context, s *loaded, store *storage.Store) error {
	outer, err := os.OpenRoot(o.MediaDir)
	if err != nil {
		return err
	}
	defer outer.Close()
	locations, err := store.ListLocations(ctx)
	if err != nil {
		return err
	}
	roots := map[uuid.UUID]*os.Root{}
	defer func() {
		for _, r := range roots {
			_ = r.Close()
		}
	}()
	for _, l := range locations {
		if root := o.location(outer, l); root != nil {
			roots[l.ID] = root
		}
	}

	var kept, restored, missing int
	for _, entry := range s.manifest.Media {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		m, err := store.GetMedia(ctx, entry.ID)
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		root := roots[m.LocationID]
		// A file that fits is kept.
		sum := ""
		if root != nil {
			sum = sumOf(ctx, root, m.Path)
		}
		switch {
		case sum != "" && (sum == entry.Checksum || sum == entry.Stored):
			kept++
		case root != nil && entry.Object != "":
			name, err := s.fetch(ctx, root, m, entry)
			if err != nil {
				o.say(i18n.CLIVerifyDamaged, entry.Object+": "+err.Error())
				missing++
				if err := markMissing(ctx, store, m); err != nil {
					return err
				}
				continue
			}
			m.Path, sum = name, entry.Stored
			restored++
		default:
			missing++
			if err := markMissing(ctx, store, m); err != nil {
				return err
			}
			continue
		}
		// The row has to fit the file that is there now.
		info, err := root.Stat(m.Path)
		if err != nil {
			return err
		}
		m.Size, m.ModifiedAt = info.Size(), info.ModTime()
		changed := sum != entry.Checksum
		if changed {
			if m.Checksum, err = hex.DecodeString(sum); err != nil {
				return err
			}
			m.AudioStartMS, m.AudioEndMS = nil, nil
		}
		if m.State != storage.StateRemoved && (changed || m.State == storage.StateMissing) {
			m.State, m.Error = m.StateFor(), ""
		}
		if err := store.UpdateMedia(ctx, m); err != nil {
			return err
		}
	}
	o.say(i18n.CLIRestoreCounts, kept, restored, missing)
	return nil
}

func markMissing(ctx context.Context, store *storage.Store, m storage.Media) error {
	if m.State == storage.StateRemoved || m.State == storage.StateMissing {
		return nil
	}
	m.State = storage.StateMissing
	return store.UpdateMedia(ctx, m)
}

// location opens the directory of a storage location. Before anything is made
// in a directory without its marker, the user is asked.
func (o RestoreOptions) location(outer *os.Root, l storage.Location) *os.Root {
	root, err := outer.OpenRoot(l.Path)
	if err == nil {
		data, err := root.ReadFile(locationMarker)
		if err == nil && strings.TrimSpace(string(data)) == l.ID.String() {
			return root
		}
		_ = root.Close()
	} else if !errors.Is(err, fs.ErrNotExist) {
		o.say(i18n.CLIRestoreNoLocation, l.Name, err.Error())
		return nil
	}
	if !o.Confirm(o.Lang.T(i18n.CLIRestoreAsk, l.Name, filepath.Join(o.MediaDir, l.Path))) {
		return nil
	}
	err = outer.MkdirAll(l.Path, 0o755)
	if err == nil {
		root, err = outer.OpenRoot(l.Path)
	}
	if err == nil {
		err = root.WriteFile(locationMarker, []byte(l.ID.String()+"\n"), 0o644)
	}
	if err != nil {
		o.say(i18n.CLIRestoreNoLocation, l.Name, err.Error())
		return nil
	}
	return root
}

// sumOf is the checksum of a file; empty if it cannot be read.
func sumOf(ctx context.Context, root *os.Root, name string) string {
	f, err := root.Open(name)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, ctxReader{ctx, f}); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// fetch writes the copy of a title into its location and returns the name it
// got. A file that is in the way stays.
func (s *loaded) fetch(ctx context.Context, root *os.Root, m storage.Media, entry title) (string, error) {
	dir := path.Dir(m.Path)
	if err := root.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// The name of an unfinished upload, so the server cleans up after a crash.
	temp := path.Join(dir, ".upload-restore-"+uuid.NewString()+".part")
	out, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Remove(temp) }()
	sum, err := s.readObject(ctx, entry.Object, out)
	err = errors.Join(err, out.Sync(), out.Close())
	if err != nil {
		return "", err
	}
	if sum != entry.Stored {
		return "", errDamaged
	}
	if err := root.Chtimes(temp, entry.ModifiedAt, entry.ModifiedAt); err != nil {
		return "", err
	}
	name := m.Path
	ext := path.Ext(name)
	for n := 1; n <= 1000; n++ {
		if _, err := root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
			return name, root.Rename(temp, name)
		}
		name = path.Join(dir, m.ID.String()+"~"+strconv.Itoa(n)+ext)
	}
	return "", fs.ErrExist
}
