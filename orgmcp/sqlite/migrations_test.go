package sqlite

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

func hasProjectColumn(t *testing.T, db *sql.DB) bool {
	t.Helper()
	rows, err := db.Query(`PRAGMA table_info(files)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		if name == "project" {
			return true
		}
	}
	return false
}

// An old-shape database (files without project) is migrated up on
// open, can be rolled back down, and migrated up again.
func TestMigrationsUpDownUp(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "old-index.sqlite")

	old, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`CREATE TABLE files (
		path TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		mtime INTEGER NOT NULL,
		size INTEGER NOT NULL,
		missing INTEGER NOT NULL DEFAULT 0,
		indexed_at INTEGER NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ORG_MCP_INDEX_DB", dbPath)
	ix, err := OpenIndex()
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()

	if !hasProjectColumn(t, ix.db) {
		t.Fatal("expected project column after open-time migration up")
	}
	if applied, total, err := ix.MigrationStatus(); err != nil || applied != 1 || total != 1 {
		t.Fatalf("after up: applied=%d total=%d err=%v, want 1/1", applied, total, err)
	}

	version, err := ix.MigrateDown()
	if err != nil {
		t.Fatal(err)
	}
	if version != "0001_files_project" {
		t.Errorf("rolled back %q, want 0001_files_project", version)
	}
	if hasProjectColumn(t, ix.db) {
		t.Error("project column still present after migration down")
	}

	n, err := ix.Migrate()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("expected 1 migration re-applied, got %d", n)
	}
	if !hasProjectColumn(t, ix.db) {
		t.Error("project column missing after migration up again")
	}
}
