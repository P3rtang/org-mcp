package test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/mcp"
	orgmcp_types "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/tools"
	"github.com/p3rtang/org-mcp/utils/option"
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

// Pagination: default limit 100 with a truncation warning naming the
// total, offset continues withoutContext, explicit limit 0 lifts the cap.
func TestQueryItemsPagination(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 150; i++ {
		fmt.Fprintf(&b, "* TODO Item %03d\n  :PROPERTIES:\n  :ID: %d\n  :END:\n", i, 1000+i)
	}
	dir := writeOrgTree(t, map[string]string{"many.org": b.String()})
	path := filepath.Join(dir, "many.org")

	query := func(limit option.Option[int], offset int) (string, error) {
		out, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
			Path:   path,
			Items:  []tools.ViewItem{{Depth: option.Some(0)}},
			Limit:  limit,
			Offset: offset,
		}, mcp.FuncOptions{})
		if err != nil {
			return "", err
		}
		return joinResp(out), nil
	}
	rows := func(out string) int {
		lines := strings.Split(strings.TrimSpace(strings.Split(out, "\nWarning:")[0]), "\n")
		return len(lines) - 1 // minus header
	}

	out, err := query(option.None[int](), 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := rows(out); got != 100 {
		t.Errorf("default limit: got %d rows, want 100", got)
	}
	if !strings.Contains(out, "of 150 total") || !strings.Contains(out, "offset=100") {
		t.Errorf("default limit: expected truncation warning with total/offset, got tail:\n%s", out[max(0, len(out)-300):])
	}

	out, err = query(option.None[int](), 100)
	if err != nil {
		t.Fatal(err)
	}
	if got := rows(out); got != 50 {
		t.Errorf("second page: got %d rows, want 50", got)
	}
	if !strings.Contains(out, "Item 149") || strings.Contains(out, "Item 000") {
		t.Errorf("second page should start after Item 099 and include Item 149:\n%s", out[max(0, len(out)-300):])
	}

	out, err = query(option.Some(0), 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := rows(out); got != 150 {
		t.Errorf("explicit limit 0: got %d rows, want 150 (unlimited)", got)
	}

	if _, err := query(option.Some(-1), 0); err == nil || !strings.Contains(err.Error(), "limit must not be negative") {
		t.Errorf("negative limit: expected error, got %v", err)
	}
	if _, err := query(option.None[int](), -1); err == nil || !strings.Contains(err.Error(), "offset must not be negative") {
		t.Errorf("negative offset: expected error, got %v", err)
	}
}

// query_items status matching is case-insensitive, as documented.
func TestQueryItemsStatusCaseInsensitive(t *testing.T) {
	dir := writeOrgTree(t, map[string]string{
		"one.org": "* TODO Remember the milk\n  :PROPERTIES:\n  :ID: 111\n  :END:\n",
	})
	path := filepath.Join(dir, "one.org")

	status := orgmcp_types.RenderStatus("todo")
	resp, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
		Path:  path,
		Items: []tools.ViewItem{{Status: option.Some(status), Depth: option.Some(0)}},
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if out := joinResp(resp); !strings.Contains(out, "Remember the milk") {
		t.Errorf("lowercase status todo should match TODO items, got:\n%s", out)
	}
}
