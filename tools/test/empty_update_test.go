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
	"github.com/p3rtang/org-mcp/orgmcp"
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
	// text and codeblock payloads carry a %s uid placeholder,
	// filled with the discovered uid of the first item of the
	// given type under the fixture header.
	text(t *testing.T, path, payload string) string
	codeblock(t *testing.T, path, payload string) string
}

func findTypedUID(t *testing.T, path, typeName string) string {
	t.Helper()
	resp, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
		Path:    path,
		Items:   []tools.ViewItem{{Uid: "11111111"}},
		Columns: tools.ColumnList{&orgmcp.ColUidValue, &orgmcp.ColTypeValue},
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(joinResp(resp)), "\n")[1:] {
		uid, typ, found := strings.Cut(line, ",")
		if found && typ == typeName {
			return uid
		}
	}
	t.Fatalf("no %s item under fixture header in %q", typeName, joinResp(resp))
	return ""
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

func (liveEmptyUpdate) text(t *testing.T, path, payload string) string {
	t.Helper()
	payload = fmt.Sprintf(payload, findTypedUID(t, path, "text"))
	raw, err := json.Marshal(map[string]any{
		"path":  path,
		"texts": []any{json.RawMessage(payload)},
	})
	if err != nil {
		t.Fatal(err)
	}
	var input tools.TextInputSchema
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	resp, err := tools.TextTool.Callback(context.Background(), input, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return joinResp(resp)
}

func (liveEmptyUpdate) codeblock(t *testing.T, path, payload string) string {
	t.Helper()
	payload = fmt.Sprintf(payload, findTypedUID(t, path, "codeblock"))
	raw, err := json.Marshal(map[string]any{
		"path":  path,
		"items": []any{json.RawMessage(payload)},
	})
	if err != nil {
		t.Fatal(err)
	}
	var input tools.ManageCodeBlockInput
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	resp, err := tools.ManageCodeBlockTool.Callback(context.Background(), input, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return joinResp(resp)
}

type emptyUpdateCase struct {
	caseName    string
	tool        string // "bullet", "header", "text" or "codeblock"
	payload     string
	fixture     string // empty means emptyUpdateFixture
	wantResp    []string
	wantFile    []string
	wantFileNot []string
}

func (c emptyUpdateCase) name() string { return c.caseName }

const emptyUpdateFixture = "* TODO Old header\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\n  - [ ] old bullet text\n"

const emptyTextFixture = "* TODO Old header\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\n  plain text body\n"

const emptyCodeBlockFixture = "* TODO Old header\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\n  #+BEGIN_SRC go\n  code line\n  #+END_SRC\n"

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
		{
			caseName: "text explicit empty content errors and preserves text",
			tool:     "text",
			payload:  `{"method":"update","uid":"%s","content":""}`,
			fixture:  emptyTextFixture,
			wantResp: []string{fmt.Sprintf(orgmcp_types.EMPTY_UPDATE_CONTENT, "text element")},
			wantFile: []string{"plain text body"},
		},
		{
			caseName: "text omitted content succeeds and preserves text",
			tool:     "text",
			payload:  `{"method":"update","uid":"%s"}`,
			fixture:  emptyTextFixture,
			wantFile: []string{"plain text body"},
		},
		{
			caseName:    "text explicit new content applies",
			tool:        "text",
			payload:     `{"method":"update","uid":"%s","content":"new text body"}`,
			fixture:     emptyTextFixture,
			wantFile:    []string{"new text body"},
			wantFileNot: []string{"plain text body"},
		},
		{
			caseName: "codeblock explicit empty content errors and preserves lines",
			tool:     "codeblock",
			payload:  `{"method":"update","uid":"%s","content":""}`,
			fixture:  emptyCodeBlockFixture,
			wantResp: []string{fmt.Sprintf(orgmcp_types.EMPTY_UPDATE_CONTENT, "code block")},
			wantFile: []string{"code line"},
		},
		{
			caseName: "codeblock omitted content succeeds and preserves lines",
			tool:     "codeblock",
			payload:  `{"method":"update","uid":"%s"}`,
			fixture:  emptyCodeBlockFixture,
			wantFile: []string{"code line"},
		},
		{
			caseName:    "codeblock explicit new content applies",
			tool:        "codeblock",
			payload:     `{"method":"update","uid":"%s","content":"replaced lines"}`,
			fixture:     emptyCodeBlockFixture,
			wantFile:    []string{"replaced lines"},
			wantFileNot: []string{"code line"},
		},
	}
	subject := emptyUpdateSubject(liveEmptyUpdate{})
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			fixture := tc.fixture
			if fixture == "" {
				fixture = emptyUpdateFixture
			}
			dir := writeOrgTree(t, map[string]string{"tasks.org": fixture})
			path := filepath.Join(dir, "tasks.org")
			var resp string
			switch tc.tool {
			case "bullet":
				resp = subject.bullet(t, path, tc.payload)
			case "header":
				resp = subject.header(t, path, tc.payload)
			case "text":
				resp = subject.text(t, path, tc.payload)
			case "codeblock":
				resp = subject.codeblock(t, path, tc.payload)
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

const renameCollisionFixture = "* TODO Old header\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\n  #+NAME: alpha\n  #+BEGIN_SRC go\n  alpha line\n  #+END_SRC\n  #+NAME: beta\n  #+BEGIN_SRC go\n  beta line\n  #+END_SRC\n"

// A rename colliding with a sibling name must error without
// applying the same op's content/language changes (b8).
func TestCodeBlockRenameCollisionAtomic(t *testing.T) {
	cases := []emptyUpdateCase{
		{
			caseName:    "colliding rename errors and applies nothing",
			tool:        "codeblock",
			payload:     `{"method":"update","uid":"%s","name":"beta","content":"changed line","lang":"python"}`,
			fixture:     renameCollisionFixture,
			wantResp:    []string{fmt.Sprintf(orgmcp_types.DUPLICATE_NAME, "beta", "11111111")},
			wantFile:    []string{"alpha line", "#+NAME: alpha", "#+BEGIN_SRC go"},
			wantFileNot: []string{"changed line", "python"},
		},
		{
			caseName:    "successful rename applies name content and language",
			tool:        "codeblock",
			payload:     `{"method":"update","uid":"%s","name":"gamma","content":"changed line","lang":"python"}`,
			fixture:     renameCollisionFixture,
			wantFile:    []string{"changed line", "#+NAME: gamma", "#+BEGIN_SRC python"},
			wantFileNot: []string{"alpha line"},
		},
	}
	subject := emptyUpdateSubject(liveEmptyUpdate{})
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			dir := writeOrgTree(t, map[string]string{"tasks.org": tc.fixture})
			path := filepath.Join(dir, "tasks.org")
			resp := subject.codeblock(t, path, tc.payload)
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
