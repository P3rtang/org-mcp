package test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/p3rtang/org-mcp/mcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/tools"
)

// liveMoveTool drives move_item batches by raw wire JSON; its methods
// are the harness invokers (see toolcase_test.go).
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

const bulletsOutlineOriginal = `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
`

func TestMoveTool(t *testing.T) {
	cases := []toolCase{
		{
			caseName:    "same-parent target_index moves bullet to non-blank position",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b2","target_index":0}]`,
			wantResp:    []string{"affected_count:2"},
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
			caseName:    "same-parent target_index counts non-blank siblings only",
			fixtureName: "blanklines",
			ops:         `[{"source_uid":"aaaa1111.b0","target_index":2}]`,
			wantOutline: `header Alpha lvl=1
  bullet two
  bullet three
  bullet one
`,
		},
		{
			caseName:    "same-parent before_uid inserts before anchor",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b2","before_uid":"aaaa1111.b0"}]`,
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
			caseName:    "same-parent position top moves bullet first",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b2","position":"top"}]`,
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
			caseName:    "cross-parent after_uid appends under new parent",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","target_parent_uid":"bbbb2222","after_uid":"bbbb2222.b1"}]`,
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
			caseName:    "cross-parent position bottom appends under new parent",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","target_parent_uid":"bbbb2222","position":"bottom"}]`,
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
			caseName:    "same-parent swap exchanges two bullets",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","swap_with_uid":"aaaa1111.b2"}]`,
			wantResp:    []string{"affected_count:3", "aaaa1111.b0,three", "aaaa1111.b2,one"},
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
			caseName:    "cross-parent swap exchanges bullets across parents",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","swap_with_uid":"bbbb2222.b1"}]`,
			wantResp:    []string{"affected_count:4"},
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
			caseName:    "cross-parent move to index 0 reports the final UID",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","target_parent_uid":"bbbb2222","target_index":0}]`,
			wantResp:    []string{"affected_count:2", "bbbb2222.b0,one"},
			wantOutline: `header Alpha lvl=1
  bullet two
  bullet three
header Beta lvl=1
  bullet one
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:    "batch cross-parent swap then move swapped item by snapshot UID loses nothing",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","swap_with_uid":"bbbb2222.b0"},{"source_uid":"aaaa1111.b0","target_parent_uid":"aaaa1111","position":"bottom"}]`,
			wantResp:    []string{"affected_count:6", "aaaa1111.b0,xray"},
			wantOutline: `header Alpha lvl=1
  bullet xray
  bullet two
  bullet three
  bullet one
header Beta lvl=1
  bullet yankee
`,
		},
		{
			caseName:    "batch cross-parent swap then move third item from partner parent loses nothing",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","swap_with_uid":"bbbb2222.b0"},{"source_uid":"bbbb2222.b1","target_parent_uid":"aaaa1111","position":"bottom"}]`,
			wantResp:    []string{"affected_count:6"},
			wantOutline: `header Alpha lvl=1
  bullet xray
  bullet two
  bullet three
  bullet yankee
header Beta lvl=1
  bullet one
`,
		},
		{
			caseName:    "cross-parent header move shifts subtree levels",
			fixtureName: "headers",
			ops:         `[{"source_uid":"aaaa1111","target_parent_uid":"dddd4444","target_index":0}]`,
			wantOutline: `header Beta lvl=1
  header BetaChild lvl=2
    header Alpha lvl=3
      header Child lvl=4
`,
			wantPresentUIDs: []string{"cccc3333"},
		},
		{
			caseName:    "batch snapshot UIDs keep resolving after cross-parent move",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","target_parent_uid":"bbbb2222","target_index":0},{"source_uid":"aaaa1111.b0","target_parent_uid":"aaaa1111","target_index":1}]`,
			wantResp:    []string{"affected_count:4"},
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
			// Op1 moves "one" out of Alpha; reindexing shifts "three"
			// from derived UID aaaa1111.b2 to aaaa1111.b1. Op2 addresses
			// "three" by its pre-batch UID aaaa1111.b2 — only snapshot
			// (load-time map) resolution to the item pointer finds it;
			// a live derived-UID lookup would miss (Alpha has b0..b1).
			caseName:    "batch move then move sibling by snapshot UID after indexes shift",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","target_parent_uid":"bbbb2222","target_index":0},{"source_uid":"aaaa1111.b2","target_parent_uid":"bbbb2222","position":"bottom"}]`,
			wantResp:    []string{"affected_count:4"},
			wantOutline: `header Alpha lvl=1
  bullet two
header Beta lvl=1
  bullet one
  bullet xray
  bullet yankee
  bullet three
`,
		},
		{
			caseName:    "show_diff returns the unified diff of the move",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b2","target_index":0}]`,
			invoke:      liveMoveTool{}.moveWithDiff,
			wantResp:    []string{"affected_count:2", "---", "+++"},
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
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0"}]`,
			wantResp:    []string{MOVE_TOOL_MODE_REQUIRED},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "error: conflicting addressing modes",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","target_index":0,"before_uid":"aaaa1111.b1"}]`,
			wantResp:    []string{fmt.Sprintf(MOVE_TOOL_MODE_CONFLICT, 2)},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "error: invalid position",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","position":"middle"}]`,
			wantResp:    []string{fmt.Sprintf(MOVE_TOOL_INVALID_POSITION, "middle")},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "error: same-parent target_index out of range",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","target_index":3}]`,
			wantResp:    []string{fmt.Sprintf(MOVE_TOOL_INDEX_OUT_OF_RANGE, 3, NewUid("aaaa1111"), 2)},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "error: anchor is not a child of the target parent",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","after_uid":"bbbb2222.b0"}]`,
			wantResp:    []string{fmt.Sprintf(MOVE_TOOL_ANCHOR_NOT_IN_PARENT, NewUid("bbbb2222.b0"), NewUid("aaaa1111"))},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "error: cannot swap an item with itself",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","swap_with_uid":"aaaa1111.b0"}]`,
			wantResp:    []string{fmt.Sprintf(MOVE_TOOL_SWAP_SELF, NewUid("aaaa1111.b0"))},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "error: source not found",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"zzzz9999","target_index":0}]`,
			wantResp:    []string{fmt.Sprintf(MOVE_TOOL_SOURCE_NOT_FOUND, NewUid("zzzz9999"))},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			// Triage 91925568: the file root is a valid target for any
			// item type (top-level/preamble content before the first
			// header round-trips in both formats).
			caseName:    "cross-parent move bullet to file root preamble",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","target_parent_uid":"0","target_index":0}]`,
			wantOutline: `bullet one
header Alpha lvl=1
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			// Unrepresentable placement (refinements-2 b4 decision):
			// root content can only render as preamble before the
			// first header, so an explicit bottom slot is rejected
			// with guidance instead of silently relocating.
			caseName:    "error: bullet to root bottom is unrepresentable and rejected",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","target_parent_uid":"0","position":"bottom"}]`,
			wantResp:    []string{fmt.Sprintf(MOVE_TOOL_UNREPRESENTABLE, "bullet `one`", "file", NewUid("0"))},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			// Swap positional fidelity (refinements-2 b4 decision):
			// swapping a divider with a header would put the header
			// mid-body in Alpha, where following body bullets cannot
			// be represented after it — rejected atomically.
			caseName:       "error: swap divider with header is unrepresentable and rejected",
			fixtureContent: "* Alpha\n:PROPERTIES:\n:ID: aaaa1111\n:END:\n- one\n-----\n- after\n* Beta\n:PROPERTIES:\n:ID: bbbb2222\n:END:\n- bee one\n",
			fixtureFile:    "tasks.org",
			ops:            `[{"source_uid":"aaaa1111.d1","swap_with_uid":"bbbb2222"}]`,
			wantResp:       []string{fmt.Sprintf(MOVE_TOOL_UNREPRESENTABLE, "header `Beta`", "header", NewUid("aaaa1111"))},
			wantOutline: `header Alpha lvl=1
  bullet one
  divider -----
  bullet after
header Beta lvl=1
  bullet bee one
`,
		},
		{
			caseName:       "error: header anchored after a divider among bullets is rejected",
			fixtureContent: "* Alpha\n:PROPERTIES:\n:ID: aaaa1111\n:END:\n- one\n-----\n- after\n* Beta\n:PROPERTIES:\n:ID: bbbb2222\n:END:\n- bee one\n",
			fixtureFile:    "tasks.org",
			ops:            `[{"source_uid":"bbbb2222","target_parent_uid":"aaaa1111","after_uid":"aaaa1111.d1"}]`,
			wantResp:       []string{fmt.Sprintf(MOVE_TOOL_UNREPRESENTABLE, "header `Beta`", "header", NewUid("aaaa1111"))},
			wantOutline: `header Alpha lvl=1
  bullet one
  divider -----
  bullet after
header Beta lvl=1
  bullet bee one
`,
		},
		{
			// Triage 91925568: a bullet may be the target parent for
			// other bullets (and text/tables/codeblocks), just never
			// for headers.
			caseName:    "cross-parent move bullet under a bullet",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b2","target_parent_uid":"aaaa1111.b0","position":"bottom"}]`,
			wantOutline: `header Alpha lvl=1
  bullet one
    bullet three
  bullet two
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:    "cross-parent move text under a bullet",
			fixtureName: "text",
			ops:         `[{"source_uid":"aaaa1111.t0","target_parent_uid":"aaaa1111.b1","position":"bottom"}]`,
			wantOutline: `header Alpha lvl=1
  bullet one
    text plain body text
`,
		},
		{
			// Triage 91925568: cross-type swaps are allowed when both
			// resulting placements obey the parent rules (bullet at
			// root, header under a header here).
			caseName:    "cross-type swap header with bullet is allowed",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111","swap_with_uid":"bbbb2222.b1"}]`,
			wantOutline: `bullet yankee
header Beta lvl=1
  bullet xray
  header Alpha lvl=2
    bullet one
    bullet two
    bullet three
`,
		},
		{
			caseName:    "error: header cannot be moved under a bullet",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"bbbb2222","target_parent_uid":"aaaa1111.b0","target_index":0}]`,
			wantResp:    []string{"op 0 (source_uid bbbb2222): ERROR | move_item: header with UID `bbbb2222` cannot be moved under bullet `aaaa1111.b0`"},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			// Triage 91925568: plain text can never be a parent.
			caseName:    "error: plain text cannot be a target parent",
			fixtureName: "text",
			ops:         `[{"source_uid":"aaaa1111.b1","target_parent_uid":"aaaa1111.t0","target_index":0}]`,
			wantResp:    []string{"item with UID `aaaa1111.t0` (type text) cannot have children and is not a valid target parent"},
			wantOutline: `header Alpha lvl=1
  text plain body text
  bullet one
`,
		},
		{
			// Triage 91925568: an explicit empty target_parent_uid is
			// reported per-op, not silently treated as omitted.
			caseName:    "error: explicit empty target_parent_uid",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","target_parent_uid":"","target_index":0}]`,
			wantResp:    []string{MOVE_TOOL_EMPTY_TARGET_PARENT},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "error: explicit empty target_parent_uid with swap",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","swap_with_uid":"bbbb2222.b0","target_parent_uid":""}]`,
			wantResp:    []string{MOVE_TOOL_EMPTY_TARGET_PARENT},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			// Triage 91925568 polish: a move to the item's current
			// position is a no-op and must not count as affected.
			caseName:    "no-op move to current index does not count as affected",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","target_index":0}]`,
			wantResp:    []string{"affected_count:0"},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			caseName:    "no-op position top on first item does not count as affected",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b0","position":"top"}]`,
			wantResp:    []string{"affected_count:0"},
			wantOutline: bulletsOutlineOriginal,
		},
		{
			// Op 1 moves "three" first (counts 2); op 2 addresses
			// "one" by snapshot UID aaaa1111.b0 — it now already sits
			// at index 1, so op 2 is a no-op and adds nothing.
			caseName:    "batch real move then mid-batch no-op counts only the real move",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b2","target_index":0},{"source_uid":"aaaa1111.b0","target_index":1}]`,
			wantResp:    []string{"affected_count:2"},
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
			// Triage 91925568 polish: batch errors are attributed to
			// the faulty op by index and source_uid.
			caseName:    "batch error is attributed to the failing op index and source",
			fixtureName: "bullets",
			ops:         `[{"source_uid":"aaaa1111.b2","target_index":0},{"source_uid":"aaaa1111.b0","target_index":9}]`,
			wantResp:    []string{"op 1 (source_uid aaaa1111.b0):", fmt.Sprintf(MOVE_TOOL_INDEX_OUT_OF_RANGE, 9, NewUid("aaaa1111"), 2)},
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
			// Triage 91925568 polish: empty moves is an early-return
			// error; nothing is loaded or written.
			caseName:    "error: empty moves array",
			fixtureName: "bullets",
			ops:         `[]`,
			wantResp:    []string{MOVE_TOOL_EMPTY_MOVES},
			wantOutline: bulletsOutlineOriginal,
		},
	}

	subject := liveMoveTool{}
	harness := toolHarness{
		fixtureDir: filepath.Join("..", "..", "test_fixtures", "move"),
		invoke:     subject.move,
	}
	harness.RunCases(t, cases)
}
