// Package postgres opens the PostgreSQL pool and keeps the schema in step.
//
// Schema ownership, so the Go and Kotlin servers can share one database during the switch:
//   - a database that Flyway (the Kotlin server) migrated stays Flyway's: the Go server only
//     checks that its version is the one these queries expect, and never changes the schema;
//   - `app -adopt-flyway` hands such a database over to goose once, after the switch;
//   - a fresh database, or one already adopted, is migrated by goose at start.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

// SchemaVersion is the newest migration these queries are written for (Flyway V18).
const SchemaVersion = 18

// Open connects with the Kotlin pool's settings: at most 6 connections, none kept idle for long,
// so a serverless database (Neon Free) can scale to zero between visits.
func Open(ctx context.Context, url string, tracer ...pgx.QueryTracer) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errors.New("database url: cannot parse")
	}
	cfg.MaxConns = 6
	cfg.MinConns = 0
	cfg.MaxConnIdleTime = 2 * time.Minute
	if len(tracer) > 0 {
		cfg.ConnConfig.Tracer = tracer[0]
	}
	return pgxpool.NewWithConfig(ctx, cfg)
}

func tableExists(ctx context.Context, pool *pgxpool.Pool, name string) (bool, error) {
	var ok bool
	err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, name).Scan(&ok)
	return ok, err
}

func gooseDB(pool *pgxpool.Pool, migrations fs.FS) (*sql.DB, error) {
	goose.SetBaseFS(migrations)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		return nil, err
	}
	return stdlib.OpenDBFromPool(pool), nil
}

// Prepare brings the schema to SchemaVersion, or checks that Flyway already did.
func Prepare(ctx context.Context, pool *pgxpool.Pool, migrations fs.FS) error {
	hasGoose, err := tableExists(ctx, pool, "goose_db_version")
	if err != nil {
		return fmt.Errorf("schema check: %w", err)
	}
	hasFlyway, err := tableExists(ctx, pool, "flyway_schema_history")
	if err != nil {
		return fmt.Errorf("schema check: %w", err)
	}
	if hasFlyway && !hasGoose {
		var v int
		err := pool.QueryRow(ctx, `SELECT COALESCE(MAX(CAST(version AS INT)), 0) FROM flyway_schema_history
			WHERE success AND version ~ '^[0-9]+$'`).Scan(&v)
		if err != nil {
			return fmt.Errorf("flyway version: %w", err)
		}
		if v != SchemaVersion {
			return fmt.Errorf("schema is Flyway V%d, this server expects V%d: deploy the matching Kotlin migrations first", v, SchemaVersion)
		}
		slog.Info("schema owned by Flyway (Kotlin server); not migrating", "version", v)
		return nil
	}
	sqlDB, err := gooseDB(pool, migrations)
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }()
	if err := goose.UpContext(ctx, sqlDB, "."); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	v, err := goose.GetDBVersionContext(ctx, sqlDB)
	if err != nil {
		return err
	}
	slog.Info("schema migrated by goose", "version", v)
	return nil
}

// AdoptFlyway records V1..V18 as applied in goose's table, for a database Flyway migrated.
// Run it once, after the Kotlin server is switched off. It never changes the schema itself.
func AdoptFlyway(ctx context.Context, pool *pgxpool.Pool, migrations fs.FS) error {
	var v int
	if err := pool.QueryRow(ctx, `SELECT COALESCE(MAX(CAST(version AS INT)), 0) FROM flyway_schema_history
		WHERE success AND version ~ '^[0-9]+$'`).Scan(&v); err != nil {
		return fmt.Errorf("no Flyway history: %w", err)
	}
	if v != SchemaVersion {
		return fmt.Errorf("flyway is at V%d, expected V%d", v, SchemaVersion)
	}
	sqlDB, err := gooseDB(pool, migrations)
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }()
	if _, err := goose.EnsureDBVersionContext(ctx, sqlDB); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM goose_db_version WHERE version_id > 0`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return errors.New("goose history is not empty; already adopted")
		}
		for i := 1; i <= SchemaVersion; i++ {
			if _, err := tx.Exec(ctx, `INSERT INTO goose_db_version (version_id, is_applied) VALUES ($1, true)`, i); err != nil {
				return err
			}
		}
		return nil
	})
}
