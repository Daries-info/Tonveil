package utils

import (
	"errors"
	"strings"
	"testing"

	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestLoadConfig(t *testing.T) {
	cfg, err := LoadConfig(env(map[string]string{"DB_PASSWORD": "p@ss:/word"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBPort != 5432 || cfg.APIPort != 9443 || cfg.DBName != "tonveil" {
		t.Errorf("defaults: %+v", cfg)
	}
	if !strings.Contains(cfg.DSN(), "@127.0.0.1:5432/tonveil") {
		t.Errorf("DSN: %s", cfg.DSN())
	}

	for name, values := range map[string]map[string]string{
		"no password":     {},
		"short admin key": {"DB_PASSWORD": "p", "ADMIN_API_KEY": "short"},
		"bad port":        {"DB_PASSWORD": "p", "API_PORT": "70000"},
	} {
		if _, err := LoadConfig(env(values)); !errors.Is(err, ErrConfig) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLoadLanguage(t *testing.T) {
	for _, c := range []struct {
		flag, env string
		want      i18n.Lang
	}{{"", "", i18n.EN}, {"", "de", i18n.DE}, {"en", "de", i18n.EN}} {
		got, err := LoadLanguage(c.flag, env(map[string]string{"TONVEIL_LANG": c.env}))
		if err != nil || got != c.want {
			t.Errorf("flag %q env %q: %q %v", c.flag, c.env, got, err)
		}
	}
	if _, err := LoadLanguage("fr", env(nil)); !errors.Is(err, ErrConfig) {
		t.Errorf("fr: %v", err)
	}
}
