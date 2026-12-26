package storage

import (
	"context"
	"errors"
	"time"
)

// Geoip is the MaxMind account and the state of the country database. The
// database itself is read separately.
type Geoip struct {
	AccountID  string
	LicenseKey string
	// BuiltAt is nil without a database.
	BuiltAt      *time.Time
	Version      string
	CheckedAt    *time.Time
	DownloadedAt *time.Time
	LastError    string
}

// GetGeoip reads the configuration; found is false if there is none.
func (q Queries) GetGeoip(ctx context.Context) (g Geoip, found bool, err error) {
	err = mapError(q.db.QueryRow(ctx,
		`SELECT account_id, license_key, built_at, version, checked_at, downloaded_at, last_error FROM geoip`).
		Scan(&g.AccountID, &g.LicenseKey, &g.BuiltAt, &g.Version, &g.CheckedAt, &g.DownloadedAt, &g.LastError))
	if errors.Is(err, ErrNotFound) {
		return Geoip{}, false, nil
	}
	return g, err == nil, err
}

// SetGeoipAccount stores the account. A database stays, but is checked anew.
func (q Queries) SetGeoipAccount(ctx context.Context, accountID, licenseKey string) error {
	_, err := q.db.Exec(ctx,
		`INSERT INTO geoip (account_id, license_key) VALUES ($1, $2)
		 ON CONFLICT (id) DO UPDATE SET account_id = $1, license_key = $2, version = '', last_error = ''`,
		accountID, licenseKey)
	return mapError(err)
}

// DeleteGeoip removes account and database; ErrNotFound if there was none.
func (q Queries) DeleteGeoip(ctx context.Context) error {
	return affected(q.db.Exec(ctx, "DELETE FROM geoip"))
}

// GeoipDatabase returns the stored database, nil if there is none.
func (q Queries) GeoipDatabase(ctx context.Context) ([]byte, error) {
	var data []byte
	err := mapError(q.db.QueryRow(ctx, "SELECT database FROM geoip").Scan(&data))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return data, err
}

// SaveGeoipDatabase stores a download of this account; ErrNotFound if the
// account was changed meanwhile.
func (q Queries) SaveGeoipDatabase(ctx context.Context, account Geoip, data []byte, builtAt time.Time, version string, now time.Time) error {
	return affected(q.db.Exec(ctx,
		`UPDATE geoip SET database = $3, built_at = $4, version = $5, downloaded_at = $6, checked_at = $6,
		 last_error = '' WHERE account_id = $1 AND license_key = $2`,
		account.AccountID, account.LicenseKey, data, builtAt, version, now))
}

// SetGeoipChecked records the outcome of a check without a new database.
func (q Queries) SetGeoipChecked(ctx context.Context, now time.Time, lastError string) error {
	_, err := q.db.Exec(ctx, "UPDATE geoip SET checked_at = $1, last_error = $2", now, lastError)
	return mapError(err)
}

// DropGeoipDatabase removes an outdated database and says why.
func (q Queries) DropGeoipDatabase(ctx context.Context, lastError string) error {
	_, err := q.db.Exec(ctx,
		"UPDATE geoip SET database = NULL, built_at = NULL, version = '', last_error = $1", lastError)
	return mapError(err)
}
