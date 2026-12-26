package backup

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/Daries-info/Tonveil/pkg/backup/sftptest"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const sftpPassword = sftptest.Password

// target is the server with a confirmed host key and the password.
func targetOn(s *sftptest.Server, path string) Target {
	return Target{Type: TargetSFTP, Path: path, Host: "127.0.0.1", Port: s.Port, User: sftptest.User,
		HostKey: s.Fingerprint, Login: Login{Password: sftpPassword}}
}

func addressOf(s *sftptest.Server, path string) string {
	return "sftp://backup@127.0.0.1:" + strconv.Itoa(s.Port) + path
}

// onServer is a file of the backup on the server.
func onServer(s *sftptest.Server, name string) string {
	return filepath.Join(s.Dir, "backups", baseDir, name)
}

func TestSFTPBackupAndRestore(t *testing.T) {
	server := sftptest.New(t)
	f := newFixture(t)
	ctx := t.Context()
	// Larger than one piece of a transfer.
	big := strings.Repeat("0123456789abcdef", 1<<18)
	a := f.title("a", big, storage.TypeMusic)
	f.title("b", "content b", storage.TypeMusic)
	f.settings.Target = targetOn(server, "backups")
	f.settings.Keep = 2
	f.must()
	if info, err := os.Stat(onServer(server, "")); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("base directory: %v %v", info, err)
	}
	f.run()
	name, warnings := f.run()
	if len(warnings) != 0 {
		t.Error(warnings)
	}
	objects, err := filepath.Glob(onServer(server, "media/*/*"))
	if err != nil || len(objects) != 2 {
		t.Fatalf("objects: %v %v", objects, err)
	}
	// Retention works on the server too.
	f.run()
	snapshots, err := f.service.Snapshots(ctx)
	if err != nil || len(snapshots) != 2 || snapshots[1].Name != name || snapshots[0].Files != 2 {
		t.Fatalf("snapshots: %+v %v", snapshots, err)
	}

	if err := os.Remove(f.path(a)); err != nil {
		t.Fatal(err)
	}
	f.store.Close()
	var asked HostKey
	options := func(change ...func(*RestoreOptions)) (RestoreOptions, *bytes.Buffer) {
		o, out := f.options(func(o *RestoreOptions) {
			o.Path, o.Force = addressOf(server, "/~/backups"), true
			o.Password = func(string) (string, error) { return sftpPassword, nil }
			o.ConfirmHostKey = func(_ string, key HostKey) bool { asked = key; return true }
		})
		for _, fn := range change {
			fn(&o)
		}
		return o, out
	}
	// A host key nobody confirms, or another one, ends it before the login.
	before := server.Logins.Load()
	o, _ := options(func(o *RestoreOptions) { o.ConfirmHostKey = nil })
	refused(t, List(ctx, o), CodeConflict)
	o, _ = options(func(o *RestoreOptions) { o.HostKey = "SHA256:" + strings.Repeat("A", 43) })
	refused(t, List(ctx, o), CodeConflict)
	if server.Logins.Load() != before {
		t.Error("logged in to a server that was not confirmed")
	}
	o, out := options()
	if err := List(ctx, o); err != nil || asked.Fingerprint != server.Fingerprint {
		t.Fatal(err, asked, out.String())
	}
	o, out = options(func(o *RestoreOptions) {
		o.HostKey, o.Password, o.PrivateKey = server.Fingerprint, nil, server.PrivateKey
	})
	if err := Verify(ctx, o); err != nil {
		t.Fatal(err, out.String())
	}
	o, out = options()
	if err := Restore(ctx, o); err != nil {
		t.Fatal(err, out.String())
	}
	dropLater(t, f.cfg, out.String())
	if data, err := os.ReadFile(f.path(a)); err != nil || string(data) != big {
		t.Error("the file is not back:", len(data), err)
	}
	store, err := storage.Open(ctx, f.cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	// The login is in no backup, so it has to be given again.
	b, found, err := store.GetBackup(ctx)
	if err != nil || !found || b.TargetPassword != "" || b.TargetKey != "" {
		t.Fatal("after restore:", found, err, b.TargetPassword != "")
	}
	f.store, f.service.o.Store = store, store
	state, err := f.service.State(ctx)
	if err != nil || state.Login != "" || state.Settings.Target.Host != "127.0.0.1" {
		t.Fatalf("state: %+v %v", state, err)
	}
	f.settings = state.Settings
	refused(t, f.configure(func(c *Change) { c.Adopt = true }), CodeConflict)
	f.settings.Target.Login.Password = sftpPassword
	f.must(func(c *Change) { c.Adopt = true })
	f.run()
}

func TestSFTPHostKeyAndLogin(t *testing.T) {
	server := sftptest.New(t)
	f := newFixture(t)
	ctx := t.Context()

	// Unconfirmed: the key is shown, nothing is sent.
	target := targetOn(server, "backups")
	target.HostKey = ""
	result, err := f.service.Test(ctx, &target)
	if err != nil || result.Owner != "unconfirmed" || result.HostKey.Fingerprint != server.Fingerprint ||
		result.HostKey.Type != ssh.KeyAlgoED25519 {
		t.Fatalf("test: %+v %v", result, err)
	}
	f.settings.Target = target
	err = f.configure()
	refused(t, err, CodeConflict)
	var said *Error
	if !errors.As(err, &said) || !strings.Contains(i18n.EN.T(said.Key, said.Args...), server.Fingerprint) {
		t.Error("the fingerprint is not named:", err)
	}
	f.settings.Target.HostKey = "SHA256:" + strings.Repeat("A", 43)
	refused(t, f.configure(), CodeConflict)
	if n := server.Logins.Load(); n != 0 {
		t.Errorf("%d logins before the host key was confirmed", n)
	}

	f.settings.Target = targetOn(server, "backups")
	f.settings.Target.Login.Password = "wrong"
	refused(t, f.configure(), CodeUnavailable)

	// A test leaves nothing behind.
	target = targetOn(server, "deeper/down")
	if result, err := f.service.Test(ctx, &target); err != nil || result.Owner != "none" {
		t.Fatalf("test: %+v %v", result, err)
	}
	if left, _ := os.ReadDir(server.Dir); len(left) != 0 {
		t.Error("left behind:", left)
	}

	f.settings.Target = targetOn(server, "backups")
	f.must()
	if result, err := f.service.Test(ctx, nil); err != nil || result.Owner != "this" {
		t.Fatalf("test: %+v %v", result, err)
	}
	stored := func() storage.Backup {
		t.Helper()
		b, _, err := f.store.GetBackup(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b.Settings), sftpPassword) || strings.Contains(string(b.Settings), "PRIVATE KEY") {
			t.Error("a secret is part of the settings")
		}
		return b
	}
	if stored().TargetPassword != sftpPassword {
		t.Error("the login is not stored")
	}

	// For the same server, the host key and the login may be left out.
	f.settings.Target.HostKey, f.settings.Target.Login = "", Login{}
	f.settings.Target.Path = "elsewhere"
	f.must()
	if stored().TargetPassword != sftpPassword {
		t.Error("the login got lost")
	}
	// Not for another account, nor for another host key.
	f.settings.Target.HostKey = server.Fingerprint
	f.settings.Target.User = "someone"
	refused(t, f.configure(), CodeConflict)
	f.settings.Target.User = "backup"
	f.settings.Target.HostKey = "SHA256:" + strings.Repeat("A", 43)
	refused(t, f.configure(), CodeConflict)

	// A key replaces the password, and a folder needs no login.
	f.settings.Target = targetOn(server, "backups")
	f.settings.Target.Login = Login{PrivateKey: server.PrivateKey}
	f.must()
	if b := stored(); b.TargetPassword != "" || b.TargetKey != server.PrivateKey {
		t.Error("the key did not replace the password")
	}
	f.run()
	f.settings.Target = Target{Type: TargetFolder}
	f.must()
	if b := stored(); b.TargetPassword != "" || b.TargetKey != "" {
		t.Error("the login stayed")
	}

	f.settings.Target = targetOn(server, "backups")
	f.settings.Target.Login = Login{PrivateKey: "no key"}
	refused(t, f.configure(), CodeInvalid)
	f.settings.Target.Login = Login{Password: sftpPassword, PrivateKey: server.PrivateKey}
	refused(t, f.configure(), CodeInvalid)
}

// A listing that breaks off must not pass for a shorter directory.
func TestSFTPConnectionLost(t *testing.T) {
	server := sftptest.New(t)
	remote, err := openSFTP(t.Context(), targetOn(server, "backups"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	if _, err := put(t.Context(), remote, "snapshots", func(w io.Writer) error {
		_, err := w.Write([]byte("content"))
		return err
	}, func() string { return "file" }); err != nil {
		t.Fatal(err)
	}
	if found, err := remote.list("snapshots"); err != nil || len(found) != 1 || found[0].size != 7 {
		t.Fatal(found, err)
	}
	if found, err := remote.list("nothing"); err != nil || len(found) != 0 {
		t.Fatal("a missing directory:", found, err)
	}
	server.Drop()
	if found, err := remote.list("snapshots"); err == nil {
		t.Error("listed after the connection was cut:", found)
	}
}

// Not every server can rename over a file.
func TestSFTPWithoutPosixRename(t *testing.T) {
	if err := sftp.SetSFTPExtensions("hardlink@openssh.com"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sftp.SetSFTPExtensions("hardlink@openssh.com", "posix-rename@openssh.com",
			"statvfs@openssh.com"); err != nil {
			t.Error(err)
		}
	})
	server := sftptest.New(t)
	f := newFixture(t)
	f.title("a", "content a", storage.TypeMusic)
	f.settings.Target = targetOn(server, "backups")
	f.must()
	f.run()
	// The marker and the key are written over.
	f.must(func(c *Change) { c.Adopt = true })
	if _, warnings := f.run(); len(warnings) != 0 {
		t.Error(warnings)
	}
}

func TestSFTPAddress(t *testing.T) {
	for address, want := range map[string]Target{
		"sftp://u@nas":                {Host: "nas", Port: 22, User: "u", Path: ""},
		"sftp://u@nas/srv/backup/":    {Host: "nas", Port: 22, User: "u", Path: "/srv/backup"},
		"sftp://u@nas:2222/~/backup":  {Host: "nas", Port: 2222, User: "u", Path: "backup"},
		"sftp://u@[2001:db8::1]:23/~": {Host: "2001:db8::1", Port: 23, User: "u", Path: ""},
	} {
		want.Type = TargetSFTP
		if got, err := parseSFTP(address); err != nil || got != want {
			t.Errorf("%s: %+v %v", address, got, err)
		}
	}
	for _, address := range []string{"sftp://nas/x", "sftp://u:secret@nas", "sftp://u@", "sftp://u@nas/a/../b"} {
		if _, err := parseSFTP(address); err == nil {
			t.Error("accepted:", address)
		}
	}
}
