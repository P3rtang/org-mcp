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
	tablepkg "github.com/p3rtang/org-mcp/orgmcp/table"
	"github.com/p3rtang/org-mcp/tools"
)

// batchSubject is the interface under test: multi-op batches
// driven by raw wire JSON (JSON -> OneOf unions), one method
// per manage tool. Batches are best-effort by design (see the
// tool descriptions): a failing op reports its error, later
// ops still run, and successful ops are saved.
type batchSubject interface {
	header(t *testing.T, path, ops string) string
	bullet(t *testing.T, path, ops string) string
	text(t *testing.T, path, ops string) string
	codeblock(t *testing.T, path, ops string) string
	table(t *testing.T, path, ops string) string
}

type liveBatch struct{}

func batchInput[Input any](t *testing.T, path, key, ops string) Input {
	t.Helper()
	var rawOps []json.RawMessage
	if err := json.Unmarshal([]byte(ops), &rawOps); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"path": path, key: rawOps})
	if err != nil {
		t.Fatal(err)
	}
	var input Input
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	return input
}

func callBatch(t *testing.T, resp []any, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return joinResp(resp)
}

func (liveBatch) header(t *testing.T, path, ops string) string {
	resp, err := tools.HeaderTool.Callback(context.Background(), batchInput[tools.HeaderInput](t, path, "headers", ops), mcp.FuncOptions{})
	return callBatch(t, resp, err)
}

func (liveBatch) bullet(t *testing.T, path, ops string) string {
	resp, err := tools.BulletTool.Callback(context.Background(), batchInput[tools.BulletInput](t, path, "bullets", ops), mcp.FuncOptions{})
	return callBatch(t, resp, err)
}

func (liveBatch) text(t *testing.T, path, ops string) string {
	resp, err := tools.TextTool.Callback(context.Background(), batchInput[tools.TextInputSchema](t, path, "texts", ops), mcp.FuncOptions{})
	return callBatch(t, resp, err)
}

func (liveBatch) codeblock(t *testing.T, path, ops string) string {
	resp, err := tools.ManageCodeBlockTool.Callback(context.Background(), batchInput[tools.ManageCodeBlockInput](t, path, "items", ops), mcp.FuncOptions{})
	return callBatch(t, resp, err)
}

func (liveBatch) table(t *testing.T, path, ops string) string {
	resp, err := tools.ManageTableTool.Callback(context.Background(), batchInput[tools.ManageTableInput](t, path, "items", ops), mcp.FuncOptions{})
	return callBatch(t, resp, err)
}

type batchCase struct {
	caseName    string
	tool        string
	fixture     string // empty means batchFixture
	ops         string
	wantResp    []string
	wantFile    []string
	wantFileNot []string
}

func (c batchCase) name() string { return c.caseName }

const batchFixture = "* TODO Old header\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\n  - [ ] alpha\n  - [ ] bravo\n  - [ ] charlie\n  plain text body\n  #+NAME: blk\n  #+BEGIN_SRC go\n  code line\n  #+END_SRC\n  #+NAME: t1\n  | A | B |\n  |---+---|\n  | 1 | 2 |\n"

const batchNestedFixture = "* TODO Old header\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\n  - [ ] parent bullet\n    - [ ] sub alpha\n    - [ ] sub bravo\n    - [ ] sub charlie\n"

// Batches are best-effort (96523290.b9, decided 2026-12-23):
// good ops before AND after a failing op are saved, the
// failure is reported, and affected_count counts only the
// successful ops. Within one call, uids keep resolving to
// the same items even when earlier ops remove siblings.
func TestBatchSemanticsBestEffort(t *testing.T) {
	cases := []batchCase{
		{
			caseName:    "header good bad good saves both good ops",
			tool:        "header",
			ops:         `[{"method":"add","parent":"11111111","content":"First good header"},{"method":"update","uid":"99999999","content":"nope"},{"method":"add","parent":"11111111","content":"Second good header"}]`,
			wantResp:    []string{"Header with UID 99999999 not found.", "map[affected_count:2]"},
			wantFile:    []string{"First good header", "Second good header"},
			wantFileNot: []string{"nope"},
		},
		{
			caseName:    "bullet good bad good saves both good ops",
			tool:        "bullet",
			ops:         `[{"method":"add","parent":"11111111","content":"good-one"},{"method":"update","uid":"11111111.b99","content":"nope"},{"method":"add","parent":"11111111","content":"good-two"}]`,
			wantResp:    []string{"Uid 11111111.b99 not found", "map[affected_count:2]"},
			wantFile:    []string{"good-one", "good-two"},
			wantFileNot: []string{"nope"},
		},
		{
			caseName:    "text good bad good saves both good ops",
			tool:        "text",
			ops:         `[{"method":"add","parent":"11111111","content":"good text one"},{"method":"update","uid":"11111111.t99","content":"nope"},{"method":"add","parent":"11111111","content":"good text two"}]`,
			wantResp:    []string{"not found in", "map[affected_count:2]"},
			wantFile:    []string{"good text one", "good text two"},
			wantFileNot: []string{"nope"},
		},
		{
			caseName:    "codeblock good bad good saves both good ops",
			tool:        "codeblock",
			ops:         `[{"method":"add","parent":"11111111","name":"first_blk","content":"good one code"},{"method":"update","uid":"11111111.nope","content":"nope"},{"method":"add","parent":"11111111","name":"second_blk","content":"good two code"}]`,
			wantResp:    []string{"was not found"},
			wantFile:    []string{"#+NAME: first_blk", "good one code", "#+NAME: second_blk", "good two code"},
			wantFileNot: []string{"nope"},
		},
		{
			caseName:    "table good bad good saves both good ops",
			tool:        "table",
			ops:         `[{"method":"add","uid":"11111111.t1","row":1,"cells":["3","4"]},{"method":"update","uid":"11111111.t1","row":99,"cells":["9","9"]},{"method":"add","uid":"11111111.t1","row":2,"cells":["5","6"]}]`,
			wantResp:    []string{fmt.Sprintf(tablepkg.ROW_OUT_OF_RANGE, 2, 99)},
			wantFile:    []string{"| 3 | 4 |", "| 5 | 6 |"},
			wantFileNot: []string{"| 9 | 9 |"},
		},
		{
			caseName:    "bullet uids stable within one call after remove",
			tool:        "bullet",
			ops:         `[{"method":"remove","uid":"11111111.b0"},{"method":"update","uid":"11111111.b1","content":"UPDATED-BRAVO"}]`,
			wantResp:    []string{"map[affected_count:2]"},
			wantFile:    []string{"UPDATED-BRAVO", "- [ ] charlie"},
			wantFileNot: []string{"alpha", "bravo"},
		},
		{
			caseName:    "removing a sub-bullet removes only that sub-bullet",
			tool:        "bullet",
			fixture:     batchNestedFixture,
			ops:         `[{"method":"remove","uid":"11111111.b0.b1"}]`,
			wantFile:    []string{"parent bullet", "sub alpha", "sub charlie"},
			wantFileNot: []string{"sub bravo"},
		},
	}
	subject := batchSubject(liveBatch{})
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			fixture := tc.fixture
			if fixture == "" {
				fixture = batchFixture
			}
			dir := writeOrgTree(t, map[string]string{"tasks.org": fixture})
			path := filepath.Join(dir, "tasks.org")
			var resp string
			switch tc.tool {
			case "header":
				resp = subject.header(t, path, tc.ops)
			case "bullet":
				resp = subject.bullet(t, path, tc.ops)
			case "text":
				resp = subject.text(t, path, tc.ops)
			case "codeblock":
				resp = subject.codeblock(t, path, tc.ops)
			case "table":
				resp = subject.table(t, path, tc.ops)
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
