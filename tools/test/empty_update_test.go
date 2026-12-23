package test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/mcp"
	orgmcp_types "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/tools"
)

// emptyUpdateSubject is the interface under test: update ops
// driven by raw wire JSON, so the omitted-vs-explicit-empty
// distinction is exercised through the real decode path
// (JSON -> OneOf union -> Option[string] content).
type emptyUpdateSubject interface {
	bullet(t *testing.T, path, payload string) string
	header(t *testing.T, path, payload string) string
}

type liveEmptyUpdate struct{}

func (liveEmptyUpdate) bullet(t *testing.T, path, payload string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"path":    path,
		"bullets": []any{json.RawMessage(payload)},
	})
	if err != nil {
		t.Fatal(err)
	}
	var input tools.BulletInput
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	resp, err := tools.BulletTool.Callback(context.Background(), input, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return joinResp(resp)
}

func (liveEmptyUpdate) header(t *testing.T, path, payload string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"path":    path,
		"headers": []any{json.RawMessage(payload)},
	})
	if err != nil {
		t.Fatal(err)
	}
	var input tools.HeaderInput
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	resp, err := tools.HeaderTool.Callback(context.Background(), input, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return joinResp(resp)
}

type emptyUpdateCase struct {
	caseName    string
	tool        string // "bullet" or "header"
	payload     string
	wantResp    []string
	wantFile    []string
	wantFileNot []string
}

func (c emptyUpdateCase) name() string { return c.caseName }

const emptyUpdateFixture = "* TODO Old header\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\n  - [ ] old bullet text\n"

func TestEmptyUpdateContent(t *testing.T) {
	cases := []emptyUpdateCase{
		{
			caseName: "bullet explicit empty content errors and preserves text",
			tool:     "bullet",
			payload:  `{"method":"update","uid":"11111111.b0","content":""}`,
			wantResp: []string{fmt.Sprintf(orgmcp_types.EMPTY_UPDATE_CONTENT, "bullet")},
			wantFile: []string{"old bullet text"},
		},
		{
			caseName: "bullet omitted content with checkbox succeeds and preserves text",
			tool:     "bullet",
			payload:  `{"method":"update","uid":"11111111.b0","checkbox":"Checked"}`,
			wantFile: []string{"- [x] old bullet text"},
		},
		{
			caseName:    "bullet explicit new content applies",
			tool:        "bullet",
			payload:     `{"method":"update","uid":"11111111.b0","content":"new bullet text"}`,
			wantFile:    []string{"new bullet text"},
			wantFileNot: []string{"old bullet text"},
		},
		{
			caseName:    "header explicit empty content errors before status applies",
			tool:        "header",
			payload:     `{"method":"update","uid":"11111111","content":"","status":"DONE"}`,
			wantResp:    []string{fmt.Sprintf(orgmcp_types.EMPTY_UPDATE_CONTENT, "header")},
			wantFile:    []string{"* TODO Old header"},
			wantFileNot: []string{"DONE Old header"},
		},
		{
			caseName:    "header omitted content with status succeeds and preserves title",
			tool:        "header",
			payload:     `{"method":"update","uid":"11111111","status":"DONE"}`,
			wantFile:    []string{"* DONE Old header"},
			wantFileNot: []string{"TODO Old header"},
		},
		{
			caseName: "header explicit new content applies and keeps status",
			tool:     "header",
			payload:  `{"method":"update","uid":"11111111","content":"Brand new title"}`,
			wantFile: []string{"* TODO Brand new title"},
		},
	}
	subject := emptyUpdateSubject(liveEmptyUpdate{})
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			dir := writeOrgTree(t, map[string]string{"tasks.org": emptyUpdateFixture})
			path := filepath.Join(dir, "tasks.org")
			var resp string
			switch tc.tool {
			case "bullet":
				resp = subject.bullet(t, path, tc.payload)
			case "header":
				resp = subject.header(t, path, tc.payload)
			default:
				t.Fatalf("unknown tool %q", tc.tool)
			}
			for _, want := range tc.wantResp {
				if !strings.Contains(resp, want) {
					t.Errorf("response missing %q, got:\n%s", want, resp)
				}
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.wantFile {
				if !strings.Contains(string(after), want) {
					t.Errorf("file missing %q, got:\n%s", want, after)
				}
			}
			for _, unwanted := range tc.wantFileNot {
				if strings.Contains(string(after), unwanted) {
					t.Errorf("file unexpectedly contains %q, got:\n%s", unwanted, after)
				}
			}
		})
	}
}
