package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/labstack/echo/v4"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

const writeTimeout = 10 * time.Second

// SubscribeEvents streams events until the client leaves or loses access.
func (s *Server) SubscribeEvents(c echo.Context) error {
	if !strings.EqualFold(c.Request().Header.Get("Upgrade"), "websocket") {
		return fail(http.StatusUpgradeRequired, codeValidation, i18n.ErrNeedsWebSocket)
	}
	id := identityOf(c)
	hash, _ := c.Get(hashKey).([]byte)

	if !s.trackSocket() {
		return fail(http.StatusServiceUnavailable, codeUnavailable, i18n.LogStopping)
	}
	defer s.sockets.Done()

	// Subscribe before the handshake, so no event gets lost after it.
	sub := s.hub.Subscribe(id.KeyID, id.VisibleStreams())
	defer sub.Cancel()

	conn, err := websocket.Accept(c.Response(), c.Request(), nil)
	if err != nil {
		return nil // Accept has already answered
	}
	defer conn.CloseNow()

	// The client sends nothing; reading handles close and pong frames.
	ctx := conn.CloseRead(context.Background())

	check := time.NewTicker(s.revalidate)
	defer check.Stop()
	var expired <-chan time.Time
	if id.ExpiresAt != nil {
		timer := time.NewTimer(time.Until(*id.ExpiresAt))
		defer timer.Stop()
		expired = timer.C
	}
	denied := func() {
		_ = conn.Close(websocket.StatusPolicyViolation, s.lang.T(i18n.ErrUnauthorized))
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-sub.Done:
			switch {
			case s.stopping.Load():
				_ = conn.Close(websocket.StatusGoingAway, s.lang.T(i18n.LogStopping))
			case sub.Lagged():
				_ = conn.Close(websocket.StatusTryAgainLater, s.lang.T(i18n.ErrTooSlow))
			default:
				denied()
			}
			return nil
		case <-expired:
			denied()
			return nil
		case event := <-sub.Events:
			write, cancel := context.WithTimeout(ctx, writeTimeout)
			err := wsjson.Write(write, conn, event)
			cancel()
			if err != nil {
				return nil
			}
		case <-check.C:
			probe, cancel := context.WithTimeout(ctx, writeTimeout)
			current, found, err := s.identify(probe, hash)
			if err == nil && !found {
				cancel()
				denied()
				return nil
			}
			if err == nil {
				sub.SetStreams(current.VisibleStreams())
			}
			err = conn.Ping(probe)
			cancel()
			if err != nil {
				return nil
			}
		}
	}
}
