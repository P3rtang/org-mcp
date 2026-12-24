package sqlite

import (
	"database/sql"
	"embed"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Migration scripts, applied in filename order by applyMigrations.
// Naming: NNNN_snake_case.up.sql / NNNN_snake_case.down.sql — every
// migration is a reversible pair; the down script undoes exactly what
// the up script did (MigrateDown / `org-mcp migrate-index down`).
// A migration is recorded in schema_migrations the moment its up
// script commits and removed when its down script commits. Fresh
// databases get the current schema.sql directly and are stamped with
// every migration as already applied (see stampMigrations).
//
//go:embed indexdb/migrations/*.sql
var migrationFS embed.FS

// migrationNames lists migration versions (file base names without
// the .up.sql suffix) in apply order.
func migrationNames() ([]string, error) {
	entries, err := migrationFS.ReadDir("indexdb/migrations")
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".up.sql") {
			names = append(names, strings.TrimSuffix(e.Name(), ".up.sql"))
		}
	}
	sort.Strings(names)
	return names, nil
}

// applyMigrations creates the tracking table and applies every
// migration not yet recorded, each in its own transaction. It returns
// how many migrations were newly applied. Fresh databases never reach
// this (OpenIndex stamps them instead, since schema.sql already
// includes every migration's effect).
func applyMigrations(db *sql.DB) (int, error) {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY,
		applied_at INTEGER NOT NULL
	)`); err != nil {
		return 0, err
	}

	applied := map[string]bool{}
	rows, err := db.Query(`SELECT version FROM schema_migrations`)
	if err != nil {
		return 0, err
	}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return 0, err
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	names, err := migrationNames()
	if err != nil {
		return 0, err
	}

	count := 0
	for _, name := range names {
		if applied[name] {
			continue
		}
		script, err := migrationFS.ReadFile("indexdb/migrations/" + name + ".up.sql")
		if err != nil {
			return count, err
		}
		tx, err := db.Begin()
		if err != nil {
			return count, err
		}
		if _, err := tx.Exec(string(script)); err != nil {
			tx.Rollback()
			return count, fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`, name, time.Now().UnixNano()); err != nil {
			tx.Rollback()
			return count, fmt.Errorf("migration %s: record: %w", name, err)
		}
		if err := tx.Commit(); err != nil {
			return count, fmt.Errorf("migration %s: %w", name, err)
		}
		count++
	}
	return count, nil
}

// stampMigrations records every migration as applied without running
// it. Used for fresh databases, whose schema.sql already includes all
// migrations' effects.
func stampMigrations(db *sql.DB) error {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY,
		applied_at INTEGER NOT NULL
	)`); err != nil {
		return err
	}
	names, err := migrationNames()
	if err != nil {
		return err
	}
	now := time.Now().UnixNano()
	for _, name := range names {
		if _, err := db.Exec(`INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (?, ?)`, name, now); err != nil {
			return err
		}
	}
	return nil
}

// Migrate applies any pending migrations and returns how many were
// newly applied. OpenIndex already runs migrations on open; this is
// for the migrate-index CLI to report/force convergence explicitly.
func (ix *Index) Migrate() (int, error) {
	if ix == nil {
		return 0, fmt.Errorf("index is disabled")
	}
	return applyMigrations(ix.db)
}

// rollbackLatestMigration runs the down script of the most recently
// applied migration and removes its record, in one transaction.
func rollbackLatestMigration(db *sql.DB) (string, error) {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY,
		applied_at INTEGER NOT NULL
	)`); err != nil {
		return "", err
	}
	var version string
	err := db.QueryRow(`SELECT version FROM schema_migrations ORDER BY version DESC LIMIT 1`).Scan(&version)
	if err == sql.ErrNoRows {
		return "", fmt.Errorf("no applied migrations to roll back")
	}
	if err != nil {
		return "", err
	}
	script, err := migrationFS.ReadFile("indexdb/migrations/" + version + ".down.sql")
	if err != nil {
		return "", fmt.Errorf("migration %s: no down script: %w", version, err)
	}
	tx, err := db.Begin()
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(string(script)); err != nil {
		tx.Rollback()
		return "", fmt.Errorf("migration %s down: %w", version, err)
	}
	if _, err := tx.Exec(`DELETE FROM schema_migrations WHERE version = ?`, version); err != nil {
		tx.Rollback()
		return "", fmt.Errorf("migration %s down: record: %w", version, err)
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("migration %s down: %w", version, err)
	}
	return version, nil
}

// MigrateDown rolls back the most recently applied migration and
// returns its version.
func (ix *Index) MigrateDown() (string, error) {
	if ix == nil {
		return "", fmt.Errorf("index is disabled")
	}
	return rollbackLatestMigration(ix.db)
}

// MigrationStatus returns how many migrations are recorded as applied
// and how many exist.
func (ix *Index) MigrationStatus() (applied int, total int, err error) {
	if ix == nil {
		return 0, 0, fmt.Errorf("index is disabled")
	}
	names, err := migrationNames()
	if err != nil {
		return 0, 0, err
	}
	var count int64
	rowErr := ix.db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&count)
	if rowErr != nil {
		return 0, len(names), rowErr
	}
	return int(count), len(names), nil
}
