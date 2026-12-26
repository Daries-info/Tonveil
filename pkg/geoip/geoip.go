// Package geoip tells the country of an address with the GeoLite2 Country
// database of MaxMind, which it downloads with the account set by the API.
//
// This product includes GeoLite Data created by MaxMind, available from
// https://www.maxmind.com
package geoip

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// Attribution is the notice the license of the data requires.
const Attribution = "This product includes GeoLite Data created by MaxMind, available from https://www.maxmind.com"

const (
	// DefaultURL is the download address of MaxMind.
	DefaultURL = "https://download.maxmind.com"
	path       = "/geoip/databases/GeoLite2-Country/download"

	checkEvery = 24 * time.Hour
	// maxAge is how long a database may be used; newer ones replace it within
	// 30 days, as the license asks for.
	maxAge = 30 * 24 * time.Hour
	// manualEvery limits checks on request: MaxMind limits downloads per day.
	manualEvery = time.Minute

	maxArchive  = 100 << 20
	maxDatabase = 200 << 20
)

// Options configure a Service.
type Options struct {
	Store  *storage.Store
	Lang   i18n.Lang
	Logger *slog.Logger
	// BaseURL and Now are replaced by tests.
	BaseURL string
	Now     func() time.Time
}

// Service holds the country database and keeps it up to date.
type Service struct {
	o      Options
	client *http.Client
	// reader is nil without a database. A replaced one is never closed: it
	// reads from memory and lookups may still use it.
	reader atomic.Pointer[maxminddb.Reader]

	// mu keeps updates and removal one after the other.
	mu sync.Mutex
	// running cancels the current update.
	running atomic.Pointer[context.CancelFunc]
	trigger chan struct{}
	manual  atomic.Int64
	stop    context.CancelFunc
	stopped chan struct{}
}

// New creates the service without a database.
func New(o Options) *Service {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Lang == "" {
		o.Lang = i18n.Default
	}
	if o.BaseURL == "" {
		o.BaseURL = DefaultURL
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Service{o: o, client: &http.Client{Timeout: 5 * time.Minute}, trigger: make(chan struct{}, 1)}
}

// Start loads the stored database and looks for a new one every day.
func (s *Service) Start(ctx context.Context) error {
	data, err := s.o.Store.GeoipDatabase(ctx)
	if err != nil {
		return err
	}
	if data != nil {
		if reader, err := open(data); err != nil {
			s.o.Logger.Error(s.o.Lang.T(i18n.LogGeoipFailed), "error", err)
		} else {
			s.reader.Store(reader)
		}
	}
	run, stop := context.WithCancel(context.Background())
	s.stop, s.stopped = stop, make(chan struct{})
	go func() {
		defer close(s.stopped)
		for {
			s.Update(run)
			select {
			case <-run.Done():
				return
			case <-s.trigger:
			case <-time.After(checkEvery):
			}
		}
	}()
	return nil
}

// Close stops the updates.
func (s *Service) Close() {
	if s.stop != nil {
		s.stop()
		<-s.stopped
	}
}

// Trigger looks for a new database soon.
func (s *Service) Trigger() {
	select {
	case s.trigger <- struct{}{}:
	default:
	}
}

// Request is Trigger on behalf of a user; false if the last one was too short
// ago.
func (s *Service) Request() bool {
	now := s.o.Now().UnixNano()
	last := s.manual.Load()
	if now-last < int64(manualEvery) || !s.manual.CompareAndSwap(last, now) {
		return false
	}
	s.Trigger()
	return true
}

// Clear forgets the database after its removal. A running update is stopped;
// it could not store anything for a removed account anyway.
func (s *Service) Clear() {
	if cancel := s.running.Load(); cancel != nil {
		(*cancel)()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reader.Store(nil)
}

// Country returns the two letter code of the country of an address, "" if it is
// unknown.
func (s *Service) Country(ip netip.Addr) string {
	reader := s.reader.Load()
	if reader == nil {
		return ""
	}
	var code string
	if err := reader.Lookup(ip).DecodePath(&code, "country", "iso_code"); err != nil {
		return ""
	}
	return code
}

func open(data []byte) (*maxminddb.Reader, error) {
	reader, err := maxminddb.OpenBytes(data)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(reader.Metadata.DatabaseType, "Country") {
		return nil, errors.New("not a country database")
	}
	// A test lookup, so a broken file never replaces a good one.
	var code string
	if err := reader.Lookup(netip.MustParseAddr("1.1.1.1")).DecodePath(&code, "country", "iso_code"); err != nil {
		return nil, err
	}
	return reader, nil
}

// failure is a problem that is shown to the user.
type failure struct {
	key  i18n.Key
	args []any
}

func (f failure) Error() string { return i18n.Default.T(f.key, f.args...) }

// Update looks for a new database now.
func (s *Service) Update(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.running.Store(&cancel)
	account, found, err := s.o.Store.GetGeoip(ctx)
	if err != nil || !found {
		if err != nil && ctx.Err() == nil {
			s.o.Logger.Error(s.o.Lang.T(i18n.LogGeoipFailed), "error", err)
		}
		return
	}
	err = s.fetch(ctx, account)
	now := s.o.Now()
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		s.o.Logger.Error(s.o.Lang.T(i18n.LogGeoipFailed), "error", err)
		message := s.o.Lang.T(i18n.GeoipDownload)
		var known failure
		if errors.As(err, &known) {
			message = s.o.Lang.T(known.key, known.args...)
		}
		err = s.o.Store.SetGeoipChecked(ctx, now, message)
	} else {
		err = s.o.Store.SetGeoipChecked(ctx, now, "")
	}
	if err == nil {
		err = s.expire(ctx)
	}
	if err != nil && ctx.Err() == nil {
		s.o.Logger.Error(s.o.Lang.T(i18n.LogGeoipFailed), "error", err)
	}
}

// expire drops a database that is too old to be used.
func (s *Service) expire(ctx context.Context) error {
	account, found, err := s.o.Store.GetGeoip(ctx)
	if err != nil || !found || account.BuiltAt == nil || s.o.Now().Sub(*account.BuiltAt) <= maxAge {
		return err
	}
	s.reader.Store(nil)
	message := s.o.Lang.T(i18n.GeoipOutdated)
	if account.LastError != "" {
		message += ": " + account.LastError
	}
	return s.o.Store.DropGeoipDatabase(ctx, message)
}

// fetch downloads the database if there is a new one.
func (s *Service) fetch(ctx context.Context, account storage.Geoip) error {
	head, err := s.request(ctx, http.MethodHead, "tar.gz", account)
	if err != nil {
		return err
	}
	_ = head.Body.Close()
	version := head.Header.Get("Last-Modified")
	if version != "" && version == account.Version && s.reader.Load() != nil {
		return nil
	}

	sum, err := s.download(ctx, "tar.gz.sha256", account, 4096)
	if err != nil {
		return err
	}
	archive, err := s.download(ctx, "tar.gz", account, maxArchive)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(archive)
	if fields := strings.Fields(string(sum)); len(fields) == 0 || !strings.EqualFold(fields[0], hex.EncodeToString(digest[:])) {
		return failure{key: i18n.GeoipChecksum}
	}
	data, err := extract(archive)
	if err != nil {
		return err
	}
	reader, err := open(data)
	if err != nil {
		return failure{key: i18n.GeoipInvalid}
	}
	built := time.Unix(int64(reader.Metadata.BuildEpoch), 0)
	err = s.o.Store.SaveGeoipDatabase(ctx, account, data, built, version, s.o.Now())
	if errors.Is(err, storage.ErrNotFound) {
		return nil // the account changed; the next round uses the new one
	}
	if err != nil {
		return err
	}
	s.reader.Store(reader)
	return nil
}

// request asks MaxMind with the account. Redirects go to another host, which
// does not get the credentials.
func (s *Service) request(ctx context.Context, method, suffix string, account storage.Geoip) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.o.BaseURL+path+"?suffix="+url.QueryEscape(suffix), nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(account.AccountID, account.LicenseKey)
	resp, err := s.client.Do(req)
	if err != nil {
		// The address of a redirect carries a signature; keep it out of logs.
		var failed *url.Error
		if errors.As(err, &failed) {
			err = failed.Err
		}
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return nil, failure{key: i18n.GeoipUnauthorized}
		}
		return nil, failure{key: i18n.GeoipStatus, args: []any{strconv.Itoa(resp.StatusCode)}}
	}
	return resp, nil
}

func (s *Service) download(ctx context.Context, suffix string, account storage.Geoip, limit int64) ([]byte, error) {
	resp, err := s.request(ctx, http.MethodGet, suffix, account)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return readLimited(resp.Body, limit)
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = failure{key: i18n.GeoipInvalid}
	}
	return data, err
}

// extract takes the database out of the tar.gz of MaxMind.
func extract(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, failure{key: i18n.GeoipInvalid}
	}
	files := tar.NewReader(gz)
	for {
		header, err := files.Next()
		if err != nil {
			return nil, failure{key: i18n.GeoipInvalid}
		}
		if header.Typeflag == tar.TypeReg && strings.HasSuffix(header.Name, ".mmdb") {
			return readLimited(files, maxDatabase)
		}
	}
}
