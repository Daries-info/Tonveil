// Package utils holds building blocks several packages need.
package utils

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// MinAdminKeyLength is the minimum length of ADMIN_API_KEY.
const MinAdminKeyLength = 32

// ErrConfig is the kind of every configuration error.
var ErrConfig = errors.New("invalid configuration")

// Config holds the startup settings. Everything else is set through the API.
type Config struct {
	Lang       i18n.Lang
	DBPort     int
	DBName     string
	DBUser     string
	DBPassword string
	APIPort    int
	AdminKey   string
	// Bind is the address the ports listen on (empty = all).
	Bind string
	// MediaDir holds all storage locations, CacheDir local copies of titles.
	MediaDir string
	CacheDir string
	// BackupDir holds the folder targets of the backup.
	BackupDir string
}

// LoadLanguage picks the system language: the command line wins over
// TONVEIL_LANG, without both it is English.
func LoadLanguage(flag string, getenv func(string) string) (i18n.Lang, error) {
	value := flag
	if value == "" {
		value = getenv("TONVEIL_LANG")
	}
	lang, ok := i18n.Parse(value)
	if !ok {
		return lang, i18n.NewError(ErrConfig, i18n.CfgLanguage, value)
	}
	return lang, nil
}

// LoadConfig reads the settings from the environment.
func LoadConfig(getenv func(string) string) (Config, error) {
	c := Config{
		Lang:       i18n.Default,
		DBName:     orDefault(getenv("DB_NAME"), "tonveil"),
		DBUser:     orDefault(getenv("DB_USER"), "tonveil"),
		DBPassword: getenv("DB_PASSWORD"),
		AdminKey:   getenv("ADMIN_API_KEY"),
		MediaDir:   orDefault(getenv("MEDIA_DIR"), "/media"),
		CacheDir:   orDefault(getenv("CACHE_DIR"), "/cache"),
		BackupDir:  orDefault(getenv("BACKUP_DIR"), "/backup"),
	}
	var err error
	if c.DBPort, err = port("DB_PORT", getenv, 5432); err != nil {
		return c, err
	}
	if c.APIPort, err = port("API_PORT", getenv, 9443); err != nil {
		return c, err
	}
	if c.DBPassword == "" {
		return c, i18n.NewError(ErrConfig, i18n.CfgDBPassword)
	}
	if c.AdminKey != "" && len(c.AdminKey) < MinAdminKeyLength {
		return c, i18n.NewError(ErrConfig, i18n.CfgAdminKeyShort, MinAdminKeyLength)
	}
	return c, nil
}

// DSN is the connection string. The database is only reachable on 127.0.0.1.
func (c Config) DSN() string {
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(c.DBUser, c.DBPassword),
		Host:     fmt.Sprintf("127.0.0.1:%d", c.DBPort),
		Path:     "/" + c.DBName,
		RawQuery: "sslmode=disable",
	}
	return u.String()
}

func orDefault(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

func port(name string, getenv func(string) string, fallback int) (int, error) {
	v := getenv(name)
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 65535 {
		return 0, i18n.NewError(ErrConfig, i18n.CfgInvalidPort, name, v)
	}
	return n, nil
}
