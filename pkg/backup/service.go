package backup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"filippo.io/age"
	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// Status of the last run.
const (
	StatusOK       = "ok"
	StatusWarnings = "warnings"
	StatusFailed   = "failed"
)

const (
	// targetTimeout bounds what a request does on a target.
	targetTimeout = 30 * time.Second
	// tick is how often the schedule is looked at.
	tick = 30 * time.Second
	// maxWarnings are kept for the status.
	maxWarnings = 100
)

// Source opens the audio file of a title.
type Source interface {
	Source(ctx context.Context, m storage.Media) (io.ReadCloser, fs.FileInfo, error)
}

// Options are the parts the backup needs.
type Options struct {
	Store    *storage.Store
	Database utils.Config
	Library  Source
	// Dir holds the folder targets, MediaDir the storage locations.
	Dir      string
	MediaDir string
	Hub      *utils.Hub
	Logger   *slog.Logger
	Lang     i18n.Lang
	// WorkFactor lowers the cost of a passphrase in tests; 0 is the default.
	WorkFactor int
}

// Service runs backups, on request and by the schedule.
type Service struct {
	o      Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	now    func() time.Time

	// mu guards running: one run or change of the configuration at a time.
	mu      sync.Mutex
	running bool
}

// New creates the service. Call Start to follow the schedule.
func New(o Options) *Service {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Lang == "" {
		o.Lang = i18n.Default
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{o: o, ctx: ctx, cancel: cancel, now: time.Now}
}

// Start follows the schedule in the background.
func (s *Service) Start() {
	if err := s.interrupted(s.ctx); err != nil {
		s.o.Logger.Error(s.o.Lang.T(i18n.LogBackupFailed), "error", err)
	}
	s.wg.Go(func() {
		timer := time.NewTicker(tick)
		defer timer.Stop()
		for {
			if err := s.due(s.ctx); err != nil && s.ctx.Err() == nil {
				s.o.Logger.Error(s.o.Lang.T(i18n.LogBackupFailed), "error", s.message(err))
			}
			select {
			case <-s.ctx.Done():
				return
			case <-timer.C:
			}
		}
	})
}

// interrupted records a run that never ended, e.g. after a power cut.
func (s *Service) interrupted(ctx context.Context) error {
	b, found, err := s.o.Store.GetBackup(ctx)
	if err != nil || !found || b.StartedAt == nil || (b.FinishedAt != nil && !b.StartedAt.After(*b.FinishedAt)) {
		return err
	}
	return s.o.Store.SetBackupFinished(ctx, s.now(), StatusFailed, s.o.Lang.T(i18n.ErrBackupInterrupted), "", nil)
}

// Close ends a running backup and the schedule.
func (s *Service) Close() {
	s.cancel()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	// A hanging network share must not keep the server from stopping.
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
}

// due starts a backup if a planned time has passed since the last one served.
// Missed times are made up once.
func (s *Service) due(ctx context.Context) error {
	b, found, err := s.o.Store.GetBackup(ctx)
	if err != nil || !found {
		return err
	}
	settings, err := decodeSettings(b)
	if err != nil {
		return err
	}
	slot, ok := settings.Schedule.last(s.now())
	if !ok || (b.ScheduledAt != nil && !b.ScheduledAt.Before(slot)) {
		return nil
	}
	if !s.claim() {
		return nil
	}
	// Noted before the run, so a failing backup does not start over and over.
	if err := s.o.Store.SetBackupScheduled(ctx, &slot); err != nil {
		s.release()
		return err
	}
	s.wg.Go(func() { s.execute(&served{b.ScheduledAt}) })
	return nil
}

func (s *Service) claim() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		return false
	}
	s.running = true
	return true
}

func (s *Service) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running = false
}

// Running reports whether a backup runs or the configuration changes.
func (s *Service) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// Run starts a backup in the background.
func (s *Service) Run(ctx context.Context) error {
	_, found, err := s.o.Store.GetBackup(ctx)
	if err != nil {
		return err
	}
	if !found {
		return refuse(CodeConflict, i18n.ErrBackupNotConfigured)
	}
	if !s.claim() {
		return refuse(CodeConflict, i18n.ErrBackupRunning)
	}
	s.wg.Go(func() { s.execute(nil) })
	return nil
}

// served is the planned time before a scheduled run took the next one.
type served struct{ before *time.Time }

func (s *Service) execute(scheduled *served) {
	defer s.release()
	ctx := s.ctx
	name, warnings, err := s.once(ctx)
	status, message := StatusOK, ""
	stopped := err != nil && ctx.Err() != nil
	switch {
	case stopped:
		status, message = StatusFailed, s.o.Lang.T(i18n.ErrBackupInterrupted)
	case err != nil:
		status, message = StatusFailed, s.message(err)
	case len(warnings) > 0:
		status = StatusWarnings
	}
	if len(warnings) > maxWarnings {
		warnings = warnings[:maxWarnings]
	}
	// Stored even if the server is stopping.
	store, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	// A run a stop cut short is made up after the next start. After a crash it
	// is not, or a run that brings the server down would start over and over.
	if stopped && scheduled != nil {
		if err := s.o.Store.SetBackupScheduled(store, scheduled.before); err != nil {
			s.o.Logger.Error(s.o.Lang.T(i18n.LogBackupFailed), "error", err)
		}
	}
	if err := s.o.Store.SetBackupFinished(store, s.now(), status, message, name, warnings); err != nil {
		s.o.Logger.Error(s.o.Lang.T(i18n.LogBackupFailed), "error", err)
	}
	if status == StatusFailed {
		s.o.Logger.Error(s.o.Lang.T(i18n.LogBackupFailed), "error", message)
		s.publish("backup.failed", map[string]any{})
		return
	}
	s.o.Logger.Info(s.o.Lang.T(i18n.LogBackupDone), "snapshot", name, "warnings", len(warnings))
	s.publish("backup.finished", map[string]any{"snapshot": name, "warnings": len(warnings)})
}

func (s *Service) once(ctx context.Context) (string, []string, error) {
	b, found, err := s.o.Store.GetBackup(ctx)
	if err != nil {
		return "", nil, err
	}
	if !found {
		return "", nil, refuse(CodeConflict, i18n.ErrBackupNotConfigured)
	}
	settings, err := decodeSettings(b)
	if err != nil {
		return "", nil, err
	}
	if err := s.o.Store.SetBackupStarted(ctx, s.now()); err != nil {
		return "", nil, err
	}
	return s.run(ctx, b, settings)
}

func (s *Service) publish(eventType string, data map[string]any) {
	s.o.Hub.Publish(utils.Event{Type: eventType, Data: data})
}

func (s *Service) message(err error) string {
	var known *Error
	if errors.As(err, &known) {
		return s.o.Lang.T(known.Key, known.Args...)
	}
	return err.Error()
}

// decodeSettings returns the stored settings, with the login of the target.
func decodeSettings(b storage.Backup) (Settings, error) {
	settings := Defaults()
	err := json.Unmarshal(b.Settings, &settings)
	settings.Target.Login = Login{Password: b.TargetPassword, PrivateKey: b.TargetKey}
	return settings, err
}

func (s *Service) openTarget(ctx context.Context, t Target, create bool) (files, error) {
	if t.Type == TargetSFTP {
		return openSFTP(ctx, t, create)
	}
	f, err := openFolder(s.o.Dir, t.Path, create)
	if errors.Is(err, fs.ErrPermission) {
		return nil, refuse(CodeUnavailable, i18n.ErrBackupNotWritable, os.Getuid(), path.Join(s.o.Dir, t.Path))
	}
	return f, err
}

// State is the configuration without secrets, with the last run.
type State struct {
	Configured bool
	Settings   Settings
	// Login says which kind of login is stored for the target, not the login.
	Login      string
	KeyID      string
	Running    bool
	StartedAt  *time.Time
	FinishedAt *time.Time
	Status     string
	Error      string
	Snapshot   string
	Warnings   []string
	NextRunAt  *time.Time
}

// State describes the backup.
func (s *Service) State(ctx context.Context) (State, error) {
	// Asked first: a run that is over has stored its result, which a row read
	// before may not have yet.
	running := s.Running()
	b, found, err := s.o.Store.GetBackup(ctx)
	if err != nil {
		return State{}, err
	}
	state := State{Settings: Defaults(), Warnings: []string{}, Running: running}
	if !found {
		return state, nil
	}
	if state.Settings, err = decodeSettings(b); err != nil {
		return State{}, err
	}
	state.Login = state.Settings.Target.Login.Kind()
	state.Settings.Target.Login = Login{}
	state.Configured, state.KeyID = true, b.KeyID
	state.StartedAt, state.FinishedAt = b.StartedAt, b.FinishedAt
	state.Status, state.Error, state.Snapshot, state.Warnings = b.Status, b.Error, b.Snapshot, b.Warnings
	if next, ok := state.Settings.Schedule.next(s.now()); ok {
		state.NextRunAt = &next
	}
	return state, nil
}

// Change is a new configuration.
type Change struct {
	Settings Settings
	// Passphrase protects a new key pair, or replaces the one of the current
	// pair together with OldPassphrase or EmergencyKey.
	Passphrase    string
	OldPassphrase string
	EmergencyKey  string
	// NewKey makes a new pair even though there is one.
	NewKey bool
	// Adopt takes over a target that belongs to another installation.
	Adopt bool
}

// Configure stores a new configuration. If it makes a key pair, it returns the
// emergency key, which is shown this one time. commit runs in the transaction.
func (s *Service) Configure(ctx context.Context, change Change,
	commit func(q storage.Queries, settings Settings) error) (emergencyKey string, err error) {
	if !s.claim() {
		return "", refuse(CodeConflict, i18n.ErrBackupRunning)
	}
	defer s.release()
	b, found, err := s.o.Store.GetBackup(ctx)
	if err != nil {
		return "", err
	}
	settings := change.Settings
	if err := settings.check(); err != nil {
		return "", err
	}
	old := Defaults()
	if found {
		if old, err = decodeSettings(b); err != nil {
			return "", err
		}
	} else {
		b.InstallationID = uuid.New()
	}
	if err := s.completeTarget(ctx, &settings.Target, old.Target); err != nil {
		return "", err
	}
	if unknown, err := s.unknownLocation(ctx, settings.Contents); err != nil {
		return "", err
	} else if unknown != uuid.Nil && !slices.Contains(old.Contents.LocationIDs, unknown) {
		return "", invalid("contents.location_ids")
	}
	if emergencyKey, err = s.keys(&b, settings, change); err != nil {
		return "", err
	}
	if settings.Schedule != old.Schedule || !found {
		// Nothing is made up for the time before the schedule existed.
		b.ScheduledAt = nil
		if slot, ok := settings.Schedule.last(s.now()); ok {
			b.ScheduledAt = &slot
		}
	}
	// A target that stays as it is may be away for now; a run brings it up to
	// date.
	if !found || settings.Target != old.Target || change.Adopt {
		_, err := bounded(ctx, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, s.prepare(ctx, b, settings, change.Adopt)
		})
		if err != nil {
			return "", err
		}
	} else {
		foreign, err := bounded(ctx, func(ctx context.Context) (bool, error) {
			t, err := s.openTarget(ctx, settings.Target, false)
			if err != nil {
				return false, err
			}
			defer t.Close()
			owner, ok, err := readMarker(t)
			if err != nil || !ok || owner != b.InstallationID {
				return err == nil && ok, err
			}
			if !settings.Encrypted {
				return false, nil
			}
			return false, writeKey(ctx, t, b.KeyID, b.WrappedKey)
		})
		// A target that cannot be reached is no reason to refuse; one that
		// belongs to someone else is.
		if err == nil && foreign {
			return "", refuse(CodeConflict, i18n.ErrBackupForeign)
		}
	}
	if b.Settings, err = json.Marshal(settings); err != nil {
		return "", err
	}
	b.TargetPassword, b.TargetKey = settings.Target.Login.Password, settings.Target.Login.PrivateKey
	err = s.o.Store.InTx(ctx, func(q storage.Queries) error {
		if err := q.SaveBackupConfig(ctx, b); err != nil {
			return err
		}
		return commit(q, settings)
	})
	if err != nil {
		return "", err
	}
	return emergencyKey, nil
}

// inherit fills in what an SFTP target leaves out from the one in use, as far
// as it is the same server. The login only follows with the same host key, so
// it never goes to a server that was not confirmed for it.
func inherit(t *Target, old Target) {
	if !t.sameServer(old) {
		return
	}
	if t.HostKey == "" {
		t.HostKey = old.HostKey
	}
	if t.Login == (Login{}) && t.HostKey == old.HostKey {
		t.Login = old.Login
	}
}

// completeTarget makes sure an SFTP target can be stored.
func (s *Service) completeTarget(ctx context.Context, t *Target, old Target) error {
	if t.Type != TargetSFTP {
		return nil
	}
	inherit(t, old)
	if t.HostKey == "" {
		seen, err := bounded(ctx, func(ctx context.Context) (HostKey, error) { return probeHostKey(ctx, *t) })
		if err != nil {
			return targetError(err)
		}
		return refuse(CodeConflict, i18n.ErrBackupHostKeyUnconfirmed, seen.Fingerprint, seen.Type)
	}
	if t.Login == (Login{}) {
		return refuse(CodeConflict, i18n.ErrBackupLogin)
	}
	return nil
}

// unknownLocation returns a selected location that does not exist.
func (s *Service) unknownLocation(ctx context.Context, c Contents) (uuid.UUID, error) {
	locations, err := s.o.Store.ListLocations(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	for _, id := range c.LocationIDs {
		if !slices.ContainsFunc(locations, func(l storage.Location) bool { return l.ID == id }) {
			return id, nil
		}
	}
	return uuid.Nil, nil
}

// keys creates or re-wraps the key pair as the change asks for.
func (s *Service) keys(b *storage.Backup, settings Settings, change Change) (string, error) {
	if !settings.Encrypted {
		return "", nil
	}
	short := func() error { return refuse(CodeInvalid, i18n.ErrBackupPassphrase, MinPassphrase) }
	if b.PublicKey == "" || change.NewKey {
		if len(change.Passphrase) < MinPassphrase {
			return "", short()
		}
		identity, err := age.GenerateX25519Identity()
		if err != nil {
			return "", err
		}
		if b.WrappedKey, err = wrap(identity, change.Passphrase, s.o.WorkFactor); err != nil {
			return "", err
		}
		b.PublicKey = identity.Recipient().String()
		b.KeyID = keyID(b.PublicKey)
		return identity.String(), nil
	}
	if change.Passphrase == "" {
		return "", nil
	}
	if len(change.Passphrase) < MinPassphrase {
		return "", short()
	}
	var identity *age.X25519Identity
	var err error
	switch {
	case change.EmergencyKey != "":
		identity, err = emergency(change.EmergencyKey, b.PublicKey)
	case change.OldPassphrase != "":
		identity, err = unwrap(b.WrappedKey, change.OldPassphrase)
	default:
		return "", refuse(CodeInvalid, i18n.ErrBackupOldPassphrase)
	}
	if err != nil {
		return "", err
	}
	b.WrappedKey, err = wrap(identity, change.Passphrase, s.o.WorkFactor)
	return "", err
}

// prepare makes a new target ready: it must be writable, apart from the music
// and belong to this installation.
func (s *Service) prepare(ctx context.Context, b storage.Backup, settings Settings, adopt bool) error {
	if err := s.apart(ctx, settings.Target); err != nil {
		return err
	}
	t, err := s.openTarget(ctx, settings.Target, true)
	if err != nil {
		return s.writeError(err, settings.Target)
	}
	defer t.Close()
	owner, found, err := readMarker(t)
	if err != nil {
		return targetError(err)
	}
	if found && owner != b.InstallationID && !adopt {
		return refuse(CodeConflict, i18n.ErrBackupForeign)
	}
	data, err := json.Marshal(marker{Format: formatVersion, Installation: b.InstallationID})
	if err != nil {
		return err
	}
	if _, err := put(ctx, t, "", func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	}, func() string { return markerName }); err != nil {
		return s.writeError(err, settings.Target)
	}
	if settings.Encrypted {
		if err := writeKey(ctx, t, b.KeyID, b.WrappedKey); err != nil {
			return s.writeError(err, settings.Target)
		}
	}
	return nil
}

func (s *Service) writeError(err error, t Target) error {
	if t.Type == TargetFolder && errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS) {
		return refuse(CodeUnavailable, i18n.ErrBackupNotWritable, os.Getuid(), path.Join(s.o.Dir, t.Path))
	}
	return targetError(err)
}

// apart refuses a target that lies in a storage location or an import folder,
// or holds one. Directories are compared as files, so it also works for one
// disk mounted in two places.
func (s *Service) apart(ctx context.Context, target Target) error {
	if target.Type != TargetFolder {
		return nil
	}
	locations, err := s.o.Store.ListLocations(ctx)
	if err != nil {
		return err
	}
	folders, err := s.o.Store.ListImportFolders(ctx)
	if err != nil {
		return err
	}
	others := map[string]string{}
	for _, l := range locations {
		others[l.Path] = l.Name
	}
	for _, f := range folders {
		others[f.Path] = f.Name
	}
	// chain are a directory and those above it, up to its root.
	chain := func(root, sub string) []fs.FileInfo {
		var infos []fs.FileInfo
		for {
			if info, err := os.Stat(filepath.Join(root, sub)); err == nil {
				infos = append(infos, info)
			}
			if sub == "." || sub == "" || sub == "/" {
				return infos
			}
			sub = path.Dir(sub)
		}
	}
	within := func(info fs.FileInfo, list []fs.FileInfo) bool {
		for _, other := range list {
			if os.SameFile(info, other) {
				return true
			}
		}
		return false
	}
	// The target itself may not exist yet; then its closest parent counts.
	dir := target.Path
	for dir != "" && dir != "." {
		if _, err := os.Stat(filepath.Join(s.o.Dir, dir)); err == nil {
			break
		}
		dir = path.Dir(dir)
	}
	above := chain(s.o.Dir, dir)
	for sub, name := range others {
		other, err := os.Stat(filepath.Join(s.o.MediaDir, sub))
		if err != nil {
			continue
		}
		own, err := os.Stat(filepath.Join(s.o.Dir, target.Path))
		inside := within(other, above)
		holds := err == nil && within(own, chain(s.o.MediaDir, strings.Trim(sub, "/")))
		if inside || holds {
			return refuse(CodeConflict, i18n.ErrBackupOverlap, name)
		}
	}
	return nil
}

// bounded runs work on a target and gives up after a while, so a request never
// waits for a share that hangs.
func bounded[T any](ctx context.Context, work func(ctx context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, targetTimeout)
	defer cancel()
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		value, err := work(ctx)
		done <- result{value, err}
	}()
	select {
	case r := <-done:
		return r.value, r.err
	case <-ctx.Done():
		var zero T
		return zero, refuse(CodeUnavailable, i18n.ErrBackupTarget, ctx.Err().Error())
	}
}

// TestResult says what was found at a target.
type TestResult struct {
	// Owner is "this" installation, "other", "none", or "unconfirmed" if the
	// host key has to be confirmed first.
	Owner string
	// HostKey is what an SFTP server presented, if it is not confirmed yet.
	HostKey HostKey
}

// Test reports whether a target can be written; nil tests the configured one.
// It answers as Configure would for that target, but leaves nothing behind.
func (s *Service) Test(ctx context.Context, target *Target) (TestResult, error) {
	var none TestResult
	b, found, err := s.o.Store.GetBackup(ctx)
	if err != nil {
		return none, err
	}
	old := Defaults()
	if found {
		if old, err = decodeSettings(b); err != nil {
			return none, err
		}
	}
	if target == nil {
		if !found {
			return none, refuse(CodeConflict, i18n.ErrBackupNotConfigured)
		}
		target = &old.Target
	} else {
		settings := Defaults()
		settings.Target = *target
		if err := settings.check(); err != nil {
			return none, err
		}
		target = &settings.Target
		inherit(target, old.Target)
	}
	return bounded(ctx, func(ctx context.Context) (TestResult, error) {
		// Without a confirmed host key nothing is sent to the server.
		if target.Type == TargetSFTP && target.HostKey == "" {
			seen, err := probeHostKey(ctx, *target)
			if err != nil {
				return none, targetError(err)
			}
			return TestResult{Owner: "unconfirmed", HostKey: seen}, nil
		}
		if err := s.apart(ctx, *target); err != nil {
			return none, err
		}
		t, err := s.openTarget(ctx, *target, false)
		if errors.Is(err, fs.ErrNotExist) {
			if target.Type == TargetSFTP {
				if err := probeSFTP(ctx, *target); err != nil {
					return none, s.writeError(err, *target)
				}
				return TestResult{Owner: "none"}, nil
			}
			return TestResult{Owner: "none"}, s.probe(*target)
		}
		if err != nil {
			return none, s.writeError(err, *target)
		}
		defer t.Close()
		id, marked, err := readMarker(t)
		if err != nil {
			return none, targetError(err)
		}
		result := TestResult{Owner: "other"}
		switch {
		case !marked:
			result.Owner = "none"
		case found && id == b.InstallationID:
			result.Owner = "this"
		}
		written, err := put(ctx, t, "", func(w io.Writer) error {
			_, err := w.Write([]byte("test"))
			return err
		}, func() string { return ".test" })
		if err != nil {
			return none, s.writeError(err, *target)
		}
		return result, t.remove(written.Name)
	})
}

// probe writes into the closest existing directory of a target that is not
// made yet.
func (s *Service) probe(target Target) error {
	dir := path.Join(target.Path, baseDir)
	for dir != "." {
		dir = path.Dir(dir)
		if _, err := os.Stat(filepath.Join(s.o.Dir, dir)); err == nil {
			break
		}
	}
	root, err := os.OpenRoot(filepath.Join(s.o.Dir, dir))
	if err != nil {
		return s.writeError(err, target)
	}
	defer root.Close()
	name := partPrefix + uuid.NewString()
	if err := root.WriteFile(name, []byte("test"), 0o600); err != nil {
		return s.writeError(err, target)
	}
	return root.Remove(name)
}

// Snapshot is a complete backup on the target.
type Snapshot struct {
	Name      string
	CreatedAt time.Time
	Encrypted bool
	KeyID     string
	// Files is the number of audio files it holds.
	Files int
	// Damaged says that its list of files cannot be read.
	Damaged bool
}

// Snapshots lists what is on the configured target, the newest first.
func (s *Service) Snapshots(ctx context.Context) ([]Snapshot, error) {
	b, found, err := s.o.Store.GetBackup(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, refuse(CodeConflict, i18n.ErrBackupNotConfigured)
	}
	settings, err := decodeSettings(b)
	if err != nil {
		return nil, err
	}
	return bounded(ctx, func(ctx context.Context) ([]Snapshot, error) {
		t, err := s.openTarget(ctx, settings.Target, false)
		if err != nil {
			return nil, targetError(err)
		}
		defer t.Close()
		result, err := describe(t)
		return result, targetError(err)
	})
}

// describe lists the snapshots of a target.
func describe(t files) ([]Snapshot, error) {
	names, err := snapshots(t)
	if err != nil {
		return nil, err
	}
	result := []Snapshot{}
	for _, name := range names {
		snapshot := Snapshot{Name: name}
		snapshot.CreatedAt, _ = time.Parse(timeFormat, name[:min(len(name), len(timeFormat))])
		// The manifest says what restore will find; the list is not protected.
		manifest, _, err := manifestOf(t, path.Join(snapshotsDir, name))
		if err != nil {
			return nil, err
		}
		snapshot.Encrypted = strings.HasSuffix(manifest, sealedSuffix)
		l, err := listOf(t, name)
		switch {
		case errors.Is(err, errList):
			snapshot.Damaged = true
		case err != nil:
			return nil, err
		default:
			snapshot.Files, snapshot.KeyID = len(l.objects), l.key
		}
		result = append(result, snapshot)
	}
	return result, nil
}
