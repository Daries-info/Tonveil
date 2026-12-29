package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/Daries-info/Tonveil/pkg/api/auth"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const (
	identityKey = "identity"
	hashKey     = "keyhash"
	envKeyName  = "env-admin"
)

var methods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

// identityOf is the identity set by authorize.
func identityOf(c echo.Context) auth.Identity {
	id, _ := c.Get(identityKey).(auth.Identity)
	return id
}

// logRequests records method, route and result, never client addresses.
func (s *Server) logRequests(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		start := time.Now()
		if err := next(c); err != nil {
			c.Error(err)
		}
		level := s.log.Info
		if c.Path() == basePath+"/health" {
			level = s.log.Debug
		}
		level(s.lang.T(i18n.LogRequest),
			"method", c.Request().Method,
			"route", c.Path(),
			"status", c.Response().Status,
			"ms", time.Since(start).Milliseconds(),
			"key", identityOf(c).Name)
		return nil
	}
}

func (s *Server) recoverPanics(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) (err error) {
		defer func() {
			if r := recover(); r != nil {
				if r == http.ErrAbortHandler {
					panic(r)
				}
				err = fmt.Errorf("panic: %v", r)
			}
		}()
		return next(c)
	}
}

func (s *Server) securityHeaders(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		h := c.Response().Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		return next(c)
	}
}

// authorize denies everything that has no rule in the API description.
func (s *Server) authorize(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		rule, ok := s.policy.Rule(c.Request().Method, c.Path())
		if !ok {
			for _, method := range methods {
				if _, exists := s.policy.Rule(method, c.Path()); exists {
					return echo.ErrMethodNotAllowed
				}
			}
			return echo.ErrNotFound
		}
		if rule.Public {
			return next(c)
		}

		ip := c.RealIP()
		blocked, rest := s.limiter.Blocked(ip)
		throttled := func() error {
			c.Response().Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(rest.Seconds()))))
			return fail(http.StatusTooManyRequests, codeRateLimited, i18n.ErrRateLimited)
		}
		token, presented := strings.CutPrefix(c.Request().Header.Get("Authorization"), "Bearer ")
		if !presented || token == "" {
			if blocked {
				return throttled()
			}
			return s.unauthorized(c)
		}
		hash := auth.HashKey(token)
		ctx := c.Request().Context()
		id, found, err := s.identify(ctx, hash)
		if err != nil {
			return err
		}
		// A blocked address may still use database keys (256 random bits), so a
		// revoked key in one client does not lock out all others behind the
		// same address. The hand-picked key from .env stays blocked.
		if blocked && (!found || id.KeyID == uuid.Nil) {
			return throttled()
		}
		if !found {
			s.limiter.Fail(ip)
			return s.unauthorized(c)
		}
		c.Set(identityKey, id)
		c.Set(hashKey, hash)
		if id.KeyID != uuid.Nil {
			if err := s.store.TouchKey(ctx, id.KeyID); err != nil {
				return err
			}
		}

		streamID, _ := uuid.Parse(c.Param("streamId"))
		switch s.policy.Check(id, rule, streamID) {
		case auth.Allow:
			return next(c)
		case auth.Hide:
			return fail(http.StatusNotFound, codeNotFound, i18n.ErrNotFound)
		default:
			// A valid key without the right still gets to read the reason.
			if takesFile(rule.OperationID) {
				s.swallow(c)
			}
			return fail(http.StatusForbidden, codeForbidden, i18n.ErrForbidden)
		}
	}
}

func (s *Server) unauthorized(c echo.Context) error {
	c.Response().Header().Set("WWW-Authenticate", "Bearer")
	return fail(http.StatusUnauthorized, codeUnauthorized, i18n.ErrUnauthorized)
}

// identify finds the valid key behind a hash. It asks the database every time,
// so revocation applies to the next request.
func (s *Server) identify(ctx context.Context, hash []byte) (auth.Identity, bool, error) {
	key, err := s.store.KeyBySecretHash(ctx, hash)
	switch {
	case err == nil:
		if !key.Active(time.Now()) {
			return auth.Identity{}, false, nil
		}
		return auth.Identity{
			KeyID:      key.ID,
			Name:       key.Name,
			Role:       key.Role,
			AllStreams: key.AllStreams,
			StreamIDs:  key.StreamIDs,
			ExpiresAt:  key.ExpiresAt,
		}, true, nil
	case !errors.Is(err, storage.ErrNotFound):
		return auth.Identity{}, false, err
	}
	if s.envKeyHash == nil || subtle.ConstantTimeCompare(hash, s.envKeyHash) != 1 {
		return auth.Identity{}, false, nil
	}
	exists, err := s.store.ActiveAdminExists(ctx)
	if err != nil || exists {
		return auth.Identity{}, false, err
	}
	return auth.Identity{Name: envKeyName, Role: storage.RoleAdmin, AllStreams: true}, true, nil
}

// takesFile says that the body of an operation is a file: it has its own limit
// and goes to disk.
func takesFile(operation string) bool {
	return operation == "uploadMedia" || operation == "replaceMediaFile"
}

// validateRequest checks parameters and body against the API description.
func (s *Server) validateRequest(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		req := c.Request()
		// An upload is streamed to disk: it has its own limit and must not be
		// read into memory here.
		rule, _ := s.policy.Rule(req.Method, c.Path())
		upload := takesFile(rule.OperationID)
		if req.Body != nil && !upload {
			req.Body = http.MaxBytesReader(c.Response(), req.Body, maxBody)
		}
		route, params, err := s.router.FindRoute(req)
		if err != nil {
			return echo.ErrNotFound
		}
		// A body that may be left out is left out, whatever the client says
		// its type would be.
		if body := route.Operation.RequestBody; !upload && req.ContentLength == 0 &&
			body != nil && !body.Value.Required {
			req.Header.Del("Content-Type")
		}
		checked := req
		if upload {
			// The validator reads every body into memory, even one it is told
			// not to check, so it gets a copy of the request without one.
			checked = req.Clone(req.Context())
			checked.Body, checked.GetBody = http.NoBody, nil
		}
		err = openapi3filter.ValidateRequest(req.Context(), &openapi3filter.RequestValidationInput{
			Request:    checked,
			PathParams: params,
			Route:      route,
			Options: &openapi3filter.Options{
				AuthenticationFunc: openapi3filter.NoopAuthenticationFunc,
				// Handlers must see what the client really sent.
				SkipSettingDefaults: true,
				ExcludeRequestBody:  upload,
			},
		})
		if err != nil {
			if upload {
				s.swallow(c)
			}
			return validationError(err)
		}
		return next(c)
	}
}
