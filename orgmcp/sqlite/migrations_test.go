package sqlite

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

func hasEmbeddingsMethodColumn(t *testing.T, db *sql.DB) bool {
	t.Helper()
	rows, err := db.Query(`PRAGMA table_info(embeddings)`)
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
		if name == "method" {
			return true
		}
	}
	return false
}

func hasFilesColumn(t *testing.T, db *sql.DB, column string) bool {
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
		if name == column {
			return true
		}
	}
	return false
}

func hasProjectColumn(t *testing.T, db *sql.DB) bool {
	return hasFilesColumn(t, db, "project")
}

func hasWorkspaceRootColumn(t *testing.T, db *sql.DB) bool {
	return hasFilesColumn(t, db, "workspace_root")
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

	if !hasProjectColumn(t, ix.db) || !hasWorkspaceRootColumn(t, ix.db) {
		t.Fatal("expected project and workspace_root columns after open-time migration up")
	}
	if applied, total, err := ix.MigrationStatus(); err != nil || applied != 3 || total != 3 {
		t.Fatalf("after up: applied=%d total=%d err=%v, want 3/3", applied, total, err)
	}
	if !hasEmbeddingsMethodColumn(t, ix.db) {
		t.Fatal("expected embeddings.method column after migration up")
	}

	version, err := ix.MigrateDown()
	if err != nil {
		t.Fatal(err)
	}
	if version != "0003_files_workspace_root" {
		t.Errorf("rolled back %q, want 0003_files_workspace_root", version)
	}
	if hasWorkspaceRootColumn(t, ix.db) {
		t.Error("workspace_root column still present after migration down")
	}

	version, err = ix.MigrateDown()
	if err != nil {
		t.Fatal(err)
	}
	if version != "0002_embeddings_method" {
		t.Errorf("rolled back %q, want 0002_embeddings_method", version)
	}
	if hasEmbeddingsMethodColumn(t, ix.db) {
		t.Error("embeddings.method column still present after migration down")
	}

	version, err = ix.MigrateDown()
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
	if n != 3 {
		t.Errorf("expected 3 migrations re-applied, got %d", n)
	}
	if !hasEmbeddingsMethodColumn(t, ix.db) {
		t.Error("embeddings.method column missing after migration up again")
	}
	if !hasProjectColumn(t, ix.db) || !hasWorkspaceRootColumn(t, ix.db) {
		t.Error("project/workspace_root columns missing after migration up again")
	}
}
