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
}

// GetSettings reads the settings.
func (q Queries) GetSettings(ctx context.Context) (Settings, error) {
	var s Settings
	err := q.db.QueryRow(ctx,
		`SELECT port_range_min, port_range_max, auth_failure_limit, auth_failure_window_seconds,
		 max_encoders, max_listeners, max_listeners_per_ip
		 FROM settings`).Scan(&s.PortRangeMin, &s.PortRangeMax, &s.AuthFailureLimit, &s.AuthFailureWindowSeconds,
		&s.MaxEncoders, &s.MaxListeners, &s.MaxListenersPerIP)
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
		 max_listeners_per_ip = $7, updated_at = now()`,
		s.PortRangeMin, s.PortRangeMax, s.AuthFailureLimit, s.AuthFailureWindowSeconds,
		s.MaxEncoders, s.MaxListeners, s.MaxListenersPerIP))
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
