package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Daries-info/Tonveil/pkg/api"
	"github.com/Daries-info/Tonveil/pkg/backup/sftptest"
	"github.com/Daries-info/Tonveil/pkg/storage/storagetest"
	"github.com/Daries-info/Tonveil/pkg/utils"
)

const envKey = "bootstrap-key-from-the-env-file-0123456789"

// logBuffer collects what the server logs.
type logBuffer struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

type server struct {
	t                        *testing.T
	url, fingerprint, config string
	media                    string
	logs                     *logBuffer
	env                      map[string]string
}

func startServer(t *testing.T) *server {
	t.Helper()
	store, cfg := storagetest.New(t)
	cfg.AdminKey, cfg.APIPort = envKey, 9443
	cfg.MediaDir, cfg.CacheDir, cfg.BackupDir = t.TempDir(), t.TempDir(), t.TempDir()
	s := &server{t: t, media: cfg.MediaDir, logs: &logBuffer{}, env: map[string]string{},
		config: filepath.Join(t.TempDir(), "sub", "cli.json")}
	srv, err := api.New(context.Background(), api.Options{
		Store: store, Config: cfg, Logger: slog.New(slog.NewTextHandler(s.logs, nil)),
		PortFree: func(int) bool { return true }, Revalidate: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, listener) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			t.Error("the server did not stop")
		}
	})
	s.url = "https://" + listener.Addr().String()
	if s.fingerprint, _, err = probe(t.Context(), s.url); err != nil {
		t.Fatal(err)
	}
	return s
}

type result struct {
	code      int
	out, info string
}

// run calls the command line with what is typed on stdin.
func (s *server) run(stdin string, args ...string) result {
	s.t.Helper()
	var out, info bytes.Buffer
	getenv := func(name string) string {
		if name == "TONVEIL_CONFIG" && s.env[name] == "" {
			return s.config
		}
		return s.env[name]
	}
	code := run(s.t.Context(), args, getenv, strings.NewReader(stdin), &out, &info)
	return result{code, out.String(), info.String()}
}

func (s *server) must(stdin string, args ...string) result {
	s.t.Helper()
	r := s.run(stdin, args...)
	if r.code != 0 {
		s.t.Fatalf("tonveil %s: %d\n%s%s", strings.Join(args, " "), r.code, r.out, r.info)
	}
	return r
}

func (s *server) fails(code int, part, stdin string, args ...string) {
	s.t.Helper()
	r := s.run(stdin, args...)
	if r.code != code || !strings.Contains(r.info, part) {
		s.t.Errorf("tonveil %s: %d, want %d with %q\n%s%s", strings.Join(args, " "), r.code, code, part, r.out, r.info)
	}
}

// login logs in with the key from the environment file and makes an admin key.
func (s *server) login() {
	s.t.Helper()
	s.env["TONVEIL_API_KEY"] = envKey
	s.must("", "login", "--url", s.url, "--fingerprint", s.fingerprint)
	delete(s.env, "TONVEIL_API_KEY")
}

func (s *server) stored() stored {
	s.t.Helper()
	info, err := os.Stat(s.config)
	if err != nil {
		s.t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		s.t.Errorf("the login is readable with mode %v", info.Mode())
	}
	var out stored
	data, err := os.ReadFile(s.config)
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	if err != nil {
		s.t.Fatal(err)
	}
	return out
}

func TestSetup(t *testing.T) {
	s := startServer(t)
	if err := os.Mkdir(filepath.Join(s.media, "music"), 0o755); err != nil {
		t.Fatal(err)
	}
	const password = "a dj password"
	// The address, yes to the certificate, the key, then location, stream, DJ.
	r := s.must(s.url+"\ny\n"+envKey+"\n\n\nmoderator\n"+password+"\n", "setup")
	login := s.stored()
	if login.Key == envKey || !strings.HasPrefix(login.Key, "tv") && len(login.Key) < 20 || login.Fingerprint != s.fingerprint {
		t.Fatalf("stored: %+v\n%s", login, r.info)
	}
	// The new key is said once, to be noted.
	if !strings.Contains(r.info, login.Key) || strings.Contains(r.info+r.out, password) ||
		strings.Contains(r.info+r.out, envKey) {
		t.Errorf("output:\n%s%s", r.info, r.out)
	}
	for _, check := range [][]string{{"locations", "list"}, {"streams", "list"}, {"djs", "list"}} {
		if got := s.must("", check...); strings.Count(got.out, "\n") != 2 {
			t.Errorf("%v:\n%s%s", check, got.out, r.info)
		}
	}
	if got := s.must("", "streams", "djs", "My Radio"); !strings.Contains(got.out, "moderator") {
		t.Errorf("the DJ may not use the stream:\n%s", got.out)
	}
	// The key from the environment file is done.
	s.env["TONVEIL_API_KEY"] = envKey
	s.fails(1, "reset-admin", "", "status")
	delete(s.env, "TONVEIL_API_KEY")
	// Again, with everything there.
	r = s.must("", "setup")
	if !strings.Contains(r.info, "Already there: My Radio") || strings.Contains(r.info, "An admin key was made") {
		t.Errorf("second setup:\n%s", r.info)
	}
	status := s.must("", "status")
	if !strings.Contains(status.out, "My Radio") || !strings.Contains(status.out, "Backup: not configured") {
		t.Errorf("status:\n%s", status.out)
	}
}

func TestSetupNeedsAPlaceForTheLogin(t *testing.T) {
	s := startServer(t)
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s.env["TONVEIL_API_KEY"] = envKey
	s.fails(1, "not a directory", "", "setup", "--url", s.url, "--fingerprint", s.fingerprint,
		"--config", filepath.Join(blocked, "cli.json"))
	// No admin key was made, so the key from the environment file still works.
	s.must("", "status", "--url", s.url, "--fingerprint", s.fingerprint)
}

func TestKeyOnlyGoesToItsServer(t *testing.T) {
	s := startServer(t)
	s.login()

	// A wrong fingerprint ends it before anything is asked of the server.
	before := strings.Count(s.logs.String(), "route=")
	s.fails(1, "not the expected one", "", "status", "--fingerprint", strings.Repeat("0", 64))
	s.fails(1, "not the expected one", "", "login", "--url", s.url, "--fingerprint", strings.Repeat("0", 64))
	if after := strings.Count(s.logs.String(), "route="); after != before {
		t.Errorf("%d requests reached the server", after-before)
	}

	// Another server gets nothing of the stored login.
	var requests atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer other.Close()
	s.env["TONVEIL_URL"] = other.URL
	s.fails(1, "No API key", "", "status")
	s.fails(1, "certificate", "n\n", "login")
	delete(s.env, "TONVEIL_URL")
	s.fails(1, "No API key", "", "streams", "list", "--url", other.URL)
	if requests.Load() != 0 {
		t.Error("the other server was asked")
	}
	s.fails(1, "https://", "", "status", "--url", "http://127.0.0.1:1")

	s.must("", "logout")
	s.fails(1, "No server", "", "status")
}

func TestCommands(t *testing.T) {
	s := startServer(t)
	s.login()

	s.must("", "streams", "create", "One", "description=The first", "listener_formats=mp3,opus")
	// Flags may follow the arguments.
	r := s.must("", "streams", "show", "one", "--json")
	var stream map[string]any
	if err := json.Unmarshal([]byte(r.out), &stream); err != nil || stream["description"] != "The first" {
		t.Fatal(err, r.out)
	}
	s.must("", "streams", "update", "One", "name=2000", "crossfade_ms=1500", "max_wait_seconds=none")
	if r = s.must("", "streams", "show", "2000"); !strings.Contains(r.out, "1500") || !strings.Contains(r.out, "mp3,opus") {
		t.Error(r.out)
	}
	s.fails(1, "validation_failed", "", "streams", "update", "2000", "nothing=1")
	s.fails(2, "Usage: tonveil streams update", "", "streams", "update", "2000")
	s.fails(2, "Wrong use", "", "streams", "list", "--nonsense")
	s.fails(1, "Nothing is called", "", "streams", "show", "Two")
	s.fails(1, "use --yes", "", "streams", "delete", "2000")
	s.must("", "settings", "set", "max_listeners=55", "skip_silence=false")
	if r = s.must("", "settings", "get", "--json"); !strings.Contains(r.out, `"max_listeners": 55`) ||
		!strings.Contains(r.out, `"skip_silence": false`) {
		t.Error(r.out)
	}

	const password = "a dj password"
	file := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(file, []byte(password+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.must("", "djs", "create", "kim", "display_name=Kim K", "--password-file", file)
	s.must(password+" two\n", "djs", "update", "kim", "--new-password")
	s.must("", "streams", "allow", "2000", "kim")
	s.must("", "streams", "deny", "2000", "kim")
	s.fails(1, "not given on the command line", "", "djs", "update", "kim", "password="+password)
	s.fails(1, "not given on the command line", "", "api", "PATCH", "/djs/x", "--data", `{"password":"x"}`)

	r = s.must("", "keys", "create", "desk", "operator", "--streams", "2000", "--expires", "2099-01-01", "--json")
	var key map[string]any
	if err := json.Unmarshal([]byte(r.out), &key); err != nil || key["secret"] == nil || key["all_streams"] != false {
		t.Fatal(err, r.out)
	}
	s.must("", "keys", "revoke", "desk", "--yes")
	s.fails(1, "Nothing is called", "", "keys", "revoke", "desk", "--yes")
	s.must("", "streams", "delete", "2000", "--yes")

	// Any call.
	r = s.must(`{"name":"Three"}`, "api", "post", "/streams", "--data", "-")
	if !strings.Contains(r.out, "Three") {
		t.Error(r.out)
	}
	if r = s.must("", "api", "GET", "/api/v1/streams"); !strings.Contains(r.out, "Three") {
		t.Error(r.out)
	}
	if r = s.must("", "api", "GET", "/openapi.yaml"); !strings.Contains(r.out, "openapi: 3") {
		t.Error(r.out[:200])
	}
	s.fails(2, "PATH", "", "api", "GET", "https://elsewhere.example/streams")
	s.fails(2, "PATH", "", "api", "GET", "//elsewhere.example/streams")
}

// wav is a second of a tone.
func wav(t *testing.T, hz float64) string {
	t.Helper()
	const rate = 44100
	data := &bytes.Buffer{}
	for i := range rate {
		_ = binary.Write(data, binary.LittleEndian, int16(8000*math.Sin(2*math.Pi*hz*float64(i)/rate)))
	}
	file := &bytes.Buffer{}
	file.WriteString("RIFF")
	_ = binary.Write(file, binary.LittleEndian, uint32(36+data.Len()))
	file.WriteString("WAVEfmt ")
	for _, v := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16)} {
		_ = binary.Write(file, binary.LittleEndian, v)
	}
	file.WriteString("data")
	_ = binary.Write(file, binary.LittleEndian, uint32(data.Len()))
	_, _ = io.Copy(file, data)
	name := filepath.Join(t.TempDir(), "tone "+strconv.Itoa(int(hz))+".wav")
	if err := os.WriteFile(name, file.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

func TestUploadCertificateAndBackup(t *testing.T) {
	s := startServer(t)
	s.login()
	if err := os.Mkdir(filepath.Join(s.media, "music"), 0o755); err != nil {
		t.Fatal(err)
	}
	s.must("", "locations", "add", "Music", "music", "reserve_mb=0")

	r := s.must("", "api", "POST", "/media", "--upload", wav(t, 440))
	var title map[string]any
	if err := json.Unmarshal([]byte(r.out), &title); err != nil || title["id"] == nil {
		t.Fatal(err, r.out, r.info)
	}
	id := title["id"].(string)
	r = s.must("", "api", "PUT", "/media/"+id+"/file", "--upload", wav(t, 880))
	if !strings.Contains(r.out, "tone 880.wav") {
		t.Error("replaced:", r.out)
	}

	// A new certificate: the stored login moves with it.
	cert, key, err := utils.SelfSigned()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, cert, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, key, 0o600); err != nil {
		t.Fatal(err)
	}
	want, err := utils.Leaf(cert)
	if err != nil {
		t.Fatal(err)
	}
	s.must("", "tls", "set", "--cert", certFile, "--key", keyFile)
	if got := s.stored().Fingerprint; got != want {
		t.Error("pinned:", got, want)
	}
	s.must("", "tls", "show")

	// Backup to a folder.
	const passphrase = "a long passphrase"
	r = s.must(passphrase+"\n", "backup", "set", "--schedule", "daily", "--time", "04:00", "--keep", "3",
		"--media", "music,jingle", "--statistics=false")
	emergency := ""
	for _, line := range strings.Fields(r.out) {
		if strings.HasPrefix(line, "AGE-SECRET-KEY-1") {
			emergency = line
		}
	}
	if emergency == "" || strings.Contains(r.out+r.info, passphrase) {
		t.Fatalf("emergency key:\n%s%s", r.out, r.info)
	}
	r = s.must("", "backup", "run", "--wait")
	if !strings.Contains(r.info, "Backup finished: ok") {
		t.Error(r.info)
	}
	if r = s.must("", "backup", "snapshots"); strings.Count(r.out, "\n") != 2 {
		t.Error(r.out)
	}
	if r = s.must("", "backup", "test"); !strings.Contains(r.info, "this") {
		t.Error(r.info)
	}
	// An empty list means "none" for types but "all" for locations.
	contents := func() (c struct {
		Types     []string `json:"media_types"`
		Locations []string `json:"location_ids"`
	}) {
		var state struct {
			Contents json.RawMessage `json:"contents"`
		}
		if err := json.Unmarshal([]byte(s.must("", "--json", "backup", "show").out), &state); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(state.Contents, &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	s.must("", "backup", "set", "--media", "all")
	if got := contents().Types; len(got) != 4 {
		t.Error("all types:", got)
	}
	s.must("", "backup", "set", "--media", "none")
	if got := contents().Types; len(got) != 0 {
		t.Error("no types:", got)
	}
	s.must("", "backup", "set", "--locations", "Music")
	if got := contents().Locations; len(got) != 1 {
		t.Error("one location:", got)
	}
	s.fails(2, "--media none", "", "backup", "set", "--locations", "none")
	s.must("", "backup", "set", "--locations", "all", "--media", "music,jingle")
	if got := contents().Locations; len(got) != 0 {
		t.Error("all locations:", got)
	}
	// The current passphrase first, then the new one.
	s.must(passphrase+"\nanother passphrase\n", "backup", "set", "--change-passphrase")
	s.fails(1, "Wrong passphrase", "wrong passphrase\nyet another one\n", "backup", "set", "--change-passphrase")
	s.fails(2, "Nothing to change", "", "backup", "set")
	s.fails(2, "--host", "", "backup", "set", "--host", "nas")

	// Backup to a server: its key is confirmed before the password goes out.
	nas := sftptest.New(t)
	target := []string{"--target", "sftp", "--host", "127.0.0.1", "--port", strconv.Itoa(nas.Port),
		"--user", sftptest.User, "--path", "backups"}
	s.fails(1, nas.Fingerprint, "n\n", append([]string{"backup", "set"}, target...)...)
	s.fails(1, nas.Fingerprint, "", append([]string{"backup", "test"}, target...)...)
	if nas.Logins.Load() != 0 {
		t.Error("logged in without a confirmed host key")
	}
	r = s.must("y\n"+sftptest.Password+"\n", append([]string{"backup", "set"}, target...)...)
	if !strings.Contains(r.out, nas.Fingerprint) || strings.Contains(r.out+r.info, sftptest.Password) {
		t.Errorf("stored:\n%s%s", r.out, r.info)
	}
	// The same server: nothing is asked again.
	s.must("", "backup", "set", "--path", "elsewhere")
	keyPath := filepath.Join(dir, "id")
	if err := os.WriteFile(keyPath, []byte(nas.PrivateKey), 0o600); err != nil {
		t.Fatal(err)
	}
	if r = s.must("", "backup", "set", "--key-file", keyPath); !strings.Contains(r.out, "key") {
		t.Error(r.out)
	}
	if r = s.must("", "backup", "run", "--wait"); !strings.Contains(r.info, "Backup finished: ok") {
		t.Error(r.info)
	}
	s.must("", "backup", "set", "--target", "folder", "--path", "")
}

func TestNoneIsAnEmptyList(t *testing.T) {
	got, err := values([]string{"category_ids=none", "listener_bitrates=none"}, map[string]kind{
		"category_ids": words, "listener_bitrates": numbers})
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range got {
		if list, ok := value.([]any); !ok || len(list) != 0 {
			t.Error(name, value)
		}
	}
}

func TestHelp(t *testing.T) {
	var out, info bytes.Buffer
	none := func(string) string { return "" }
	if code := run(t.Context(), []string{"help"}, none, strings.NewReader(""), &out, &info); code != 0 {
		t.Fatal(code)
	}
	seen := map[string]bool{}
	for _, cmd := range commands() {
		if seen[cmd.name()] {
			t.Error("twice:", cmd.name())
		}
		seen[cmd.name()] = true
		if !isGroup(cmd.group) {
			t.Error("not in a group of the help:", cmd.name())
		}
		if !strings.Contains(out.String(), "tonveil "+cmd.usage()) {
			t.Error("not in the help:", cmd.name())
		}
		// Every flag can be registered.
		o := &options{}
		fs := newFlagSet()
		for _, f := range cmd.flags {
			o.register(fs, f)
		}
	}
	for args, code := range map[string]int{"": 2, "nonsense": 2, "streams": 2, "streams nonsense": 2, "-h": 0,
		"streams create --help": 0, "help backup": 0} {
		if got := run(t.Context(), strings.Fields(args), none, strings.NewReader(""), &out, &info); got != code {
			t.Errorf("%q: %d, want %d", args, got, code)
		}
	}
	out.Reset()
	if run(t.Context(), []string{"--lang", "de", "help"}, none, strings.NewReader(""), &out, &info); !strings.Contains(out.String(), "Aufruf") {
		t.Error("German help:", out.String())
	}
}
