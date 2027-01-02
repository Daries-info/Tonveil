// Package api is the HTTPS interface that controls the server.
package api

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata" // time zones must work without system files

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	spec "github.com/Daries-info/Tonveil/api"
	"github.com/Daries-info/Tonveil/pkg/api/auth"
	"github.com/Daries-info/Tonveil/pkg/backup"
	"github.com/Daries-info/Tonveil/pkg/library"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const (
	basePath = "/api/v1"
	maxBody  = 128 * 1024
)

// Runtime runs the streams; stream.Engine implements it. persist stores
// whether a stream is meant to run, in the order the engine needs.
type Runtime interface {
	Start(ctx context.Context, s storage.Stream, persist func() error) error
	Stop(id uuid.UUID, persist func() error) error
	Restart(ctx context.Context, s storage.Stream, persist func() error) error
	Status(s storage.Stream) stream.Status
	// RestartRequired reports whether a running stream differs from its
	// stored configuration.
	RestartRequired(s storage.Stream) bool
	// HoldsPort reports whether the running stream has the port open.
	HoldsPort(id uuid.UUID, port int) bool
	// Reconcile applies a committed change or deletion of a stream.
	Reconcile(ctx context.Context, id uuid.UUID)
	// ReconcileDJs applies committed changes of accounts and permissions.
	ReconcileDJs(ctx context.Context)
	// Disconnect removes the DJ, Skip ends the title on air and OnAir puts
	// the waiting DJ on air. The pointers say whom or what the caller means,
	// nil for whatever there is. They return stream.ErrNothing or
	// stream.ErrChanged if nothing was done.
	Disconnect(id uuid.UUID, dj *uuid.UUID, state *stream.DJState, block time.Duration) error
	Skip(id uuid.UUID, playback *uuid.UUID) error
	OnAir(id uuid.UUID, dj *uuid.UUID) error
	// Blocks lists the DJs a stream keeps out, Unblock lets one of them in.
	Blocks(id uuid.UUID) []stream.Block
	Unblock(id, dj uuid.UUID) bool
}

// AutoDJ is told when something changed it depends on; autodj.Service
// implements it.
type AutoDJ interface{ Changed() }

type noAutoDJ struct{}

func (noAutoDJ) Changed() {}

// GeoIP keeps the country database; geoip.Service implements it.
type GeoIP interface {
	// Trigger looks for a database soon, after the account changed.
	Trigger()
	// Request is Trigger on behalf of a user; false if asked too often.
	Request() bool
	// Clear forgets the database after the account was removed.
	Clear()
}

type noGeoIP struct{}

func (noGeoIP) Trigger()      {}
func (noGeoIP) Request() bool { return true }
func (noGeoIP) Clear()        {}

// idleRuntime stands in when no engine is given: nothing ever runs.
type idleRuntime struct{}

func (idleRuntime) Start(_ context.Context, _ storage.Stream, persist func() error) error {
	return persist()
}
func (idleRuntime) Stop(_ uuid.UUID, persist func() error) error { return persist() }
func (idleRuntime) Restart(_ context.Context, _ storage.Stream, persist func() error) error {
	return persist()
}
func (idleRuntime) Status(storage.Stream) stream.Status {
	return stream.Status{Program: stream.ProgramOffline, DJ: stream.DJStatus{State: stream.DJNone}}
}
func (idleRuntime) RestartRequired(storage.Stream) bool  { return false }
func (idleRuntime) HoldsPort(uuid.UUID, int) bool        { return false }
func (idleRuntime) Reconcile(context.Context, uuid.UUID) {}
func (idleRuntime) ReconcileDJs(context.Context)         {}
func (idleRuntime) Disconnect(uuid.UUID, *uuid.UUID, *stream.DJState, time.Duration) error {
	return stream.ErrNothing
}
func (idleRuntime) Skip(uuid.UUID, *uuid.UUID) error  { return stream.ErrNothing }
func (idleRuntime) OnAir(uuid.UUID, *uuid.UUID) error { return stream.ErrNothing }
func (idleRuntime) Blocks(uuid.UUID) []stream.Block   { return nil }
func (idleRuntime) Unblock(uuid.UUID, uuid.UUID) bool { return false }

// Options configure a Server.
type Options struct {
	Store  *storage.Store
	Config utils.Config
	Logger *slog.Logger
	// Version of the program, told by GET /me; default "dev".
	Version string
	// Runtime defaults to "nothing is running".
	Runtime Runtime
	// Hub and Certs are shared with the stream engine; default: own ones.
	Hub   *utils.Hub
	Certs *utils.CertHolder
	// PortFree reports whether no program uses the port; default: try it.
	PortFree func(port int) bool
	// Revalidate is how often open WebSockets are checked again.
	Revalidate time.Duration
	// TotalsPause is the least time between two rounds computing playlist
	// values; default 1 s.
	TotalsPause time.Duration
	// Library manages the titles. Default: one that analyses nothing.
	Library *library.Library
	// AutoDJ defaults to none.
	AutoDJ AutoDJ
	// GeoIP defaults to none.
	GeoIP GeoIP
	// Backup defaults to one without a schedule.
	Backup *backup.Service
}

// Server is the API server.
type Server struct {
	store      *storage.Store
	cfg        utils.Config
	lang       i18n.Lang
	log        *slog.Logger
	runtime    Runtime
	portFree   func(int) bool
	revalidate time.Duration
	version    string

	totalsPause time.Duration
	totalsWake  chan struct{}

	echo    *echo.Echo
	policy  *auth.Policy
	router  routers.Router
	spec    []byte
	limiter *auth.Limiter
	hub     *utils.Hub
	certs   *utils.CertHolder
	library *library.Library
	autodj  AutoDJ
	geoip   GeoIP
	backup  *backup.Service

	envKeyHash []byte

	settings atomic.Pointer[storage.Settings]
	// configMu keeps database and memory in the same order.
	configMu sync.Mutex

	// sockets counts open WebSockets; socketMu guards against adding one
	// while the server already waits for them.
	sockets  sync.WaitGroup
	socketMu sync.Mutex
	stopping atomic.Bool
}

// New prepares the server: rules, settings and certificate.
func New(ctx context.Context, o Options) (*Server, error) {
	s := &Server{
		store:      o.Store,
		cfg:        o.Config,
		lang:       o.Config.Lang,
		log:        o.Logger,
		runtime:    o.Runtime,
		portFree:   o.PortFree,
		revalidate: o.Revalidate,
		version:    o.Version,
		hub:        o.Hub,
		certs:      o.Certs,
		library:    o.Library,
		autodj:     o.AutoDJ,
		geoip:      o.GeoIP,
		backup:     o.Backup,

		totalsPause: o.TotalsPause,
		totalsWake:  make(chan struct{}, 1),
	}
	if s.hub == nil {
		s.hub = utils.NewHub()
	}
	if s.certs == nil {
		s.certs = &utils.CertHolder{}
	}
	if s.lang == "" {
		s.lang = i18n.Default
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.version == "" {
		s.version = "dev"
	}
	if s.runtime == nil {
		s.runtime = idleRuntime{}
	}
	if s.autodj == nil {
		s.autodj = noAutoDJ{}
	}
	if s.geoip == nil {
		s.geoip = noGeoIP{}
	}
	if s.library == nil {
		s.library = library.New(library.Options{
			Store: s.store, Hub: s.hub, Logger: s.log, Lang: s.lang,
			MediaDir: o.Config.MediaDir, CacheDir: o.Config.CacheDir,
		})
	}
	if s.backup == nil {
		s.backup = backup.New(backup.Options{
			Store: s.store, Database: s.cfg, Library: s.library, Dir: s.cfg.BackupDir, MediaDir: s.cfg.MediaDir,
			Hub: s.hub, Logger: s.log, Lang: s.lang,
		})
	}
	if s.portFree == nil {
		s.portFree = func(port int) bool { return tryListen(o.Config.Bind, port) }
	}
	if s.revalidate <= 0 {
		s.revalidate = 30 * time.Second
	}
	if s.totalsPause <= 0 {
		s.totalsPause = time.Second
	}
	if o.Config.AdminKey != "" {
		s.envKeyHash = auth.HashKey(o.Config.AdminKey)
	}

	if err := s.loadSpec(ctx); err != nil {
		return nil, err
	}

	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	s.settings.Store(&settings)
	s.limiter = auth.NewLimiter(func() (int, time.Duration) {
		current := s.settings.Load()
		return current.AuthFailureLimit, time.Duration(current.AuthFailureWindowSeconds) * time.Second
	})

	if err := s.loadCertificate(ctx); err != nil {
		return nil, fmt.Errorf("certificate: %w", err)
	}

	s.echo = echo.New()
	s.echo.HideBanner = true
	s.echo.HidePort = true
	// Never trust X-Forwarded-For: clients connect directly.
	s.echo.IPExtractor = echo.ExtractIPDirect()
	s.echo.HTTPErrorHandler = s.handleError
	s.echo.Use(s.logRequests, s.recoverPanics, s.securityHeaders, s.authorize, s.validateRequest)
	RegisterHandlersWithBaseURL(s.echo, s, basePath)
	return s, nil
}

func (s *Server) loadSpec(ctx context.Context) error {
	doc, err := openapi3.NewLoader().LoadFromData(spec.OpenAPI)
	if err != nil {
		return fmt.Errorf("openapi: %w", err)
	}
	if err := doc.Validate(ctx); err != nil {
		return fmt.Errorf("openapi: %w", err)
	}
	if s.policy, err = auth.LoadPolicy(doc, basePath); err != nil {
		return err
	}
	// Match requests by path only, whatever host name the client uses.
	doc.Servers = openapi3.Servers{{URL: basePath}}
	if s.router, err = gorillamux.NewRouter(doc); err != nil {
		return fmt.Errorf("openapi: %w", err)
	}
	s.spec, _, err = spec.Localized(s.lang)
	return err
}

func (s *Server) loadCertificate(ctx context.Context) error {
	stored, found, err := s.store.GetCertificate(ctx)
	if err != nil {
		return err
	}
	if found {
		cert, err := tls.X509KeyPair([]byte(stored.CertPEM), []byte(stored.KeyPEM))
		if err != nil {
			return err
		}
		renew := stored.SelfSigned && cert.Leaf != nil && time.Until(cert.Leaf.NotAfter) < 30*24*time.Hour
		if !renew {
			s.certs.Set(cert)
			s.log.Info(s.lang.T(i18n.LogCertificate), "fingerprint_sha256", utils.Fingerprint(&cert))
			return nil
		}
	}
	certPEM, keyPEM, err := utils.SelfSigned()
	if err != nil {
		return err
	}
	cert, err := utils.ParseCertificate(certPEM, keyPEM)
	if err != nil {
		return err
	}
	err = s.store.SaveCertificate(ctx, storage.Certificate{CertPEM: string(certPEM), KeyPEM: string(keyPEM), SelfSigned: true})
	if err != nil {
		return err
	}
	s.certs.Set(cert)
	s.log.Info(s.lang.T(i18n.LogSelfSigned), "fingerprint_sha256", utils.Fingerprint(&cert))
	return nil
}

// Serve answers HTTPS requests on the listener until ctx ends.
func (s *Server) Serve(ctx context.Context, listener net.Listener) error {
	server := &http.Server{
		Handler:           s.echo,
		TLSConfig:         s.certs.TLSConfig(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		// Handshake errors carry client addresses; only log them on debug.
		ErrorLog: slog.NewLogLogger(s.log.Handler(), slog.LevelDebug),
	}
	// The store is closed after Serve, so wait for the background work.
	background, stopBackground := context.WithCancel(ctx)
	refreshed := make(chan struct{})
	go func() {
		defer close(refreshed)
		s.refreshTotals(background)
	}()
	defer func() {
		stopBackground()
		<-refreshed
	}()

	failed := make(chan error, 1)
	go func() { failed <- server.ServeTLS(listener, "", "") }()
	s.log.Info(s.lang.T(i18n.LogStarted), "address", listener.Addr().String())

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	s.log.Info(s.lang.T(i18n.LogStopping))
	s.socketMu.Lock()
	s.stopping.Store(true)
	s.socketMu.Unlock()
	s.hub.Close()
	stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := server.Shutdown(stop)
	s.sockets.Wait()
	if errors.Is(err, context.DeadlineExceeded) {
		return server.Close()
	}
	return err
}

// trackSocket registers a WebSocket; false once the server is stopping.
func (s *Server) trackSocket() bool {
	s.socketMu.Lock()
	defer s.socketMu.Unlock()
	if s.stopping.Load() {
		return false
	}
	s.sockets.Add(1)
	return true
}

// changed tells the AutoDJ to choose its next titles again.
func (s *Server) changed() { s.autodj.Changed() }

// Settings returns the current global settings.
func (s *Server) Settings() storage.Settings { return *s.settings.Load() }

// tryListen checks a port by opening it for a moment.
func tryListen(bind string, port int) bool {
	l, err := net.Listen("tcp", net.JoinHostPort(bind, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = l.Close()
	return true
}
