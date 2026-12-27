// Package storagetest gives every test its own empty database.
package storagetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/utils"
)

// New creates a temporary database and removes it after the test. It fails
// without a database, so missing coverage never looks like success.
func New(t *testing.T) (*storage.Store, utils.Config) {
	t.Helper()
	return create(t, false)
}

// NewRestricted is New with a database that belongs to a role without superuser
// rights, as the db-setup service of the compose file leaves it.
func NewRestricted(t *testing.T) (*storage.Store, utils.Config) {
	t.Helper()
	return create(t, true)
}

func create(t *testing.T, restricted bool) (*storage.Store, utils.Config) {
	t.Helper()
	cfg, err := utils.LoadConfig(os.Getenv)
	if err != nil {
		t.Fatalf("tests need a database (see docker-compose.dev.yml): %v", err)
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(ctx) })

	suffix := make([]byte, 8)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	cfg.DBName = "tonveil_test_" + hex.EncodeToString(suffix)
	statement := "CREATE DATABASE " + cfg.DBName
	if restricted {
		// Removed after the database: cleanups run in reverse order.
		cfg.DBUser, cfg.DBPassword = cfg.DBName+"_app", hex.EncodeToString(suffix)
		if _, err := admin.Exec(ctx, "CREATE ROLE "+cfg.DBUser+" LOGIN CREATEDB PASSWORD '"+cfg.DBPassword+"'"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := admin.Exec(ctx, "DROP ROLE "+cfg.DBUser); err != nil {
				t.Error(err)
			}
		})
		statement += " OWNER " + cfg.DBUser
	}
	if _, err := admin.Exec(ctx, statement); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+cfg.DBName+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})

	store, err := storage.Open(ctx, cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return store, cfg
}
