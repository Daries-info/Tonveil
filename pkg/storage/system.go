package storage

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Settings are the global settings.
type Settings struct {
	PortRangeMin             int `json:"port_range_min"`
	PortRangeMax             int `json:"port_range_max"`
	AuthFailureLimit         int `json:"auth_failure_limit"`
	AuthFailureWindowSeconds int `json:"auth_failure_window_seconds"`
	MaxEncoders              int `json:"max_encoders"`
	MaxListeners             int `json:"max_listeners"`
	MaxListenersPerIP        int `json:"max_listeners_per_ip"`
	// Minimum distance between two plays of a title, per level.
	RotationLowHours    int `json:"rotation_low_hours"`
	RotationMediumHours int `json:"rotation_medium_hours"`
	RotationHighHours   int `json:"rotation_high_hours"`
	// Chance of a title in the draw, per level.
	WeightLow             int  `json:"weight_low"`
	WeightMedium          int  `json:"weight_medium"`
	WeightHigh            int  `json:"weight_high"`
	ArtistDistanceMinutes int  `json:"artist_distance_minutes"`
	LoudnessNormalization bool `json:"loudness_normalization"`
	LoudnessTargetLUFS    int  `json:"loudness_target_lufs"`
	SkipSilence           bool `json:"skip_silence"`
	MaxUploadMB           int  `json:"max_upload_mb"`
	HistoryRetentionDays  int  `json:"history_retention_days"`
	// Import folders: how often they are read (0: on request only), how many
	// files one run takes, and how long a file must stay unchanged.
	ImportIntervalMinutes int `json:"import_interval_minutes"`
	ImportBatchSize       int `json:"import_batch_size"`
	ImportSettleSeconds   int `json:"import_settle_seconds"`
	// How long single listener sessions are kept.
	ListenerRetentionDays int `json:"listener_retention_days"`
}

// GetSettings reads the settings.
func (q Queries) GetSettings(ctx context.Context) (Settings, error) {
	var s Settings
	err := q.db.QueryRow(ctx,
		`SELECT port_range_min, port_range_max, auth_failure_limit, auth_failure_window_seconds,
		 max_encoders, max_listeners, max_listeners_per_ip,
		 rotation_low_hours, rotation_medium_hours, rotation_high_hours, weight_low, weight_medium, weight_high,
		 artist_distance_minutes, loudness_normalization, loudness_target_lufs, skip_silence, max_upload_mb,
		 history_retention_days, import_interval_minutes, import_batch_size, import_settle_seconds,
		 listener_retention_days FROM settings`).Scan(&s.PortRangeMin, &s.PortRangeMax, &s.AuthFailureLimit, &s.AuthFailureWindowSeconds,
		&s.MaxEncoders, &s.MaxListeners, &s.MaxListenersPerIP,
		&s.RotationLowHours, &s.RotationMediumHours, &s.RotationHighHours, &s.WeightLow, &s.WeightMedium, &s.WeightHigh,
		&s.ArtistDistanceMinutes, &s.LoudnessNormalization, &s.LoudnessTargetLUFS, &s.SkipSilence, &s.MaxUploadMB,
		&s.HistoryRetentionDays, &s.ImportIntervalMinutes, &s.ImportBatchSize, &s.ImportSettleSeconds,
		&s.ListenerRetentionDays)
	return s, mapError(err)
}

// LockSettings locks the settings until the end of the transaction.
func (q Queries) LockSettings(ctx context.Context) (Settings, error) {
	if _, err := q.db.Exec(ctx, "SELECT 1 FROM settings FOR UPDATE"); err != nil {
		return Settings{}, mapError(err)
	}
	return q.GetSettings(ctx)
}

// UpdateSettings stores the settings.
func (q Queries) UpdateSettings(ctx context.Context, s Settings) error {
	return affected(q.db.Exec(ctx,
		`UPDATE settings SET port_range_min = $1, port_range_max = $2, auth_failure_limit = $3,
		 auth_failure_window_seconds = $4, max_encoders = $5, max_listeners = $6,
		 max_listeners_per_ip = $7, rotation_low_hours = $8, rotation_medium_hours = $9, rotation_high_hours = $10,
		 weight_low = $11, weight_medium = $12, weight_high = $13, artist_distance_minutes = $14,
		 loudness_normalization = $15, loudness_target_lufs = $16, skip_silence = $17, max_upload_mb = $18,
		 history_retention_days = $19, import_interval_minutes = $20, import_batch_size = $21,
		 import_settle_seconds = $22, listener_retention_days = $23, updated_at = now()`,
		s.PortRangeMin, s.PortRangeMax, s.AuthFailureLimit, s.AuthFailureWindowSeconds,
		s.MaxEncoders, s.MaxListeners, s.MaxListenersPerIP,
		s.RotationLowHours, s.RotationMediumHours, s.RotationHighHours, s.WeightLow, s.WeightMedium, s.WeightHigh,
		s.ArtistDistanceMinutes, s.LoudnessNormalization, s.LoudnessTargetLUFS, s.SkipSilence, s.MaxUploadMB,
		s.HistoryRetentionDays, s.ImportIntervalMinutes, s.ImportBatchSize, s.ImportSettleSeconds, s.ListenerRetentionDays))
}

// Certificate is the stored TLS certificate.
type Certificate struct {
	CertPEM    string
	KeyPEM     string
	SelfSigned bool
}

// GetCertificate reads the certificate; found is false if there is none yet.
func (q Queries) GetCertificate(ctx context.Context) (c Certificate, found bool, err error) {
	err = mapError(q.db.QueryRow(ctx, "SELECT cert_pem, key_pem, self_signed FROM tls_certificate").
		Scan(&c.CertPEM, &c.KeyPEM, &c.SelfSigned))
	if errors.Is(err, ErrNotFound) {
		return Certificate{}, false, nil
	}
	return c, err == nil, err
}

// SaveCertificate replaces the certificate.
func (q Queries) SaveCertificate(ctx context.Context, c Certificate) error {
	_, err := q.db.Exec(ctx,
		`INSERT INTO tls_certificate (cert_pem, key_pem, self_signed) VALUES ($1, $2, $3)
		 ON CONFLICT (id) DO UPDATE SET cert_pem = $1, key_pem = $2, self_signed = $3, updated_at = now()`,
		c.CertPEM, c.KeyPEM, c.SelfSigned)
	return mapError(err)
}

// AuditEntry is one entry of the change log.
type AuditEntry struct {
	ID           int64
	At           time.Time
	ActorKeyID   *uuid.UUID
	ActorName    string
	Action       string
	ResourceType string
	ResourceID   string
	Changes      map[string]any
}

// AddAudit writes an entry, in the same transaction as the change.
func (q Queries) AddAudit(ctx context.Context, e AuditEntry) error {
	if e.Changes == nil {
		e.Changes = map[string]any{}
	}
	changes, err := json.Marshal(e.Changes)
	if err != nil {
		return err
	}
	_, err = q.db.Exec(ctx,
		`INSERT INTO audit_log (actor_key_id, actor_name, action, resource_type, resource_id, changes)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		e.ActorKeyID, e.ActorName, e.Action, e.ResourceType, e.ResourceID, changes)
	return mapError(err)
}

// ListAudit returns entries, newest first. before == 0 starts at the end.
func (q Queries) ListAudit(ctx context.Context, before int64, limit int) ([]AuditEntry, error) {
	rows, err := q.db.Query(ctx,
		`SELECT id, at, actor_key_id, actor_name, action, resource_type, resource_id, changes
		 FROM audit_log WHERE $1::bigint = 0 OR id < $1 ORDER BY id DESC LIMIT $2`, before, limit)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	entries := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var changes []byte
		if err := rows.Scan(&e.ID, &e.At, &e.ActorKeyID, &e.ActorName, &e.Action,
			&e.ResourceType, &e.ResourceID, &changes); err != nil {
			return nil, mapError(err)
		}
		if err := json.Unmarshal(changes, &e.Changes); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, mapError(rows.Err())
}
