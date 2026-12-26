// Package backup copies the database and the audio files to a second place and
// brings them back.
package backup

import (
	"net"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// Kinds of targets.
const (
	TargetFolder = "folder"
	TargetSFTP   = "sftp"
)

const defaultSSHPort = 22

// How often the schedule runs.
const (
	Off    = "off"
	Daily  = "daily"
	Weekly = "weekly"
)

const (
	// DefaultKeep is the number of snapshots kept unless set otherwise.
	DefaultKeep = 7
	maxKeep     = 365
	// MinPassphrase is the shortest passphrase accepted.
	MinPassphrase = 10
)

// Settings is what the backup writes where and when.
type Settings struct {
	Target   Target   `json:"target"`
	Contents Contents `json:"contents"`
	// Encrypted says whether new snapshots are encrypted.
	Encrypted bool     `json:"encrypted"`
	Schedule  Schedule `json:"schedule"`
	// Keep is the number of snapshots that stay on the target.
	Keep int `json:"keep"`
}

// Target is the place backups go to.
type Target struct {
	Type string `json:"type"`
	// Path is below the backup directory for a folder. On an SFTP server it
	// is absolute, or below the directory the login starts in.
	Path string `json:"path"`
	// The rest is for SFTP.
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`
	User string `json:"user,omitempty"`
	// HostKey is the confirmed fingerprint of the server.
	HostKey string `json:"host_key,omitempty"`
	// Login is not part of the settings: it is stored apart, never shown,
	// never logged and never part of a backup.
	Login Login `json:"-"`
}

// Login is how to get into an SFTP server: a password or a private key.
type Login struct{ Password, PrivateKey string }

// String keeps the secrets out of anything printed.
func (Login) String() string { return "[secret]" }

// Kind names what is there, without saying it.
func (l Login) Kind() string {
	switch {
	case l.PrivateKey != "":
		return "key"
	case l.Password != "":
		return "password"
	}
	return ""
}

// sameServer reports whether both name the same account on the same server.
func (t Target) sameServer(o Target) bool {
	return t.Type == TargetSFTP && o.Type == TargetSFTP && t.Host == o.Host && t.Port == o.Port && t.User == o.User
}

// Contents says what goes into a backup besides the database itself.
type Contents struct {
	// MediaTypes are the types of titles whose audio files are copied.
	MediaTypes []string `json:"media_types"`
	// LocationIDs restricts the audio files to some locations; none means all.
	LocationIDs []uuid.UUID `json:"location_ids"`
	Statistics  bool        `json:"statistics"`
	PlayLog     bool        `json:"play_log"`
	AuditLog    bool        `json:"audit_log"`
}

// Schedule is when a backup starts by itself.
type Schedule struct {
	Frequency string `json:"frequency"`
	// Time is HH:MM.
	Time string `json:"time"`
	// Weekday of a weekly backup, 1 = Monday.
	Weekday  int    `json:"weekday"`
	Timezone string `json:"timezone"`
}

// Defaults are the settings before anything is chosen.
func Defaults() Settings {
	return Settings{
		Target: Target{Type: TargetFolder},
		Contents: Contents{
			MediaTypes:  []string{storage.TypeMusic, storage.TypeJingle, storage.TypeAd, storage.TypeOther},
			LocationIDs: []uuid.UUID{},
			Statistics:  true, PlayLog: true, AuditLog: true,
		},
		Encrypted: true,
		Schedule:  Schedule{Frequency: Off, Time: "03:00", Weekday: 1, Timezone: "UTC"},
		Keep:      DefaultKeep,
	}
}

// selects reports whether the audio file of a title belongs into the backup.
func (c Contents) selects(m storage.BackupMedia) bool {
	return slices.Contains(c.MediaTypes, m.Type) &&
		(len(c.LocationIDs) == 0 || slices.Contains(c.LocationIDs, m.LocationID))
}

// excluded are the tables whose rows stay out of the dump.
func (c Contents) excluded() []string {
	var tables []string
	if !c.Statistics {
		tables = append(tables, "listener_sessions", "listener_hours", "listener_peaks", "listener_days",
			"listener_months", "listener_batches", "stats_state")
	}
	if !c.PlayLog {
		tables = append(tables, "play_log")
	}
	if !c.AuditLog {
		tables = append(tables, "audit_log")
	}
	return tables
}

func invalid(what string) error { return refuse(CodeInvalid, i18n.ErrBackupSettings, what) }

// check normalises the settings and rejects what cannot work.
func (s *Settings) check() error {
	if err := s.Target.check(); err != nil {
		return err
	}
	if s.Keep < 1 || s.Keep > maxKeep {
		return invalid("keep")
	}
	if s.Contents.MediaTypes == nil {
		s.Contents.MediaTypes = []string{}
	}
	if s.Contents.LocationIDs == nil {
		s.Contents.LocationIDs = []uuid.UUID{}
	}
	for _, kind := range s.Contents.MediaTypes {
		if !slices.Contains(Defaults().Contents.MediaTypes, kind) {
			return invalid("contents.media_types")
		}
	}
	w := s.Schedule
	if w.Frequency != Off && w.Frequency != Daily && w.Frequency != Weekly {
		return invalid("schedule.frequency")
	}
	if _, err := time.Parse("15:04", w.Time); err != nil {
		return invalid("schedule.time")
	}
	if w.Weekday < 1 || w.Weekday > 7 {
		return invalid("schedule.weekday")
	}
	if _, err := time.LoadLocation(w.Timezone); err != nil || w.Timezone == "" {
		return invalid("schedule.timezone")
	}
	return nil
}

var fingerprint = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)

var hostName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]*[A-Za-z0-9])?$`)

// check normalises a target. Whether an SFTP target has a confirmed host key
// and a login is for the caller to see.
func (t *Target) check() error {
	switch t.Type {
	case TargetFolder:
		*t = Target{Type: TargetFolder, Path: t.Path}
		clean, err := cleanPath(t.Path)
		t.Path = clean
		return err
	case TargetSFTP:
	default:
		return invalid("target.type")
	}
	t.Host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(t.Host), "["), "]")
	if !hostName.MatchString(t.Host) && net.ParseIP(t.Host) == nil {
		return invalid("target.host")
	}
	if t.Port == 0 {
		t.Port = defaultSSHPort
	}
	if t.Port < 1 || t.Port > 65535 {
		return invalid("target.port")
	}
	if t.User = strings.TrimSpace(t.User); t.User == "" || strings.ContainsRune(t.User, 0) {
		return invalid("target.user")
	}
	if t.HostKey = strings.TrimSpace(t.HostKey); t.HostKey != "" && !fingerprint.MatchString(t.HostKey) {
		return invalid("target.host_key")
	}
	if t.Login.Password != "" && t.Login.PrivateKey != "" {
		return invalid("target.password")
	}
	if t.Login.PrivateKey != "" {
		if _, err := ssh.ParsePrivateKey([]byte(t.Login.PrivateKey)); err != nil {
			return invalid("target.private_key")
		}
	}
	p := strings.TrimSpace(t.Path)
	absolute := strings.HasPrefix(p, "/")
	clean, err := cleanPath(p)
	if err != nil {
		return err
	}
	if absolute {
		clean = "/" + clean
	}
	t.Path = clean
	return nil
}

// cleanPath accepts a relative path without tricks; empty is the directory itself.
func cleanPath(p string) (string, error) {
	p = strings.Trim(strings.TrimSpace(p), "/")
	if p == "" {
		return "", nil
	}
	clean := path.Clean(p)
	if clean != p || clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsAny(clean, "\\\x00") {
		return "", refuse(CodeInvalid, i18n.ErrBackupPath)
	}
	if clean == "." {
		return "", nil
	}
	return clean, nil
}

// slot returns the planned time on the day of t, shifted by days.
func (w Schedule) slot(t time.Time, days int) (time.Time, bool) {
	at, err := time.Parse("15:04", w.Time)
	if err != nil {
		return time.Time{}, false
	}
	y, m, d := t.Date()
	planned := time.Date(y, m, d+days, at.Hour(), at.Minute(), 0, 0, t.Location())
	if w.Frequency == Weekly && int(planned.Weekday()+6)%7+1 != w.Weekday {
		return planned, false
	}
	return planned, true
}

// last is the latest planned time that is not after now.
func (w Schedule) last(now time.Time) (time.Time, bool) { return w.find(now, -1) }

// next is the first planned time after now.
func (w Schedule) next(now time.Time) (time.Time, bool) { return w.find(now, 1) }

func (w Schedule) find(now time.Time, step int) (time.Time, bool) {
	zone, err := time.LoadLocation(w.Timezone)
	if err != nil || w.Frequency == Off {
		return time.Time{}, false
	}
	local := now.In(zone)
	for i := 0; i <= 8; i++ {
		planned, ok := w.slot(local, i*step)
		if ok && planned.After(now) == (step > 0) {
			return planned, true
		}
	}
	return time.Time{}, false
}
