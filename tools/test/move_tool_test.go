package test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/internal/testutil"
	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/tools"
)

// moveToolSubject is the interface under test: move_item batches driven
// by raw wire JSON, mirroring batchSubject for the manage_* tools.
type moveToolSubject interface {
	move(t *testing.T, path, ops string) string
	moveWithDiff(t *testing.T, path, ops string) string
}

type liveMoveTool struct{}

func (liveMoveTool) move(t *testing.T, path, ops string) string {
	resp, err := tools.MoveTool.Callback(context.Background(), batchInput[tools.MoveInputSchema](t, path, "moves", ops), mcp.FuncOptions{})
	return callBatch(t, resp, err)
}

func (liveMoveTool) moveWithDiff(t *testing.T, path, ops string) string {
	var rawOps []json.RawMessage
	if err := json.Unmarshal([]byte(ops), &rawOps); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"path": path, "moves": rawOps, "show_diff": true})
	if err != nil {
		t.Fatal(err)
	}
	var input tools.MoveInputSchema
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	resp, err := tools.MoveTool.Callback(context.Background(), input, mcp.FuncOptions{})
	return callBatch(t, resp, err)
}

type moveToolCase struct {
	caseName        string
	fixture         string // base name under test_fixtures/move (no extension)
	formats         []string
	ops             string
	showDiff        bool
	wantResp        []string
	wantOutline     string
	wantPresentUIDs []string // UIDs that must resolve after save + reparse
	check           func(t *testing.T, resp, after string)
}

func (c moveToolCase) Name() string { return c.caseName }

func (c moveToolCase) formatsOrDefault() []string {
	if len(c.formats) > 0 {
		return c.formats
	}
	return []string{".org", ".md"}
}

func (c moveToolCase) Run(t *testing.T) {
	subject := moveToolSubject(liveMoveTool{})
	for _, ext := range c.formatsOrDefault() {
		t.Run(ext, func(t *testing.T) {
			fixturePath := filepath.Join("..", "..", "test_fixtures", "move", c.fixture+ext)
			content, err := os.ReadFile(fixturePath)
			if err != nil {
				t.Fatalf("read fixture %s: %v", fixturePath, err)
			}
			dir := writeOrgTree(t, map[string]string{"tasks" + ext: string(content)})
			path := filepath.Join(dir, "tasks"+ext)

			var resp string
			if c.showDiff {
				resp = subject.moveWithDiff(t, path, c.ops)
			} else {
				resp = subject.move(t, path, c.ops)
			}

			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			reparsed, parseErr := orgmcp.OrgFileFromReaderForPath(context.Background(), path, strings.NewReader(string(after))).Split()
			if parseErr != nil {
				t.Fatalf("reparse moved file: %v", parseErr)
			}

			checks := []testutil.Check{}
			if len(c.wantResp) > 0 {
				checks = append(checks, testutil.Contains("response", resp, c.wantResp))
			}
			if c.wantOutline != "" {
				checks = append(checks, testutil.StringEqual(testutil.OutlineOf(reparsed), c.wantOutline))
			}
			if len(c.wantPresentUIDs) > 0 {
				uids := c.wantPresentUIDs
				checks = append(checks, testutil.Custom(func(t *testing.T) {
					for _, uid := range uids {
						if _, ok := reparsed.GetUid(NewUid(uid)).Split(); !ok {
							t.Errorf("UID %s does not resolve after save + reparse", uid)
						}
					}
				}))
			}
			if c.check != nil {
				check := c.check
				checks = append(checks, testutil.Custom(func(t *testing.T) { check(t, resp, string(after)) }))
			}
			testutil.CheckAll(t, checks...)
		})
	}
}

const bulletsOutlineOriginal = `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
`

func TestMoveTool(t *testing.T) {
	cases := []moveToolCase{
		{
			caseName: "same-parent target_index moves bullet to non-blank position",
			fixture:  "bullets",
			ops:      `[{"source_uid":"aaaa1111.b2","target_index":0}]`,
			wantResp: []string{"affected_count:2"},
			wantOutline: `header Alpha lvl=1
  bullet three
  bullet one
  bullet two
header Beta lvl=1
  bullet xray
  bullet yankee
`,
			wantPresentUIDs: []string{"aaaa1111.b0"},
		},
		{
			caseName: "same-parent target_index counts non-blank siblings only",
			fixture:  "blanklines",
			ops:      `[{"source_uid":"aaaa1111.b0","target_index":2}]`,
			wantOutline: `header Alpha lvl=1
  bullet two
  bullet three
  bullet one
`,
		},
		{
			caseName: "same-parent before_uid inserts before anchor",
			fixture:  "bullets",
			ops:      `[{"source_uid":"aaaa1111.b2","before_uid":"aaaa1111.b0"}]`,
			wantOutline: `header Alpha lvl=1
  bullet three
  bullet one
  bullet two
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName: "same-parent position top moves bullet first",
			fixture:  "bullets",
			ops:      `[{"source_uid":"aaaa1111.b2","position":"top"}]`,
			wantOutline: `header Alpha lvl=1
  bullet three
  bullet one
  bullet two
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName: "cross-parent after_uid appends under new parent",
			fixture:  "bullets",
			ops:      `[{"source_uid":"aaaa1111.b0","target_parent_uid":"bbbb2222","after_uid":"bbbb2222.b1"}]`,
			wantOutline: `header Alpha lvl=1
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
  bullet one
`,
			wantPresentUIDs: []string{"bbbb2222.b2"},
		},
		{
			caseName: "cross-parent position bottom appends under new parent",
			fixture:  "bullets",
			ops:      `[{"source_uid":"aaaa1111.b0","target_parent_uid":"bbbb2222","position":"bottom"}]`,
			wantOutline: `header Alpha lvl=1
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
  bullet one
`,
		},
		{
			caseName: "same-parent swap exchanges two bullets",
			fixture:  "bullets",
			ops:      `[{"source_uid":"aaaa1111.b0","swap_with_uid":"aaaa1111.b2"}]`,
			wantResp: []string{"affected_count:3"},
			wantOutline: `header Alpha lvl=1
  bullet three
  bullet two
  bullet one
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName: "cross-parent swap exchanges bullets across parents",
			fixture:  "bullets",
			ops:      `[{"source_uid":"aaaa1111.b0","swap_with_uid":"bbbb2222.b1"}]`,
			wantResp: []string{"affected_count:4"},
			wantOutline: `header Alpha lvl=1
  bullet yankee
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet one
`,
			wantPresentUIDs: []string{"aaaa1111.b0", "bbbb2222.b1"},
		},
		{
			caseName: "cross-parent header move shifts subtree levels",
			fixture:  "headers",
			ops:      `[{"source_uid":"aaaa1111","target_parent_uid":"dddd4444","target_index":0}]`,
			wantOutline: `header Beta lvl=1
  header BetaChild lvl=2
    header Alpha lvl=3
      header Child lvl=4
`,
			wantPresentUIDs: []string{"cccc3333"},
		},
		{
			caseName: "batch snapshot UIDs keep resolving after cross-parent move",
			fixture:  "bullets",
			ops:      `[{"source_uid":"aaaa1111.b0","target_parent_uid":"bbbb2222","target_index":0},{"source_uid":"aaaa1111.b0","target_parent_uid":"aaaa1111","target_index":1}]`,
			wantResp: []string{"affected_count:4"},
			wantOutline: `header Alpha lvl=1
  bullet two
  bullet one
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName: "show_diff returns the unified diff of the move",
			fixture:  "bullets",
			ops:      `[{"source_uid":"aaaa1111.b2","target_index":0}]`,
			showDiff: true,
			wantResp: []string{"affected_count:2", "---", "+++"},
			wantOutline: `header Alpha lvl=1
  bullet three
  bullet one
  bullet two
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:    "error: no addressing mode",
			fixture:     "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0"}]`,
			wantResp:    []string{MOVE_TOOL_MODE_REQUIRED},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "error: conflicting addressing modes",
			fixture:     "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","target_index":0,"before_uid":"aaaa1111.b1"}]`,
			wantResp:    []string{fmt.Sprintf(MOVE_TOOL_MODE_CONFLICT, 2)},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "error: invalid position",
			fixture:     "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","position":"middle"}]`,
			wantResp:    []string{fmt.Sprintf(MOVE_TOOL_INVALID_POSITION, "middle")},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "error: same-parent target_index out of range",
			fixture:     "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","target_index":3}]`,
			wantResp:    []string{fmt.Sprintf(MOVE_TOOL_INDEX_OUT_OF_RANGE, 3, NewUid("aaaa1111"), 2)},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "error: anchor is not a child of the target parent",
			fixture:     "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","after_uid":"bbbb2222.b0"}]`,
			wantResp:    []string{fmt.Sprintf(MOVE_TOOL_ANCHOR_NOT_IN_PARENT, NewUid("bbbb2222.b0"), NewUid("aaaa1111"))},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "error: cannot swap an item with itself",
			fixture:     "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","swap_with_uid":"aaaa1111.b0"}]`,
			wantResp:    []string{fmt.Sprintf(MOVE_TOOL_SWAP_SELF, NewUid("aaaa1111.b0"))},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "error: source not found",
			fixture:     "bullets",
			ops:         `[{"source_uid":"zzzz9999","target_index":0}]`,
			wantResp:    []string{fmt.Sprintf(MOVE_TOOL_SOURCE_NOT_FOUND, NewUid("zzzz9999"))},
			wantOutline: bulletsOutlineOriginal,
		},
	}

	testutil.RunCases(t, cases)
}
