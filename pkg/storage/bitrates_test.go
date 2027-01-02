package storage_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/Daries-info/Tonveil/pkg/storage/storagetest"
)

// Streams which offered all bitrates get the low ones too, others keep their
// choice; the way back leaves every stream with at least one.
func TestUpgradeListenerBitrates(t *testing.T) {
	store, cfg := storagetest.New(t)
	ctx := t.Context()
	all, some := newStream(t, store), newStream(t, store)
	pool, err := pgxpool.New(ctx, cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	set := func(id any, bitrates []int) {
		t.Helper()
		if _, err := pool.Exec(ctx, "UPDATE streams SET listener_bitrates = $2 WHERE id = $1", id, bitrates); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(step, wantAll, wantSome string) {
		t.Helper()
		for id, want := range map[any]string{all.ID: wantAll, some.ID: wantSome} {
			var got []int
			if err := pool.QueryRow(ctx, "SELECT listener_bitrates FROM streams WHERE id = $1", id).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(got) != want {
				t.Errorf("%s: %v, want %s", step, got, want)
			}
		}
	}

	if _, err := provider.DownTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	set(some.ID, []int{128, 320})
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	expect("upgrade", "[64 96 128 192 256 320]", "[128 320]")

	set(some.ID, []int{64})
	if _, err := provider.DownTo(ctx, 8); err != nil {
		t.Fatal(err)
	}
	expect("downgrade", "[128 192 256 320]", "[128]")
}
