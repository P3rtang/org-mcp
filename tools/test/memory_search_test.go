package test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/tools"
)

// search_memory finds items across all indexed files: loading a file
// through the server registers it, a later hand edit is picked up by
// the refresh scan, and a semantic query without embeddings warns
// instead of calling the embedding model.
func TestSearchMemoryTool(t *testing.T) {
	t.Setenv("ORG_MCP_INDEX_DB", filepath.Join(t.TempDir(), "index.sqlite"))

	dir := writeOrgTree(t, map[string]string{
		"one.org": "* TODO Remember the milk :memory:\n  :PROPERTIES:\n  :ID: 111\n  :END:\n",
		"two.org": "* DONE Buy coffee :shopping:\n  :PROPERTIES:\n  :ID: 222\n  :END:\n",
	})
	one := filepath.Join(dir, "one.org")
	two := filepath.Join(dir, "two.org")

	// Loading through the MCP layer registers both files in the index.
	for _, f := range []string{one, two} {
		if _, err := mcp.LoadOrgFile(context.Background(), f); err != nil {
			t.Fatal(err)
		}
	}

	resp, err := tools.SearchMemory.Callback(context.Background(), tools.SearchMemoryInput{
		Tags: []string{"memory"},
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out := joinResp(resp)
	absOne, _ := filepath.Abs(one)
	if !strings.Contains(out, absOne+",111,Remember the milk") {
		t.Errorf("expected memory hit from one.org with FILE column, got:\n%s", out)
	}
	if strings.Contains(out, "Buy coffee") {
		t.Errorf("non-memory item leaked into tagged search:\n%s", out)
	}

	// Hand edit one.org on disk; the next search refreshes it.
	edited := "* TODO Remember the oat milk\n  :PROPERTIES:\n  :ID: 111\n  :END:\n"
	if err := os.WriteFile(one, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(one, future, future); err != nil {
		t.Fatal(err)
	}

	resp, err = tools.SearchMemory.Callback(context.Background(), tools.SearchMemoryInput{
		Contains: "oat milk",
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out = joinResp(resp)
	if !strings.Contains(out, "Remember the oat milk") {
		t.Errorf("hand edit not picked up by search_memory:\n%s", out)
	}

	// Semantic query with no embeddings anywhere: warns, no hits,
	// and never reaches the embedding model.
	resp, err = tools.SearchMemory.Callback(context.Background(), tools.SearchMemoryInput{
		Query: "groceries",
		Tags:  []string{"memory"},
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out = joinResp(resp)
	if !strings.Contains(out, "no indexed candidates have embeddings") {
		t.Errorf("expected missing-embeddings warning, got:\n%s", out)
	}
	if strings.Contains(out, "Remember the oat milk") {
		t.Errorf("semantic search without embeddings should return no hits:\n%s", out)
	}
}
