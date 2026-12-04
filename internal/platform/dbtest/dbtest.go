// Package dbtest gives integration tests their own migrated Postgres schema.
package dbtest

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// New returns a pool whose search_path is a fresh schema with every migration
// in db/migrations applied. The schema is dropped when the test ends, so tests
// never touch the dev tables and can run in parallel.
//
// Without TEST_DATABASE_URL the test is skipped; make test sets it.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		// CI must run them: a silent skip there would look like a pass.
		if os.Getenv("CI") != "" {
			t.Fatal("TEST_DATABASE_URL is not set in CI")
		}
		t.Skip("TEST_DATABASE_URL is not set: skipping integration test (make test sets it)")
	}

	// Not t.Context(): it is cancelled before cleanups run, and the schema
	// must still be dropped.
	ctx := context.Background()
	schema := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")

	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatalf("dbtest: connect: %v", err)
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("dbtest: create schema: %v", err)
	}
	t.Cleanup(func() {
		conn, err := pgx.Connect(ctx, url)
		if err != nil {
			t.Errorf("dbtest: connect for cleanup: %v", err)
			return
		}
		defer conn.Close(ctx)
		if _, err := conn.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Errorf("dbtest: drop schema %s: %v", schema, err)
		}
	})

	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("dbtest: parse TEST_DATABASE_URL: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("dbtest: open pool: %v", err)
	}
	t.Cleanup(pool.Close) // runs before the schema is dropped (cleanups are LIFO)

	for _, m := range upMigrations(t) {
		if _, err := pool.Exec(ctx, m.up); err != nil {
			t.Fatalf("dbtest: migration %s: %v", m.name, err)
		}
	}
	return pool
}

type migration struct{ name, up string }

// upMigrations returns the "-- +goose Up" section of each migration file, in
// file name order (Glob sorts), which is the order goose applies them.
func upMigrations(t testing.TB) []migration {
	t.Helper()
	_, self, _, _ := runtime.Caller(0)
	files, err := filepath.Glob(filepath.Join(filepath.Dir(self), "..", "..", "..", "db", "migrations", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("dbtest: no migrations found (%v)", err)
	}

	ups := make([]migration, 0, len(files))
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("dbtest: read %s: %v", f, err)
		}
		_, rest, ok := strings.Cut(string(raw), "-- +goose Up")
		if !ok {
			t.Fatalf("dbtest: %s has no -- +goose Up section", f)
		}
		up, _, _ := strings.Cut(rest, "-- +goose Down")
		ups = append(ups, migration{name: filepath.Base(f), up: up})
	}
	return ups
}
