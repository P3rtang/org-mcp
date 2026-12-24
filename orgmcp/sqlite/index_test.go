package sqlite

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/p3rtang/org-mcp/orgmcp"
)

func writeTestOrg(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	// Ensure a distinct, newer mtime than any previous version.
	now := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	return path
}

func loadAndIndex(t *testing.T, ix *Index, path string) *orgmcp.OrgFile {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	of, err := orgmcp.OrgFileFromReader(context.Background(), file).Split()
	if err != nil {
		t.Fatal(err)
	}
	of.SetName(path)
	if err := ix.IndexFile(of); err != nil {
		t.Fatal(err)
	}
	return of
}

func openTestIndex(t *testing.T) *Index {
	t.Helper()
	t.Setenv("ORG_MCP_INDEX_DB", filepath.Join(t.TempDir(), "index.sqlite"))
	ix, err := OpenIndex()
	if err != nil {
		t.Fatal(err)
	}
	if ix == nil {
		t.Fatal("expected an index, got nil (disabled?)")
	}
	t.Cleanup(func() { ix.Close() })
	return ix
}

// exampleItem is one entry of the shared example batch every step of
// TestIndexLifecycle runs against, sequentially and in order.
type exampleItem struct {
	title  string
	status string
	id     int
	tags   []string
}

func (it exampleItem) org() string {
	prop := fmt.Sprintf("* %s %s", it.status, it.title)
	if len(it.tags) > 0 {
		prop += " :" + strings.Join(it.tags, ":") + ":"
	}
	return fmt.Sprintf("%s\n  :PROPERTIES:\n  :ID: %d\n  :END:\n", prop, it.id)
}

func orgContent(items []exampleItem) string {
	var b strings.Builder
	for _, it := range items {
		b.WriteString(it.org())
	}
	return b.String()
}

var exampleItems = []exampleItem{
	{title: "Remember the milk", status: "TODO", id: 111, tags: []string{"memory"}},
	{title: "Buy coffee", status: "DONE", id: 222, tags: []string{"shopping"}},
}

// TestIndexLifecycle runs the whole index story sequentially over one
// batch of example items in one index: index + filtered searches,
// embedding mirroring, a human edit (refresh picks it up, stale
// embeddings are invalidated, removed items disappear), and finally
// the file vanishing from disk.
func TestIndexLifecycle(t *testing.T) {
	ix := openTestIndex(t)
	dir := t.TempDir()
	path := writeTestOrg(t, filepath.Join(dir, "a.org"), orgContent(exampleItems))
	abs, _ := filepath.Abs(path)

	embeddingCount := func() int {
		var n int
		if err := ix.db.QueryRow(`SELECT COUNT(*) FROM embeddings`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Step 1: index the batch and search it by each filter.
	of := loadAndIndex(t, ix, path)

	t.Run("search filters", func(t *testing.T) {
		byTag, err := ix.Search(Query{Tags: []string{"memory"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(byTag.Hits) != 1 || byTag.Hits[0].Uid != "111" || byTag.Hits[0].File != abs {
			t.Errorf("tag search: got %+v, want one hit uid 111 in %s", byTag.Hits, abs)
		}

		byStatus, err := ix.Search(Query{Status: "DONE"})
		if err != nil {
			t.Fatal(err)
		}
		if len(byStatus.Hits) != 1 || byStatus.Hits[0].Uid != "222" {
			t.Errorf("status search: got %+v, want one hit uid 222", byStatus.Hits)
		}

		byText, err := ix.Search(Query{Contains: "coffee"})
		if err != nil {
			t.Fatal(err)
		}
		if len(byText.Hits) != 1 || byText.Hits[0].Uid != "222" {
			t.Errorf("contains search: got %+v, want one hit uid 222", byText.Hits)
		}
	})

	// Step 2: mirror embeddings from a hand-written sibling fixture
	// (storage/invalidation only; no Ollama, no similarity asserts).
	embPath := strings.TrimSuffix(path, ".org") + "_embeddings.json"
	if err := os.WriteFile(embPath, []byte(`{"111":[0.1,0.2,0.3]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ix.IndexEmbeddings(of); err != nil {
		t.Fatal(err)
	}
	if got := embeddingCount(); got != 1 {
		t.Fatalf("expected 1 mirrored embedding, got %d", got)
	}

	// Step 3: a human edits the file on disk — item 111 retitled,
	// item 222 removed entirely. Refresh must pick both up and drop
	// item 111's now-stale embedding.
	edited := []exampleItem{
		{title: "Remember the oat milk", status: "TODO", id: 111, tags: []string{"memory"}},
	}
	writeTestOrg(t, path, orgContent(edited))
	if _, err := ix.Refresh(); err != nil {
		t.Fatal(err)
	}

	t.Run("human edit refreshed", func(t *testing.T) {
		editedHit, err := ix.Search(Query{Contains: "oat milk"})
		if err != nil {
			t.Fatal(err)
		}
		if len(editedHit.Hits) != 1 || editedHit.Hits[0].Uid != "111" {
			t.Errorf("after human edit: got %+v, want uid 111", editedHit.Hits)
		}

		removed, err := ix.Search(Query{Contains: "coffee"})
		if err != nil {
			t.Fatal(err)
		}
		if len(removed.Hits) != 0 {
			t.Errorf("removed item still searchable: %+v", removed.Hits)
		}

		if got := embeddingCount(); got != 0 {
			t.Errorf("expected stale embedding invalidated after edit, got %d rows", got)
		}
	})

	// Step 4: the file vanishes from disk.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	t.Run("missing file excluded", func(t *testing.T) {
		warnings, err := ix.Refresh()
		if err != nil {
			t.Fatal(err)
		}
		if len(warnings) != 1 || !strings.Contains(warnings[0], "missing") {
			t.Errorf("expected one missing-file warning, got %v", warnings)
		}

		result, err := ix.Search(Query{Tags: []string{"memory"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Hits) != 0 {
			t.Errorf("missing file still searchable: %+v", result.Hits)
		}
	})

	// Step 5: prune forgets the missing file entirely; clear then
	// empties whatever remains (here: a reindexed live file).
	t.Run("prune missing and clear", func(t *testing.T) {
		n, err := ix.PruneMissing()
		if err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("expected 1 pruned file, got %d", n)
		}
		var files int
		if err := ix.db.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&files); err != nil {
			t.Fatal(err)
		}
		if files != 0 {
			t.Fatalf("expected empty files registry after prune, got %d rows", files)
		}

		live := writeTestOrg(t, filepath.Join(dir, "b.org"), orgContent(exampleItems))
		loadAndIndex(t, ix, live)
		cleared, err := ix.Clear()
		if err != nil {
			t.Fatal(err)
		}
		if cleared != 1 {
			t.Errorf("expected clear to remove 1 registered file, got %d", cleared)
		}
		if err := ix.db.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&files); err != nil {
			t.Fatal(err)
		}
		if files != 0 {
			t.Errorf("expected no items after clear, got %d rows", files)
		}
	})
}
