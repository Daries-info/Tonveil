package api

import (
	"strings"
	"testing"
	"time"

	"github.com/Daries-info/Tonveil/pkg/backup/sftptest"
)

func TestBackupAPI(t *testing.T) {
	media, cache, target := t.TempDir(), t.TempDir(), t.TempDir()
	s := startServer(t, func(o *Options) {
		o.Config.MediaDir, o.Config.CacheDir, o.Config.BackupDir = media, cache, target
	})
	t.Cleanup(s.srv.backup.Close)
	admin := s.admin()
	const passphrase = "a long passphrase"

	if r := s.must(200, "GET", "/backup", admin, nil); r.body["configured"] != false || r.body["encrypted"] != true {
		t.Errorf("before: %s", r.raw)
	}
	s.must(409, "POST", "/backup/run", admin, nil)
	s.must(400, "PUT", "/backup", admin, map[string]any{})
	r := s.must(200, "PUT", "/backup", admin, map[string]any{"passphrase": passphrase, "keep": 3})
	emergency := r.str("emergency_key")
	if !strings.HasPrefix(emergency, "AGE-SECRET-KEY-1") || r.body["configured"] != true || r.str("key_id") == "" {
		t.Fatalf("configured: %s", r.raw)
	}

	// What is not sent stays; a list that is sent replaces the old one.
	r = s.must(200, "PUT", "/backup", admin, map[string]any{"contents": map[string]any{"statistics": false}})
	contents, _ := r.body["contents"].(map[string]any)
	if types, _ := contents["media_types"].([]any); len(types) != 4 || contents["statistics"] != false ||
		contents["play_log"] != true || r.num("keep") != 3 || r.body["emergency_key"] != nil {
		t.Errorf("after a partial change: %s", r.raw)
	}
	r = s.must(200, "PUT", "/backup", admin, map[string]any{"contents": map[string]any{"media_types": []string{"jingle"}},
		"schedule": map[string]any{"frequency": "weekly", "time": "04:30", "weekday": 7, "timezone": "Europe/Berlin"}})
	contents, _ = r.body["contents"].(map[string]any)
	if types, _ := contents["media_types"].([]any); len(types) != 1 || r.str("next_run_at") == "" {
		t.Errorf("lists and schedule: %s", r.raw)
	}
	s.must(400, "PUT", "/backup", admin, map[string]any{"schedule": map[string]any{"timezone": "Nowhere/City"}})
	s.must(400, "PUT", "/backup", admin, map[string]any{"target": map[string]any{"type": "folder", "path": "../out"}})

	if r = s.must(200, "POST", "/backup/target/test", admin, map[string]any{}); r.str("owner") != "this" {
		t.Errorf("test: %s", r.raw)
	}
	s.must(202, "POST", "/backup/run", admin, nil)
	for range 200 {
		r = s.must(200, "GET", "/backup", admin, nil)
		if r.body["running"] == false {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if r.str("last_status") != "ok" || r.str("last_snapshot") == "" || r.str("last_finished_at") == "" {
		t.Errorf("after the run: %s", r.raw)
	}
	snapshots := s.must(200, "GET", "/backup/snapshots", admin, nil).items()
	if len(snapshots) != 1 || snapshots[0]["name"] != r.str("last_snapshot") || snapshots[0]["encrypted"] != true {
		t.Errorf("snapshots: %v", snapshots)
	}

	answers := s.must(200, "GET", "/backup", admin, nil).raw + s.must(200, "GET", "/audit", admin, nil).raw
	for _, secret := range []string{passphrase, emergency, "AGE-SECRET-KEY"} {
		if strings.Contains(answers, secret) {
			t.Errorf("a secret is readable: %.20s...", secret)
		}
	}
	if !strings.Contains(answers, "backup.update") || !strings.Contains(answers, "backup.run") {
		t.Error("not in the audit log")
	}
}

func TestBackupAPIWithSFTP(t *testing.T) {
	server := sftptest.New(t)
	media, cache, folder := t.TempDir(), t.TempDir(), t.TempDir()
	s := startServer(t, func(o *Options) {
		o.Config.MediaDir, o.Config.CacheDir, o.Config.BackupDir = media, cache, folder
	})
	t.Cleanup(s.srv.backup.Close)
	admin := s.admin()
	target := map[string]any{"type": "sftp", "path": "backups", "host": "127.0.0.1", "port": server.Port,
		"user": sftptest.User, "password": sftptest.Password}
	change := func() map[string]any {
		return map[string]any{"target": target, "passphrase": "a long passphrase"}
	}

	r := s.must(200, "POST", "/backup/target/test", admin, map[string]any{"target": target})
	if r.str("owner") != "unconfirmed" || r.str("host_key") != server.Fingerprint || r.str("host_key_type") != "ssh-ed25519" {
		t.Fatalf("unconfirmed: %s", r.raw)
	}
	if r = s.must(409, "PUT", "/backup", admin, change()); !strings.Contains(r.raw, server.Fingerprint) {
		t.Errorf("without a host key: %s", r.raw)
	}
	target["host_key"] = server.Fingerprint
	if r = s.must(200, "POST", "/backup/target/test", admin, map[string]any{"target": target}); r.str("owner") != "none" {
		t.Errorf("test: %s", r.raw)
	}
	r = s.must(200, "PUT", "/backup", admin, change())
	answers := r.raw
	stored, _ := r.body["target"].(map[string]any)
	if r.str("login") != "password" || stored["password"] != nil || stored["host"] != "127.0.0.1" {
		t.Errorf("stored: %s", r.raw)
	}
	// The same server again: neither host key nor password needed.
	delete(target, "password")
	delete(target, "host_key")
	r = s.must(200, "PUT", "/backup", admin, map[string]any{"target": target})
	if r.str("login") != "password" {
		t.Errorf("kept: %s", r.raw)
	}
	// A key replaces the password.
	target["private_key"] = server.PrivateKey
	r = s.must(200, "PUT", "/backup", admin, map[string]any{"target": target})
	if r.str("login") != "key" {
		t.Errorf("key: %s", r.raw)
	}
	s.must(202, "POST", "/backup/run", admin, nil)
	for range 200 {
		r = s.must(200, "GET", "/backup", admin, nil)
		if r.body["running"] == false {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if r.str("last_status") != "ok" {
		t.Errorf("after the run: %s", r.raw)
	}

	audit := s.must(200, "GET", "/audit", admin, nil).raw
	answers += r.raw + audit
	for _, secret := range []string{sftptest.Password, "PRIVATE KEY", strings.Split(server.PrivateKey, "\n")[1]} {
		if strings.Contains(answers, secret) {
			t.Errorf("a secret is readable: %.12s...", secret)
		}
	}
	if !strings.Contains(audit, `"login":"changed"`) {
		t.Error("the change of the login is not in the audit log")
	}
}
