package sqlite

import (
	"path/filepath"
	"testing"
)

func TestIndexStoresWorkspaceRoot(t *testing.T) {
	ix := openTestIndex(t)
	workspace := t.TempDir()
	SetWorkspaceRootOverride(workspace)
	t.Cleanup(func() { SetWorkspaceRootOverride("") })

	path := writeTestOrg(t, filepath.Join(t.TempDir(), "tasks.org"), orgContent(exampleItems))
	loadAndIndex(t, ix, path)
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}

	var root string
	if err := ix.db.QueryRow(`SELECT workspace_root FROM files WHERE path = ?`, abs).Scan(&root); err != nil {
		t.Fatal(err)
	}
	if root != workspace {
		t.Errorf("workspace_root = %q, want %q", root, workspace)
	}
}
