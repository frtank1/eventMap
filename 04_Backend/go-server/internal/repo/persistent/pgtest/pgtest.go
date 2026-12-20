// Package pgtest gives each integration test its own PostgreSQL schema, migrated by the real
// goose migrations. TEST_DATABASE_URL points at any PostgreSQL (CI service, local server);
// without it the integration tests are skipped, never faked.
package pgtest

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/frtank1/eventmap/backend/migrations"
	"github.com/frtank1/eventmap/backend/pkg/postgres"
)

// Pool returns a pool bound to a fresh schema at SchemaVersion; the schema is dropped afterwards.
func Pool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL is not set: integration test skipped")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	schema := "it_" + strings.ToLower(rand.Text())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	pool, err := postgres.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := postgres.Prepare(ctx, pool, migrations.FS); err != nil {
		t.Fatal(err)
	}
	return pool
}
