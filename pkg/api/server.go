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
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata" // time zones must work without system files

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/gorillamux"
	"github.com/labstack/echo/v4"

	spec "github.com/Daries-info/Tonveil/api"
	"github.com/Daries-info/Tonveil/pkg/api/auth"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const (
	basePath = "/api/v1"
	maxBody  = 128 * 1024
)

// Runtime is what the stream engine of later stages reports back.
type Runtime interface {
	// RestartRequired reports whether a running stream differs from its
	// stored configuration.
	RestartRequired(s storage.Stream) bool
}

// idleRuntime stands in while no streams run.
type idleRuntime struct{}

func (idleRuntime) RestartRequired(storage.Stream) bool { return false }

// Options configure a Server.
type Options struct {
	Store  *storage.Store
	Config utils.Config
	Logger *slog.Logger
	// Runtime defaults to "nothing is running".
	Runtime Runtime
	// PortFree reports whether no program uses the port; default: try it.
	PortFree func(port int) bool
	// Revalidate is how often open WebSockets are checked again.
	Revalidate time.Duration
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

	echo    *echo.Echo
	policy  *auth.Policy
	router  routers.Router
	spec    []byte
	limiter *auth.Limiter
	hub     *utils.Hub
	certs   utils.CertHolder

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
		hub:        utils.NewHub(),
	}
	if s.lang == "" {
		s.lang = i18n.Default
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.runtime == nil {
		s.runtime = idleRuntime{}
	}
	if s.portFree == nil {
		s.portFree = tryListen
	}
	if s.revalidate <= 0 {
		s.revalidate = 30 * time.Second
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

// tryListen checks a port by opening it for a moment.
func tryListen(port int) bool {
	l, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
	if err != nil {
		return false
	}
	_ = l.Close()
	return true
}
