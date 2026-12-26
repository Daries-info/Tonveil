package geoip

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/storage/storagetest"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// The data types of the MaxMind DB format.
func text(s string) []byte { return append([]byte{2<<5 | byte(len(s))}, s...) }

func object(pairs ...[]byte) []byte {
	return append([]byte{7<<5 | byte(len(pairs)/2)}, bytes.Join(pairs, nil)...)
}

func number(kind int, v uint64) []byte {
	raw := binary.BigEndian.AppendUint64(nil, v)
	for len(raw) > 0 && raw[0] == 0 {
		raw = raw[1:]
	}
	if kind > 7 { // extended type
		return append([]byte{byte(len(raw)), byte(kind - 7)}, raw...)
	}
	return append([]byte{byte(kind<<5 | len(raw))}, raw...)
}

// database builds an IPv4 database: the lower half of all addresses has the
// record, the upper half none.
func database(kind string, built time.Time, record []byte) []byte {
	const nodes = 1
	data := []byte{
		0, 0, nodes + 16, // the record starts the data section
		0, 0, nodes, // not found
	}
	data = append(data, make([]byte, 16)...)
	data = append(data, record...)
	data = append(data, "\xab\xcd\xefMaxMind.com"...)
	return append(data, object(
		text("binary_format_major_version"), number(5, 2),
		text("binary_format_minor_version"), number(5, 0),
		text("build_epoch"), number(9, uint64(built.Unix())),
		text("database_type"), text(kind),
		text("ip_version"), number(5, 4),
		text("node_count"), number(6, nodes),
		text("record_size"), number(5, 24),
	)...)
}

func country(code string, built time.Time) []byte {
	return database("GeoLite2-Country", built, object(text("country"), object(text("iso_code"), text(code))))
}

func packed(data []byte) []byte {
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	files := tar.NewWriter(gz)
	_ = files.WriteHeader(&tar.Header{Name: "GeoLite2-Country_20260101/GeoLite2-Country.mmdb", Mode: 0o644,
		Size: int64(len(data)), Typeflag: tar.TypeReg})
	_, _ = files.Write(data)
	_ = files.Close()
	_ = gz.Close()
	return out.Bytes()
}

// maxmind stands in for the download server.
type maxmind struct {
	mu       sync.Mutex
	archive  []byte
	checksum string
	modified string
	status   int
	requests []string
}

func (m *maxmind) set(archive []byte, modified string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sum := sha256.Sum256(archive)
	m.archive, m.modified = archive, modified
	m.checksum = hex.EncodeToString(sum[:]) + "  GeoLite2-Country.tar.gz\n"
}

func (m *maxmind) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests = append(m.requests, r.Method+" "+r.URL.Query().Get("suffix"))
	if user, key, _ := r.BasicAuth(); user != "42" || key != "secret-license" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if m.status != 0 {
		w.WriteHeader(m.status)
		return
	}
	w.Header().Set("Last-Modified", m.modified)
	if r.Method == http.MethodHead {
		return
	}
	if strings.HasSuffix(r.URL.Query().Get("suffix"), ".sha256") {
		_, _ = w.Write([]byte(m.checksum))
		return
	}
	_, _ = w.Write(m.archive)
}

func (m *maxmind) take() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	got := strings.Join(m.requests, ", ")
	m.requests = nil
	return got
}

func setup(t *testing.T) (*Service, *maxmind, *storage.Store, *time.Time) {
	t.Helper()
	store, _ := storagetest.New(t)
	fake := &maxmind{}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	s := New(Options{Store: store, BaseURL: server.URL, Now: func() time.Time { return now }, Lang: i18n.EN})
	return s, fake, store, &now
}

func account(t *testing.T, store *storage.Store, key string) {
	t.Helper()
	if err := store.SetGeoipAccount(context.Background(), "42", key); err != nil {
		t.Fatal(err)
	}
}

func state(t *testing.T, store *storage.Store) storage.Geoip {
	t.Helper()
	g, _, err := store.GetGeoip(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return g
}

var (
	lower = netip.MustParseAddr("1.2.3.4")
	upper = netip.MustParseAddr("200.0.0.1")
)

func TestDownloadAndUpdate(t *testing.T) {
	ctx := context.Background()
	s, fake, store, now := setup(t)

	s.Update(ctx) // without an account nothing is asked
	if got := fake.take(); got != "" {
		t.Fatalf("requests without an account: %q", got)
	}

	account(t, store, "secret-license")
	fake.set(packed(country("DE", now.Add(-time.Hour))), "monday")
	s.Update(ctx)
	if got := fake.take(); got != "HEAD tar.gz, GET tar.gz.sha256, GET tar.gz" {
		t.Errorf("first requests: %q", got)
	}
	if g := state(t, store); g.BuiltAt == nil || g.LastError != "" || g.Version != "monday" {
		t.Fatalf("state %+v", g)
	}
	if got := s.Country(lower); got != "DE" {
		t.Errorf("country %q", got)
	}
	// Not in the database, and a kind of address it does not hold.
	if got := s.Country(upper) + s.Country(netip.MustParseAddr("2001:db8::1")); got != "" {
		t.Errorf("unknown addresses: %q", got)
	}

	s.Update(ctx)
	if got := fake.take(); got != "HEAD tar.gz" {
		t.Errorf("unchanged: %q", got)
	}

	fake.set(packed(country("AT", *now)), "tuesday")
	s.Update(ctx)
	if got := s.Country(lower); got != "AT" {
		t.Errorf("after the update: %q", got)
	}

	// The stored database is there after a restart.
	restarted := New(Options{Store: store, BaseURL: "http://127.0.0.1:1"})
	if err := restarted.Start(ctx); err != nil {
		t.Fatal(err)
	}
	restarted.Close()
	if got := restarted.Country(lower); got != "AT" {
		t.Errorf("after a restart: %q", got)
	}

	s.Clear()
	if got := s.Country(lower); got != "" {
		t.Errorf("after removal: %q", got)
	}
}

func TestBadDownloads(t *testing.T) {
	ctx := context.Background()
	s, fake, store, now := setup(t)
	account(t, store, "secret-license")
	fake.set(packed(country("DE", *now)), "monday")
	s.Update(ctx)

	expect := func(name string, key i18n.Key, args ...any) {
		t.Helper()
		s.Update(ctx)
		if got, want := state(t, store).LastError, i18n.EN.T(key, args...); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
		if got := s.Country(lower); got != "DE" {
			t.Errorf("%s: the good database was lost: %q", name, got)
		}
	}

	fake.set(packed(country("AT", *now)), "checksum")
	fake.checksum = strings.Repeat("0", 64)
	expect("checksum", i18n.GeoipChecksum)

	fake.set([]byte("not an archive"), "junk")
	expect("junk", i18n.GeoipInvalid)

	fake.set(packed([]byte("not a database")), "broken")
	expect("broken", i18n.GeoipInvalid)

	fake.set(packed(database("GeoLite2-City", *now, object())), "city")
	expect("wrong kind", i18n.GeoipInvalid)

	fake.status = http.StatusTooManyRequests
	expect("status", i18n.GeoipStatus, "429")
	fake.status = 0

	account(t, store, "wrong-license")
	expect("wrong key", i18n.GeoipUnauthorized)

	if _, err := readLimited(strings.NewReader("12345"), 4); err == nil {
		t.Error("too much was accepted")
	}
}

func TestRecordWithoutCountry(t *testing.T) {
	ctx := context.Background()
	s, fake, store, now := setup(t)
	account(t, store, "secret-license")
	fake.set(packed(database("GeoLite2-Country", *now, object(text("continent"), text("EU")))), "monday")
	s.Update(ctx)
	if g := state(t, store); g.LastError != "" || g.BuiltAt == nil {
		t.Fatalf("state %+v", g)
	}
	if got := s.Country(lower); got != "" {
		t.Errorf("country %q", got)
	}
}

func TestOutdatedDatabaseIsDiscarded(t *testing.T) {
	ctx := context.Background()
	s, fake, store, now := setup(t)
	account(t, store, "secret-license")
	fake.set(packed(country("DE", *now)), "monday")
	s.Update(ctx)

	*now = now.Add(31 * 24 * time.Hour)
	fake.status = http.StatusInternalServerError
	s.Update(ctx)
	g := state(t, store)
	if g.BuiltAt != nil || !strings.HasPrefix(g.LastError, i18n.EN.T(i18n.GeoipOutdated)) {
		t.Errorf("state %+v", g)
	}
	if got := s.Country(lower); got != "" {
		t.Errorf("an outdated database is still used: %q", got)
	}
}

// The download redirects to another host, which must not learn the key.
func TestRedirectGetsNoCredentials(t *testing.T) {
	var seen []string
	storageHost := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
	}))
	defer storageHost.Close()
	elsewhere := strings.Replace(storageHost.URL, "127.0.0.1", "localhost", 1)
	front := httptest.NewServer(http.RedirectHandler(elsewhere, http.StatusFound))
	defer front.Close()

	s := New(Options{BaseURL: front.URL})
	resp, err := s.request(context.Background(), http.MethodGet, "tar.gz",
		storage.Geoip{AccountID: "42", LicenseKey: "secret-license"})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if len(seen) != 1 || seen[0] != "" {
		t.Errorf("credentials at the other host: %q", seen)
	}
}

func TestRequestIsThrottled(t *testing.T) {
	now := time.Unix(1000, 0)
	s := New(Options{Now: func() time.Time { return now }})
	if !s.Request() || s.Request() {
		t.Error("the second request within a minute must be refused")
	}
	now = now.Add(time.Minute)
	if !s.Request() {
		t.Error("a minute later it must work again")
	}
}
