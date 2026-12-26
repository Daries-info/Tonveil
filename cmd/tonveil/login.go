package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const defaultServer = "https://localhost:9443"

// stored is what login keeps.
type stored struct {
	URL         string `json:"url"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Key         string `json:"key"`
}

// configPath is the file of the stored login; empty if there is no place.
func (c *cli) configPath() string {
	if c.configFile != "" {
		return c.configFile
	}
	if file := c.getenv("TONVEIL_CONFIG"); file != "" {
		return file
	}
	// Not os.UserConfigDir: it reads the environment of the process.
	dir := c.getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home := c.getenv("HOME")
		if home == "" || home == "/" {
			return ""
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "tonveil", "cli.json")
}

func (c *cli) load() (stored, error) {
	var s stored
	file := c.configPath()
	if file == "" {
		return s, nil
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(data, &s)
}

// reserved is a file made ready for the login, so that it is known to be
// writable before something is created that would otherwise be lost.
type reserved struct {
	file *os.File
	path string
}

func (c *cli) reserve() (*reserved, error) {
	path := c.configPath()
	if path == "" {
		return nil, fail(i18n.CtlNoConfig)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// Made with mode 0600.
	file, err := os.CreateTemp(filepath.Dir(path), ".cli-*.json")
	if err != nil {
		return nil, err
	}
	return &reserved{file, path}, nil
}

func (r *reserved) write(s stored) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	_, err = r.file.Write(append(data, '\n'))
	err = errors.Join(err, r.file.Sync(), r.file.Close())
	if err == nil {
		err = os.Rename(r.file.Name(), r.path)
	}
	if err != nil {
		_ = os.Remove(r.file.Name())
	}
	return err
}

func (r *reserved) discard() {
	_ = r.file.Close()
	_ = os.Remove(r.file.Name())
}

func (c *cli) save(s stored) error {
	r, err := c.reserve()
	if err != nil {
		return err
	}
	return r.write(s)
}

// effective puts together where to connect to. The stored key and
// fingerprint only count for the stored server, so that naming another one
// never sends the key there.
func (c *cli) effective() (server, fingerprint, key string, err error) {
	s, err := c.load()
	if err != nil {
		return "", "", "", err
	}
	raw := c.url
	if raw == "" {
		raw = c.getenv("TONVEIL_URL")
	}
	if raw == "" {
		raw = s.URL
	}
	if raw == "" {
		return "", "", "", fail(i18n.CtlNoServer)
	}
	if server, err = serverURL(raw); err != nil {
		return "", "", "", err
	}
	fingerprint = c.fingerprint
	if fingerprint == "" {
		fingerprint = c.getenv("TONVEIL_FINGERPRINT")
	}
	key = c.getenv("TONVEIL_API_KEY")
	if server == s.URL {
		if fingerprint == "" {
			fingerprint = s.Fingerprint
		}
		if key == "" {
			key = s.Key
		}
	}
	return server, fingerprint, key, nil
}

// api is the client for the chosen server.
func (c *cli) api() (*client, error) {
	if c.connected != nil {
		return c.connected, nil
	}
	server, fingerprint, key, err := c.effective()
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, fail(i18n.CtlNoKey, server)
	}
	c.connected = newClient(server, key, fingerprint)
	return c.connected, nil
}

// probe connects without sending anything and returns the fingerprint of the
// certificate, and whether the authorities of the system vouch for it.
func probe(ctx context.Context, server string) (fingerprint string, trusted bool, err error) {
	u, err := url.Parse(server)
	if err != nil {
		return "", false, err
	}
	address := u.Host
	if u.Port() == "" {
		address = net.JoinHostPort(u.Hostname(), "443")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	dial := func(config *tls.Config) (string, error) {
		conn, err := (&tls.Dialer{Config: config}).DialContext(ctx, "tcp", address)
		if err != nil {
			return "", err
		}
		defer conn.Close()
		sum := sha256.Sum256(conn.(*tls.Conn).ConnectionState().PeerCertificates[0].Raw)
		return hex.EncodeToString(sum[:]), nil
	}
	if fingerprint, err = dial(&tls.Config{MinVersion: tls.VersionTLS12}); err == nil {
		return fingerprint, true, nil
	}
	var unverified *tls.CertificateVerificationError
	if !errors.As(err, &unverified) {
		return "", false, err
	}
	// Only to look at the certificate; a person decides about it.
	fingerprint, err = dial(&tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true})
	return fingerprint, false, err
}

// connect asks for what is missing to reach a server and checks its
// certificate before any key is sent.
func (c *cli) connect() (stored, error) {
	var s stored
	old, err := c.load()
	if err != nil {
		return s, err
	}
	raw := c.url
	if raw == "" {
		raw = c.getenv("TONVEIL_URL")
	}
	if raw == "" {
		fallback := old.URL
		if fallback == "" {
			fallback = defaultServer
		}
		if raw = c.ask(i18n.CtlAskURL, fallback); raw == "" {
			raw = fallback
		}
	}
	if s.URL, err = serverURL(raw); err != nil {
		return s, err
	}
	seen, trusted, err := probe(c.ctx, s.URL)
	if err != nil {
		return s, err
	}
	want := c.fingerprint
	if want == "" {
		want = c.getenv("TONVEIL_FINGERPRINT")
	}
	switch {
	case want != "":
		if utils.NormalFingerprint(want) != seen {
			return s, &utils.FingerprintError{Got: seen}
		}
		s.Fingerprint = seen
	case trusted:
	case s.URL == old.URL && old.Fingerprint != "" && utils.NormalFingerprint(old.Fingerprint) == seen:
		s.Fingerprint = seen
	default:
		c.say(i18n.CtlCertificate, s.URL, seen)
		if !c.confirm(i18n.CtlCertificateAsk) {
			return s, fail(i18n.CtlCertificateUnconfirmed)
		}
		s.Fingerprint = seen
	}
	return s, nil
}

// readKey takes the key from a file, the environment or the terminal.
func (c *cli) readKey(file string, question i18n.Key) (string, error) {
	if file != "" {
		return c.secretFile(file)
	}
	if key := c.getenv("TONVEIL_API_KEY"); key != "" {
		return key, nil
	}
	return c.secret(question)
}

// identity is what GET /me answers.
type identity struct {
	ID   *string `json:"id"`
	Name string  `json:"name"`
	Role string  `json:"role"`
}

func (c *cli) me(api *client) (identity, error) {
	var me identity
	err := api.get(c.ctx, "/me", &me)
	var refused *apiError
	if errors.As(err, &refused) && refused.Status == 401 {
		return me, fail(i18n.CtlKeyRejected)
	}
	return me, err
}

func runLogin(c *cli, in input) error {
	s, err := c.connect()
	if err != nil {
		return err
	}
	if s.Key, err = c.readKey(in.o.keyFile, i18n.CtlAskKey); err != nil {
		return err
	}
	if s.Key == "" {
		return fail(i18n.CtlNoKey, s.URL)
	}
	me, err := c.me(newClient(s.URL, s.Key, s.Fingerprint))
	if err != nil {
		return err
	}
	if err := c.save(s); err != nil {
		return err
	}
	c.say(i18n.CtlLoggedIn, s.URL, clean(me.Name), me.Role, c.configPath())
	return nil
}

func runLogout(c *cli, _ input) error {
	if file := c.configPath(); file != "" {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	c.say(i18n.CtlLoggedOut)
	return nil
}
