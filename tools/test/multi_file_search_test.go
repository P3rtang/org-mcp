package test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/tools"
	"github.com/p3rtang/org-mcp/utils/option"
)

// writeOrgTree materializes a declarative org file tree into a fresh
// temp directory: keys are slash-separated paths relative to the
// tree root, values are file contents. It returns the tree root.
// A temp tree (rather than a checked-in fixture directory) because
// query_items writes files back to disk.
func writeOrgTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func todoHeader(title string, id int) string {
	return fmt.Sprintf("* TODO %s\n  :PROPERTIES:\n  :ID: %d\n  :END:\n", title, id)
}

func joinResp(resp []any) string {
	parts := make([]string, len(resp))
	for i, r := range resp {
		parts[i] = fmt.Sprint(r)
	}
	return strings.Join(parts, "\n")
}

func todoItem() tools.ViewItem {
	return tools.ViewItem{Status: option.Some(RenderStatus(orgmcp.Todo)), Depth: option.Some(0)}
}

// Two files with colliding UIDs: both rows must survive, distinguished
// by the auto-added FILE column.
func TestQueryItemsMultipleFiles(t *testing.T) {
	dir := writeOrgTree(t, map[string]string{
		"one.org": todoHeader("First task", 111),
		"two.org": todoHeader("Second task", 111),
	})

	resp, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
		Items: []tools.ViewItem{todoItem()},
		Paths: []string{filepath.Join(dir, "one.org"), filepath.Join(dir, "two.org")},
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}

	out := joinResp(resp)
	for _, want := range []string{
		"FILE,UID,PREVIEW",
		filepath.Join(dir, "one.org") + ",111,First task",
		filepath.Join(dir, "two.org") + ",111,Second task",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

// A directory entry is searched recursively for *.org files; hidden
// directories, node_modules, and non-org files are skipped.
func TestQueryItemsDirectoryEntry(t *testing.T) {
	dir := writeOrgTree(t, map[string]string{
		"root.org":           todoHeader("Root task", 111),
		"sub/nested.org":     todoHeader("Nested task", 222),
		"sub/notes.txt":      todoHeader("Text task", 333),
		".git/hidden.org":    todoHeader("Hidden task", 444),
		"node_modules/x.org": todoHeader("Dep task", 555),
	})

	resp, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
		Items: []tools.ViewItem{todoItem()},
		Paths: []string{dir},
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}

	out := joinResp(resp)
	for _, want := range []string{"Root task", "Nested task"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"Text task", "Hidden task", "Dep task"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("output should not contain %q:\n%s", unwanted, out)
		}
	}
}

// A missing entry in a multi-file search is skipped with a warning,
// not a hard error.
func TestQueryItemsSkipsMissingEntry(t *testing.T) {
	dir := writeOrgTree(t, map[string]string{
		"one.org": todoHeader("First task", 111),
	})
	one := filepath.Join(dir, "one.org")
	missing := filepath.Join(dir, "missing.org")

	resp, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
		Items: []tools.ViewItem{todoItem()},
		Paths: []string{one, missing},
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}

	out := joinResp(resp)
	if !strings.Contains(out, "First task") {
		t.Errorf("output missing the good file's row:\n%s", out)
	}
	if !strings.Contains(out, "Warning: skipped "+missing) {
		t.Errorf("output missing a skip warning for %s:\n%s", missing, out)
	}
}

// With nothing searchable (no embeddings files), multi-file vector
// search errors before any embedding request, still pointing at
// regenerate_embeddings.
func TestVectorSearchMultipleFilesMissingEmbeddings(t *testing.T) {
	dir := writeOrgTree(t, map[string]string{
		"one.org": "* Only header\n",
		"two.org": "* Other header\n",
	})

	_, err := tools.VectorSearch.Callback(context.Background(), tools.VectorSearchInput{
		Query: "anything",
		Paths: []string{filepath.Join(dir, "one.org"), filepath.Join(dir, "two.org")},
	}, mcp.FuncOptions{})
	if err == nil {
		t.Fatal("expected an error when no embeddings files exist, got nil")
	}
	if !strings.Contains(err.Error(), "regenerate_embeddings") {
		t.Errorf("error should point at regenerate_embeddings, got: %v", err)
	}
}
