package api

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
)

type lockedLog struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// An action that was carried out is a success, also if the change log fails.
func TestActionWithoutChangeLog(t *testing.T) {
	log := &lockedLog{}
	media, cache, target := t.TempDir(), t.TempDir(), t.TempDir()
	s := startServer(t, func(o *Options) {
		o.Config.MediaDir, o.Config.CacheDir, o.Config.BackupDir = media, cache, target
		o.Runtime = &scripted{}
		o.Logger = slog.New(slog.NewTextHandler(io.Writer(log), nil))
	})
	t.Cleanup(s.srv.library.Close)
	t.Cleanup(s.srv.backup.Close)
	admin := s.admin()
	path := "/streams/" + s.newStream(admin, "one").str("id")
	if err := os.Mkdir(filepath.Join(media, "one"), 0o750); err != nil {
		t.Fatal(err)
	}
	location := s.must(201, "POST", "/storage-locations", admin,
		map[string]any{"name": "one", "path": "one", "reserve_mb": 0}).str("id")
	s.must(200, "PUT", "/backup", admin, map[string]any{"passphrase": "a long passphrase"})

	db, err := pgx.Connect(t.Context(), s.cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close(context.Background()) }()
	if _, err := db.Exec(t.Context(), "ALTER TABLE audit_log ADD CONSTRAINT refuse CHECK (false) NOT VALID"); err != nil {
		t.Fatal(err)
	}

	for _, action := range []string{"/autodj/skip", "/dj/on-air", "/dj/disconnect"} {
		s.must(204, "POST", path+action, admin, nil)
	}
	for _, action := range []string{"/import-folders/run", "/storage-locations/" + location + "/check", "/backup/run"} {
		s.must(202, "POST", action, admin, nil)
	}

	for _, want := range []string{"autodj.skip", "dj.on_air", "dj.disconnect", "block_seconds", "import_folder.run", "location.check", "backup.run"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("%s is missing in the log: %s", want, log.String())
		}
	}
}
