package persistent_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-discord-bot/pkg/postgres"
	"github.com/jackc/pgx/v5"
)

// testPGURLEnv names the database the repository tests run against. They are
// skipped when it is unset, so `go test ./...` needs no database; set it to
// any reachable PostgreSQL 15 database the tests may create schemas in, e.g.
//
//	SENDMEMES_TEST_PG_URL=postgres://postgres:postgres@127.0.0.1:5432/sendmemes?sslmode=disable
const testPGURLEnv = "SENDMEMES_TEST_PG_URL"

// schemaSeq keeps parallel tests' schema names apart: a clock alone repeats on
// platforms with a coarse timer.
var schemaSeq atomic.Int64 //nolint:gochecknoglobals // per-process counter

// newTestDB gives a test its own schema with every migration applied, and
// drops it afterwards. Isolating by schema rather than by database lets the
// tests share one database with a running bot without touching its tables.
func newTestDB(t *testing.T) (*postgres.Postgres, *pgx.Conn) {
	t.Helper()

	base := os.Getenv(testPGURLEnv)
	if base == "" {
		t.Skipf("%s not set; skipping a test that needs PostgreSQL", testPGURLEnv)
	}

	ctx := context.Background()
	schema := fmt.Sprintf("it_%d_%d_%d", time.Now().UnixNano(), os.Getpid(), schemaSeq.Add(1))

	conn, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	if _, err = conn.Exec(ctx, "CREATE SCHEMA "+schema+"; SET search_path TO "+schema); err != nil {
		t.Fatalf("create schema: %v", err)
	}

	t.Cleanup(func() {
		if _, err := conn.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Logf("drop schema %s: %v", schema, err)
		}

		if err := conn.Close(context.Background()); err != nil {
			t.Logf("close: %v", err)
		}
	})

	applyMigrations(t, conn)

	u, err := url.Parse(base)
	if err != nil {
		t.Fatalf("parse %s: %v", testPGURLEnv, err)
	}

	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()

	pg, err := postgres.New(u.String(), postgres.MaxPoolSize(2))
	if err != nil {
		t.Fatalf("postgres.New: %v", err)
	}

	t.Cleanup(pg.Close)

	return pg, conn
}

// applyMigrations runs every up migration in order on conn, whose search_path
// already points at the test schema.
func applyMigrations(t *testing.T, conn *pgx.Conn) {
	t.Helper()

	files, err := filepath.Glob(filepath.Join("..", "..", "..", "migrations", "*.up.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no migrations found (%v)", err)
	}

	sort.Strings(files)

	for _, f := range files {
		raw, readErr := os.ReadFile(f)
		if readErr != nil {
			t.Fatalf("read %s: %v", f, readErr)
		}

		if _, execErr := conn.Exec(context.Background(), string(raw)); execErr != nil {
			t.Fatalf("apply %s: %v", filepath.Base(f), execErr)
		}
	}
}

// mustExec runs seed SQL, failing the test on error.
func mustExec(t *testing.T, conn *pgx.Conn, sql string, args ...any) {
	t.Helper()

	if _, err := conn.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", strings.TrimSpace(sql), err)
	}
}
