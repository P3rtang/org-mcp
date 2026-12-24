package test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/tools"
)

func TestQueryItemsDirectoryIncludesMarkdownFiles(t *testing.T) {
	dir := writeOrgTree(t, map[string]string{
		"one.org":             "* TODO Org task\n  :PROPERTIES:\n  :ID: 111\n  :END:\n",
		"two.md":              "# TODO Markdown task <!-- ID: 222 -->\n\nBody.\n",
		"sub/three.markdown":  "# TODO Nested Markdown <!-- ID: 333 -->\n",
		"sub/notes.txt":       "# TODO Ignored text\n",
		".hidden/hidden.md":   "# TODO Hidden markdown <!-- ID: 444 -->\n",
		"node_modules/dep.md": "# TODO Dependency markdown <!-- ID: 555 -->\n",
	})

	resp, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
		Items: []tools.ViewItem{todoItem()},
		Paths: []string{dir},
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatalf("query_items directory: %v", err)
	}
	out := joinResp(resp)
	for _, want := range []string{"Org task", "Markdown task", "Nested Markdown"} {
		if !strings.Contains(out, want) {
			t.Errorf("directory search missing %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"Ignored text", "Hidden markdown", "Dependency markdown"} {
		if strings.Contains(out, unwanted) {
			t.Errorf("directory search should exclude %q:\n%s", unwanted, out)
		}
	}
}

func TestToolsResolveRelativePathsAgainstWorkspace(t *testing.T) {
	workspace := writeOrgTree(t, map[string]string{
		"notes.md":    "# TODO Workspace task <!-- ID: 12345 -->\n",
		"sub/list.md": "# TODO Nested workspace task <!-- ID: 67890 -->\n",
	})
	options := mcp.FuncOptions{
		Workspace:   workspace,
		DefaultPath: filepath.Join(workspace, ".tasks.org"),
	}

	resp, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
		Items: []tools.ViewItem{{Uid: "12345"}},
		Path:  "notes.md",
	}, options)
	if err != nil {
		t.Fatalf("query_items relative file: %v", err)
	}
	if out := joinResp(resp); !strings.Contains(out, "Workspace task") {
		t.Errorf("relative file path did not resolve to workspace:\n%s", out)
	}

	resp, err = tools.ViewTool.Callback(context.Background(), tools.ViewInput{
		Items: []tools.ViewItem{{Uid: "67890"}},
		Path:  "sub",
	}, options)
	if err != nil {
		t.Fatalf("query_items relative directory: %v", err)
	}
	if out := joinResp(resp); !strings.Contains(out, "Nested workspace task") {
		t.Errorf("relative directory path did not resolve to workspace:\n%s", out)
	}

	badPath := filepath.Join(workspace, "notes.md")
	if err := os.WriteFile(badPath, []byte("# TODO Workspace task <!-- ID: 12345 -->\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := tools.HeaderTool.Callback(context.Background(), tools.HeaderInput{
		Path: "notes.md",
		Headers: []mcp.OneOf[*tools.HeaderInputUnion]{
			mcp.NewOneOf(tools.NewHeaderInputUnion(tools.HeaderInputUpdate{
				Method: "update",
				Uid:    "12345",
				Status: "DONE",
			})),
		},
	}, options); err != nil {
		t.Fatalf("manage_header relative path: %v", err)
	}
	content, err := os.ReadFile(badPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "# DONE Workspace task") {
		t.Errorf("relative write path did not modify workspace file:\n%s", content)
	}
}

func TestMarkdownContentColumnUsesMarkdownRenderer(t *testing.T) {
	path := copyMarkdownFixture(t, "tasks.md")
	resp, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
		Path:  path,
		Items: []tools.ViewItem{{Uid: "11111111"}},
		Columns: []*orgmcp.Column{
			&orgmcp.ColUidValue,
			&orgmcp.ColContentValue,
		},
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatalf("query_items CONTENT: %v", err)
	}
	out := joinResp(resp)
	if strings.Contains(out, "* TODO") {
		t.Errorf("markdown CONTENT rendered Org header syntax:\n%s", out)
	}
	if !strings.Contains(out, "# TODO Ship Markdown edits") {
		t.Errorf("markdown header CONTENT missing markdown form:\n%s", out)
	}
	if !strings.Contains(out, "- [ ] write parser") {
		t.Errorf("markdown bullet CONTENT missing markdown form:\n%s", out)
	}

	t.Setenv("ORG_MCP_INDEX_DB", filepath.Join(t.TempDir(), "index.sqlite"))
	if _, err := mcp.LoadOrgFile(context.Background(), path); err != nil {
		t.Fatalf("LoadOrgFile: %v", err)
	}
	searchResp, err := tools.SearchMemory.Callback(context.Background(), tools.SearchMemoryInput{
		Contains: "Ship Markdown edits",
		Columns: []*orgmcp.Column{
			&orgmcp.ColUidValue,
			&orgmcp.ColContentValue,
		},
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatalf("search_memory CONTENT: %v", err)
	}
	searchOut := joinResp(searchResp)
	if strings.Contains(searchOut, "* TODO") {
		t.Errorf("indexed markdown CONTENT rendered Org syntax:\n%s", searchOut)
	}
	if !strings.Contains(searchOut, "# TODO Ship Markdown edits") {
		t.Errorf("indexed markdown CONTENT missing markdown form:\n%s", searchOut)
	}
}
