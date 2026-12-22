package test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/mcp"
	orgmcp_types "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/tools"
)

// Input validation that used to fail silently (or be masked by
// unrelated errors): empty/blank semantic queries, negative top_n,
// lowercase statuses, and an empty query_items filter list.
func TestValidationErrors(t *testing.T) {
	ctx := context.Background()
	opts := mcp.FuncOptions{}

	// vector_search: empty and whitespace-only queries are errors, and
	// the error must come before any embeddings-file lookup.
	for _, q := range []string{"", "   "} {
		if _, err := tools.VectorSearch.Callback(ctx, tools.VectorSearchInput{Query: q, Path: filepath.Join(t.TempDir(), "nope.org")}, opts); err == nil || !strings.Contains(err.Error(), "query must not be empty") {
			t.Errorf("vector_search query %q: expected empty-query error, got %v", q, err)
		}
	}
	if _, err := tools.VectorSearch.Callback(ctx, tools.VectorSearchInput{Query: "x", TopN: -1}, opts); err == nil || !strings.Contains(err.Error(), "top_n must not be negative") {
		t.Errorf("vector_search top_n=-1: expected top_n error, got %v", err)
	}

	// search_memory: negative top_n and blank query are errors
	// (validated before the index is opened, so this also holds with
	// the index disabled by TestMain).
	if _, err := tools.SearchMemory.Callback(ctx, tools.SearchMemoryInput{TopN: -2}, opts); err == nil || !strings.Contains(err.Error(), "top_n must not be negative") {
		t.Errorf("search_memory top_n=-2: expected top_n error, got %v", err)
	}
	if _, err := tools.SearchMemory.Callback(ctx, tools.SearchMemoryInput{Query: "  "}, opts); err == nil || !strings.Contains(err.Error(), "query must not be blank") {
		t.Errorf("search_memory blank query: expected blank-query error, got %v", err)
	}

	// query_items: an empty filter list is an error, not a silent
	// header-only result.
	if _, err := tools.ViewTool.Callback(ctx, tools.ViewInput{Items: nil}, opts); err == nil || !strings.Contains(err.Error(), "at least one filter") {
		t.Errorf("query_items empty items: expected filter error, got %v", err)
	}
}

// query_items status matching is case-insensitive, as documented.
func TestQueryItemsStatusCaseInsensitive(t *testing.T) {
	dir := writeOrgTree(t, map[string]string{
		"one.org": "* TODO Remember the milk\n  :PROPERTIES:\n  :ID: 111\n  :END:\n",
	})
	path := filepath.Join(dir, "one.org")

	status := orgmcp_types.RenderStatus("todo")
	depth := 0
	resp, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
		Path:  path,
		Items: []tools.ViewItem{{Status: &status, Depth: &depth}},
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if out := joinResp(resp); !strings.Contains(out, "Remember the milk") {
		t.Errorf("lowercase status todo should match TODO items, got:\n%s", out)
	}
}
