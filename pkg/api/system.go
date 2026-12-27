package api

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

func (s *Server) GetHealth(c echo.Context) error {
	ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		return fail(http.StatusServiceUnavailable, codeUnavailable, i18n.ErrUnavailable)
	}
	return c.JSON(http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) GetOpenapi(c echo.Context) error {
	return c.Blob(http.StatusOK, "application/yaml", s.spec)
}

func (s *Server) GetMe(c echo.Context) error {
	id := identityOf(c)
	me := Identity{
		ServerVersion: s.version,
		Name:          id.Name,
		Role:          Role(id.Role),
		Permissions:   s.policy.Permissions(id.Role),
		AllStreams:    id.AllStreams,
		StreamIds:     id.StreamIDs,
	}
	if me.StreamIds == nil {
		me.StreamIds = []uuid.UUID{}
	}
	if id.KeyID != uuid.Nil {
		me.Id = &id.KeyID
	}
	return c.JSON(http.StatusOK, me)
}

func toSettings(v storage.Settings) Settings {
	return Settings{
		PortRangeMin:             v.PortRangeMin,
		PortRangeMax:             v.PortRangeMax,
		AuthFailureLimit:         v.AuthFailureLimit,
		AuthFailureWindowSeconds: v.AuthFailureWindowSeconds,
		MaxEncoders:              v.MaxEncoders,
		MaxListeners:             v.MaxListeners,
		MaxListenersPerIp:        v.MaxListenersPerIP,
		RotationLowHours:         v.RotationLowHours,
		RotationMediumHours:      v.RotationMediumHours,
		RotationHighHours:        v.RotationHighHours,
		WeightLow:                v.WeightLow,
		WeightMedium:             v.WeightMedium,
		WeightHigh:               v.WeightHigh,
		ArtistDistanceMinutes:    v.ArtistDistanceMinutes,
		LoudnessNormalization:    v.LoudnessNormalization,
		LoudnessTargetLufs:       v.LoudnessTargetLUFS,
		SkipSilence:              v.SkipSilence,
		MaxUploadMb:              v.MaxUploadMB,
		HistoryRetentionDays:     v.HistoryRetentionDays,
		ImportIntervalMinutes:    v.ImportIntervalMinutes,
		ImportBatchSize:          v.ImportBatchSize,
		ImportSettleSeconds:      v.ImportSettleSeconds,
		ListenerRetentionDays:    v.ListenerRetentionDays,
	}
}

func (s *Server) GetSettings(c echo.Context) error {
	settings, err := s.store.GetSettings(c.Request().Context())
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, toSettings(settings))
}

func (s *Server) UpdateSettings(c echo.Context) error {
	req, err := decode[SettingsUpdate](c)
	if err != nil {
		return err
	}
	s.configMu.Lock()
	defer s.configMu.Unlock()

	ctx := c.Request().Context()
	var next storage.Settings
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		old, err := q.LockSettings(ctx)
		if err != nil {
			return err
		}
		next = storage.Settings{
			PortRangeMin:             valueOr(req.PortRangeMin, old.PortRangeMin),
			PortRangeMax:             valueOr(req.PortRangeMax, old.PortRangeMax),
			AuthFailureLimit:         valueOr(req.AuthFailureLimit, old.AuthFailureLimit),
			AuthFailureWindowSeconds: valueOr(req.AuthFailureWindowSeconds, old.AuthFailureWindowSeconds),
			MaxEncoders:              valueOr(req.MaxEncoders, old.MaxEncoders),
			MaxListeners:             valueOr(req.MaxListeners, old.MaxListeners),
			MaxListenersPerIP:        valueOr(req.MaxListenersPerIp, old.MaxListenersPerIP),
			RotationLowHours:         valueOr(req.RotationLowHours, old.RotationLowHours),
			RotationMediumHours:      valueOr(req.RotationMediumHours, old.RotationMediumHours),
			RotationHighHours:        valueOr(req.RotationHighHours, old.RotationHighHours),
			WeightLow:                valueOr(req.WeightLow, old.WeightLow),
			WeightMedium:             valueOr(req.WeightMedium, old.WeightMedium),
			WeightHigh:               valueOr(req.WeightHigh, old.WeightHigh),
			ArtistDistanceMinutes:    valueOr(req.ArtistDistanceMinutes, old.ArtistDistanceMinutes),
			LoudnessNormalization:    valueOr(req.LoudnessNormalization, old.LoudnessNormalization),
			LoudnessTargetLUFS:       valueOr(req.LoudnessTargetLufs, old.LoudnessTargetLUFS),
			SkipSilence:              valueOr(req.SkipSilence, old.SkipSilence),
			MaxUploadMB:              valueOr(req.MaxUploadMb, old.MaxUploadMB),
			HistoryRetentionDays:     valueOr(req.HistoryRetentionDays, old.HistoryRetentionDays),
			ImportIntervalMinutes:    valueOr(req.ImportIntervalMinutes, old.ImportIntervalMinutes),
			ImportBatchSize:          valueOr(req.ImportBatchSize, old.ImportBatchSize),
			ImportSettleSeconds:      valueOr(req.ImportSettleSeconds, old.ImportSettleSeconds),
			ListenerRetentionDays:    valueOr(req.ListenerRetentionDays, old.ListenerRetentionDays),
		}
		if next.PortRangeMin >= next.PortRangeMax {
			return badRequest(i18n.ErrPortRangeOrder)
		}
		if err := q.UpdateSettings(ctx, next); err != nil {
			return err
		}
		changes := diff(old, next)
		if len(changes) == 0 {
			return nil
		}
		return audit(ctx, q, c, "settings.update", "settings", "", changes)
	})
	if err != nil {
		return err
	}
	s.settings.Store(&next)
	s.changed()
	return c.JSON(http.StatusOK, toSettings(next))
}

func (s *Server) tlsInfo(selfSigned bool) TlsInfo {
	cert := s.certs.Current()
	leaf := cert.Leaf
	names := append([]string{}, leaf.DNSNames...)
	return TlsInfo{
		SelfSigned:        selfSigned,
		Subject:           leaf.Subject.String(),
		DnsNames:          names,
		NotBefore:         leaf.NotBefore.UTC(),
		NotAfter:          leaf.NotAfter.UTC(),
		FingerprintSha256: utils.Fingerprint(cert),
	}
}

func (s *Server) GetTls(c echo.Context) error {
	stored, _, err := s.store.GetCertificate(c.Request().Context())
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, s.tlsInfo(stored.SelfSigned))
}

func (s *Server) SetTls(c echo.Context) error {
	req, err := decode[SetTlsJSONRequestBody](c)
	if err != nil {
		return err
	}
	cert, err := utils.ParseCertificate([]byte(req.CertificatePem), []byte(req.PrivateKeyPem))
	if err != nil {
		e := badRequest(i18n.ErrCertificate)
		e.details = map[string]any{"reason": err.Error()}
		return e
	}
	s.configMu.Lock()
	defer s.configMu.Unlock()

	ctx := c.Request().Context()
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		err := q.SaveCertificate(ctx, storage.Certificate{CertPEM: req.CertificatePem, KeyPEM: req.PrivateKeyPem})
		if err != nil {
			return err
		}
		return audit(ctx, q, c, "tls.update", "tls", "", map[string]any{"fingerprint_sha256": utils.Fingerprint(&cert)})
	})
	if err != nil {
		return err
	}
	s.certs.Set(cert)
	return c.JSON(http.StatusOK, s.tlsInfo(false))
}

func (s *Server) ListAudit(c echo.Context, params ListAuditParams) error {
	entries, err := s.store.ListAudit(c.Request().Context(), valueOr(params.Before, 0), valueOr(params.Limit, 100))
	if err != nil {
		return err
	}
	items := make([]AuditEntry, 0, len(entries))
	for _, e := range entries {
		items = append(items, AuditEntry{
			Id:           e.ID,
			At:           e.At.UTC(),
			ActorKeyId:   nullableOf(e.ActorKeyID),
			ActorName:    e.ActorName,
			Action:       e.Action,
			ResourceType: e.ResourceType,
			ResourceId:   e.ResourceID,
			Changes:      e.Changes,
		})
	}
	return c.JSON(http.StatusOK, map[string]any{"items": items})
}
