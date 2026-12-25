package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/Daries-info/Tonveil/pkg/api/auth"
	"github.com/Daries-info/Tonveil/pkg/storage/storagetest"
)

func TestResetAdmin(t *testing.T) {
	store, cfg := storagetest.New(t)
	getenv := func(name string) string {
		if name == "DB_NAME" {
			return cfg.DBName
		}
		return os.Getenv(name)
	}
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"reset-admin", "-lang", "de"}, getenv, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	lines := strings.Fields(stdout.String())
	secret := lines[len(lines)-1]
	key, err := store.KeyBySecretHash(t.Context(), auth.HashKey(secret))
	if err != nil || key.Role != "admin" || key.ExpiresAt != nil {
		t.Errorf("key: %+v %v", key, err)
	}
	if !strings.Contains(stdout.String(), "Neuer Admin-Schlüssel") {
		t.Errorf("language: %s", stdout.String())
	}
}

func TestUsage(t *testing.T) {
	for name, args := range map[string][]string{
		"no command":      nil,
		"unknown command": {"start"},
		"unknown flag":    {"serve", "-x"},
		"extra argument":  {"serve", "now"},
	} {
		var stderr bytes.Buffer
		code := run(context.Background(), args, func(string) string { return "" }, &bytes.Buffer{}, &stderr)
		if code != 2 || !strings.Contains(stderr.String(), "Usage:") {
			t.Errorf("%s: %d %s", name, code, stderr.String())
		}
	}
	var stderr bytes.Buffer
	run(context.Background(), []string{"serve", "-lang", "fr"}, func(string) string { return "" }, &bytes.Buffer{}, &stderr)
	if !strings.Contains(stderr.String(), `unsupported language "fr"`) {
		t.Errorf("language error: %s", stderr.String())
	}
}
