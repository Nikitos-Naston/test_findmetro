package database

import (
	"context"
	"embed"
	"fmt"
	"path"
	"sort"
	"strings"

	"metrofind/internal/pg"
)

//go:embed migrations/*.up.sql
var migrationsFS embed.FS

func ApplyMigrations(ctx context.Context, pool *pg.Pool) error {
	if _, err := pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`); err != nil {
		return fmt.Errorf("create migration table: %w", err)
	}

	entries, err := migrationsFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("read embedded migrations: %w", err)
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".up.sql") {
			files = append(files, entry.Name())
		}
	}
	sort.Strings(files)

	for _, file := range files {
		result, err := pool.Query(ctx, "SELECT 1 FROM schema_migrations WHERE version = "+pg.Quote(file)+" LIMIT 1")
		if err != nil {
			return fmt.Errorf("check migration %s: %w", file, err)
		}
		if len(result.Rows) > 0 {
			continue
		}
		sqlBytes, err := migrationsFS.ReadFile(path.Join("migrations", file))
		if err != nil {
			return fmt.Errorf("read migration %s: %w", file, err)
		}

		err = pool.WithTx(ctx, func(conn *pg.Conn) error {
			if _, err := conn.Query(ctx, string(sqlBytes)); err != nil {
				return err
			}
			_, err := conn.Query(ctx, "INSERT INTO schema_migrations (version) VALUES ("+pg.Quote(file)+")")
			return err
		})
		if err != nil {
			return fmt.Errorf("apply migration %s: %w", file, err)
		}
	}
	return nil
}
