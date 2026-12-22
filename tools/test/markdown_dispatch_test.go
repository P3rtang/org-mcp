package test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/tools"
)

func copyMarkdownFixture(t *testing.T, fileName string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", "markdown_dispatch.md"))
	if err != nil {
		t.Fatalf("read markdown fixture: %v", err)
	}
	path := filepath.Join(t.TempDir(), fileName)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write markdown fixture: %v", err)
	}
	return path
}

func readMarkdownFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read markdown file: %v", err)
	}
	return string(content)
}

func bulletUpdate(t *testing.T, uid, checkbox string) mcp.OneOf[*tools.BulletInputUnion] {
	t.Helper()
	data, err := json.Marshal(tools.BulletInputUpdate{
		Method:   "update",
		Uid:      uid,
		Checkbox: checkbox,
	})
	if err != nil {
		t.Fatal(err)
	}
	union := &tools.BulletInputUnion{}
	if err := union.FromJSON(data); err != nil {
		t.Fatal(err)
	}
	return mcp.NewOneOf(union)
}

type markdownToolTest struct {
	name     string
	fileName string
	run      func(t *testing.T, path string)
}

func TestMarkdownFileTools(t *testing.T) {
	tests := []markdownToolTest{
		{
			name:     "manage_header updates uid and writes markdown",
			fileName: "tasks.markdown",
			run: func(t *testing.T, path string) {
				t.Helper()
				resp, err := tools.HeaderTool.Callback(context.Background(), tools.HeaderInput{
					Path: path,
					Headers: []mcp.OneOf[*tools.HeaderInputUnion]{
						mcp.NewOneOf(tools.NewHeaderInputUnion(tools.HeaderInputUpdate{
							Method: "update",
							Uid:    "11111111",
							Status: "DONE",
							Tags:   []string{"release", "edited"},
						})),
					},
				}, mcp.FuncOptions{})
				if err != nil {
					t.Fatalf("manage_header: %v", err)
				}
				if out := joinResp(resp); !strings.Contains(out, "11111111") {
					t.Errorf("manage_header response missing UID:\n%s", out)
				}
				content := readMarkdownFile(t, path)
				for _, want := range []string{
					"# DONE Ship Markdown edits [1/2] :release:edited:",
					"OWNER: alice",
				} {
					if !strings.Contains(content, want) {
						t.Errorf("markdown file missing %q:\n%s", want, content)
					}
				}
				if strings.Contains(content, "* DONE") {
					t.Errorf("markdown file was rendered as org:\n%s", content)
				}
			},
		},
		{
			name:     "manage_bullet updates checkbox and writes markdown",
			fileName: "tasks.md",
			run: func(t *testing.T, path string) {
				t.Helper()
				_, err := tools.BulletTool.Callback(context.Background(), tools.BulletInput{
					Path: path,
					Bullets: []mcp.OneOf[*tools.BulletInputUnion]{
						bulletUpdate(t, "11111111.b0", "Checked"),
					},
				}, mcp.FuncOptions{})
				if err != nil {
					t.Fatalf("manage_bullet: %v", err)
				}
				content := readMarkdownFile(t, path)
				if !strings.Contains(content, "- [x] write parser") {
					t.Errorf("checked bullet not written as markdown:\n%s", content)
				}
				if strings.Contains(content, "- [ ] write parser") {
					t.Errorf("old unchecked bullet still present:\n%s", content)
				}
			},
		},
		{
			name:     "query_items reads markdown and writes it back as markdown",
			fileName: "tasks.md",
			run: func(t *testing.T, path string) {
				t.Helper()
				resp, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
					Path:  path,
					Items: []tools.ViewItem{{Uid: "11111111"}},
				}, mcp.FuncOptions{})
				if err != nil {
					t.Fatalf("query_items: %v", err)
				}
				if out := joinResp(resp); !strings.Contains(out, "11111111,Ship Markdown edits") {
					t.Errorf("query_items missing markdown header:\n%s", out)
				}
				content := readMarkdownFile(t, path)
				if !strings.HasPrefix(content, "# TODO Ship Markdown edits") {
					t.Errorf("markdown header was not preserved after query:\n%s", content)
				}
				if strings.Contains(content, "* TODO") {
					t.Errorf("markdown file was rendered as org:\n%s", content)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t, copyMarkdownFixture(t, tt.fileName))
		})
	}
}

func TestSearchMemoryRefreshesMarkdownFile(t *testing.T) {
	t.Setenv("ORG_MCP_INDEX_DB", filepath.Join(t.TempDir(), "index.sqlite"))
	path := copyMarkdownFixture(t, "tasks.md")

	if _, err := mcp.LoadOrgFile(context.Background(), path); err != nil {
		t.Fatalf("LoadOrgFile: %v", err)
	}

	resp, err := tools.SearchMemory.Callback(context.Background(), tools.SearchMemoryInput{
		Contains: "Body paragraph",
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatalf("search_memory initial: %v", err)
	}
	if out := joinResp(resp); !strings.Contains(out, "Body paragraph") {
		t.Errorf("markdown file was not indexed:\n%s", out)
	}

	content := readMarkdownFile(t, path)
	content = strings.Replace(content, "# TODO Ship Markdown edits", "# DONE Ship Markdown edits", 1)
	content = strings.Replace(content, "Body paragraph.", "Edited markdown body.", 1)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}

	resp, err = tools.SearchMemory.Callback(context.Background(), tools.SearchMemoryInput{
		Status:   "DONE",
		Contains: "Ship Markdown edits",
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatalf("search_memory refresh: %v", err)
	}
	if out := joinResp(resp); !strings.Contains(out, "Ship Markdown edits") || !strings.Contains(out, "DONE") {
		t.Errorf("hand-edited markdown refresh not reflected in search_memory:\n%s", out)
	}

	resp, err = tools.SearchMemory.Callback(context.Background(), tools.SearchMemoryInput{
		Contains: "Edited markdown body",
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatalf("search_memory body refresh: %v", err)
	}
	if out := joinResp(resp); !strings.Contains(out, "Edited markdown body") {
		t.Errorf("edited markdown body not reflected in search_memory:\n%s", out)
	}
}
