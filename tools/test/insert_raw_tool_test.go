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
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/tools"
)

// liveInsertRawTool drives insert_raw by raw wire JSON (one op object,
// not a batch array); see toolcase_test.go.
type liveInsertRawTool struct{}

func (liveInsertRawTool) insert(t *testing.T, path, ops string) string {
	t.Helper()
	var input tools.InsertRawInputSchema
	if err := json.Unmarshal([]byte(ops), &input); err != nil {
		t.Fatal(err)
	}
	input.Path = path
	resp, err := tools.InsertRawTool.Callback(context.Background(), input, mcp.FuncOptions{})
	return callBatch(t, resp, err)
}

const insertRawBulletsOriginal = `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
`

func TestInsertRawTool(t *testing.T) {
	// The md table+codeblock fragment needs JSON-escaping (embedded
	// backticks rule out a raw string literal for the whole ops).
	mdTableContent, _ := json.Marshal("| A | B |\n|---|---|\n| 1 | 2 |\n\n```go\nfmt.Println(1)\n```\n")
	mdTableOps := `{"parent_uid":"aaaa1111","format":"md","content":` + string(mdTableContent) + `}`

	cases := []toolCase{
		{
			caseName:    "md bullet fragment appends under header by default",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"md","content":"- four\n- five\n"}`,
			wantResp:    []string{"affected_count:3"},
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
  bullet four
  bullet five
header Beta lvl=1
  bullet xray
  bullet yankee
`,
			wantPresentUIDs: []string{"aaaa1111.b3", "aaaa1111.b4"},
		},
		{
			caseName:    "org header subtree nests under header with levels shifted",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"org","content":"* Gamma\n- g1\n** Delta\n- d1\n"}`,
			wantResp:    []string{"affected_count:5"},
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
  header Gamma lvl=2
    bullet g1
    header Delta lvl=3
      bullet d1
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:    "md header subtree nests identically (cross-format translation)",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"md","content":"# Gamma\n- g1\n## Delta\n- d1\n"}`,
			wantResp:    []string{"affected_count:5"},
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
  header Gamma lvl=2
    bullet g1
    header Delta lvl=3
      bullet d1
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:    "target_index 0 inserts at the top",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"org","content":"- zero\n","target_index":0}`,
			wantResp:    []string{"affected_count:2"},
			wantOutline: `header Alpha lvl=1
  bullet zero
  bullet one
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:    "before_uid inserts before the anchor sibling",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"md","content":"- mid\n","before_uid":"aaaa1111.b1"}`,
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet mid
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:    "bullet fragment nests under a bullet",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111.b0","format":"md","content":"- nested\n"}`,
			wantResp:    []string{"affected_count:2"},
			wantOutline: `header Alpha lvl=1
  bullet one
    bullet nested
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:    "header fragment appends at the file root",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"0","format":"org","content":"* Gamma\n- g1\n"}`,
			wantResp:    []string{"affected_count:2"},
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
header Gamma lvl=1
  bullet g1
`,
		},
		{
			// Root append regression (battle-test refinements): a
			// bullet appended under the root rendered as preamble
			// but reported a slice-order UID (0.b3) that did not
			// resolve after reload (actual 0.b0). Positional indexes
			// now follow render order, so the response UID resolves.
			caseName:    "bullet appended under the root resolves after reload",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"0","format":"org","content":"- rootbit\n"}`,
			wantResp:    []string{"affected_count:1", "0.b0,rootbit"},
			wantOutline: `bullet rootbit
header Alpha lvl=1
  bullet one
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
`,
			wantPresentUIDs: []string{"0.b0"},
		},
		{
			caseName:    "text appended under the root resolves after reload",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"0","format":"md","content":"preamble text\n"}`,
			wantPresentUIDs: []string{"0.t0"},
			wantOutline: `text preamble text
header Alpha lvl=1
  bullet one
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			// Lazy-continuation regression (battle-test refinements):
			// md parses `outro para` as a child of the last bullet;
			// org rendering must indent it under that bullet so the
			// saved file reparses with the same parentage instead of
			// demoting it to header-level text.
			caseName:    "md lazy continuation stays under its bullet in an org file",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"md","content":"- item a\n- item b\noutro para\n"}`,
			wantResp:    []string{"affected_count:4"},
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
  bullet item a
  bullet item b
    text outro para
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			// Ragged-table regression: an over-wide md row must keep
			// its extra cell in both destination formats (the md
			// parser used to truncate to header width silently).
			// Org rendering widens the header row to fit; md renders
			// rows as-is — hence per-format outlines.
			caseName:    "md ragged table row keeps its extra cell (org dest)",
			fixtureName: "bullets",
			formats:     []string{".org"},
			ops:         `{"parent_uid":"aaaa1111","format":"md","content":"| A | B |\n|---|---|\n| 1 | 2 | EXTRA |\n"}`,
			wantFile:    []string{"EXTRA"},
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
  table | A | B |  |
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:    "md ragged table row keeps its extra cell (md dest)",
			fixtureName: "bullets",
			formats:     []string{".md"},
			ops:         `{"parent_uid":"aaaa1111","format":"md","content":"| A | B |\n|---|---|\n| 1 | 2 | EXTRA |\n"}`,
			wantFile:    []string{"EXTRA"},
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
  table | A | B |
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			// HR/setext regression (battle-test refinements): a
			// blank-separated md --- is a Divider that round-trips
			// through org rendering (was: text -> bullet on reload);
			// a setext underline becomes a header.
			caseName:    "md thematic break grafts as a divider in both formats",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"md","content":"para one\n\n---\n\npara two\n"}`,
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
  text para one
  divider -----
  text para two
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:    "md setext heading grafts as a header in both formats",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"md","content":"Setext Two\n---\n\nunder two\n"}`,
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
  header Setext Two lvl=2
    text under two
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:    "org divider grafts into a markdown file as a divider",
			fixtureName: "bullets",
			formats:     []string{".md"},
			ops:         `{"parent_uid":"aaaa1111","format":"org","content":"-----\n"}`,
			wantFile:    []string{"\n---\n"},
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
  divider -----
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			// Empty-title headers are syntactically tolerated by both
			// front-ends but rejected at graft time, matching every
			// add tool's empty-content refusal.
			caseName:    "error: empty-title header in fragment is rejected",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"org","content":"**\n- x\n"}`,
			wantResp:    []string{INSERT_RAW_EMPTY_HEADER},
			wantOutline: insertRawBulletsOriginal,
		},
		{
			// Round-2 regression: a setext underline after a bullet's
			// lazy continuation line must not promote the line out
			// of the bullet into a sibling header.
			caseName:    "md lazy continuation with underline stays in its bullet",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"md","content":"- bullet para\nstill para\n---\n\n- next item\n"}`,
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
  bullet bullet para
    text still para
  divider -----
  bullet next item
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			// Unrepresentable explicit addressing (refinements-2 b4):
			// position bottom at the root promises the last slot,
			// but root content can only render as preamble.
			caseName:    "error: explicit bottom at root for text is rejected",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"0","format":"md","content":"preamble text\n","position":"bottom"}`,
			wantResp:    []string{fmt.Sprintf(INSERT_RAW_UNREPRESENTABLE, "file", NewUid("0"))},
			wantOutline: insertRawBulletsOriginal,
		},
		{
			caseName:    "error: header fragment at target_index 0 above body bullets is rejected",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"org","content":"* NewHead\n- x\n","target_index":0}`,
			wantResp:    []string{fmt.Sprintf(INSERT_RAW_UNREPRESENTABLE, "header", NewUid("aaaa1111"))},
			wantOutline: insertRawBulletsOriginal,
		},
		{
			caseName:    "error: header fragment under a bullet parent is rejected",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111.b0","format":"org","content":"* Nope\n"}`,
			wantResp:    []string{fmt.Sprintf(INSERT_RAW_ILLEGAL_CHILD, "header `Nope`", "bullet", NewUid("aaaa1111.b0"))},
			wantOutline: insertRawBulletsOriginal,
		},
		{
			caseName:    "error: header ID collision rejects the whole fragment",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"bbbb2222","format":"org","content":"* Dup\n:PROPERTIES:\n:ID: aaaa1111\n:END:\n- x\n"}`,
			wantResp:    []string{fmt.Sprintf(INSERT_RAW_ID_COLLISION, NewUid("aaaa1111"))},
			wantOutline: insertRawBulletsOriginal,
		},
		{
			caseName:    "error: invalid format",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"rst","content":"- x\n"}`,
			wantResp:    []string{fmt.Sprintf(INSERT_RAW_INVALID_FORMAT, "rst")},
			wantOutline: insertRawBulletsOriginal,
		},
		{
			caseName:    "error: empty content",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"org","content":"\n\n"}`,
			wantResp:    []string{INSERT_RAW_EMPTY_CONTENT},
			wantOutline: insertRawBulletsOriginal,
		},
		{
			caseName:    "error: empty parent_uid",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"","format":"org","content":"- x\n"}`,
			wantResp:    []string{INSERT_RAW_EMPTY_PARENT},
			wantOutline: insertRawBulletsOriginal,
		},
		{
			caseName:    "error: conflicting addressing modes",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"org","content":"- x\n","target_index":0,"before_uid":"aaaa1111.b1"}`,
			wantResp:    []string{fmt.Sprintf(INSERT_RAW_MODE_CONFLICT, 2)},
			wantOutline: insertRawBulletsOriginal,
		},
		{
			caseName:    "error: parent not found",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"zzzz9999","format":"org","content":"- x\n"}`,
			wantResp:    []string{fmt.Sprintf(INSERT_RAW_PARENT_NOT_FOUND, NewUid("zzzz9999"))},
			wantOutline: insertRawBulletsOriginal,
		},
		{
			caseName:    "error: target_index out of range",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"org","content":"- x\n","target_index":9}`,
			wantResp:    []string{fmt.Sprintf(INSERT_RAW_INDEX_OUT_OF_RANGE, 9, NewUid("aaaa1111"), 3)},
			wantOutline: insertRawBulletsOriginal,
		},
		{
			caseName:    "error: anchor is not a child of the parent",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"org","content":"- x\n","before_uid":"bbbb2222.b0"}`,
			wantResp:    []string{fmt.Sprintf(INSERT_RAW_ANCHOR_NOT_IN_PARENT, NewUid("bbbb2222.b0"), NewUid("aaaa1111"))},
			wantOutline: insertRawBulletsOriginal,
		},
		{
			// Explicit cross-format rendering checks: an md fragment
			// into an org file renders org stars, an org fragment
			// into an md file renders md hashes.
			caseName:       "md fragment renders as org in an org file",
			fixtureContent: "* Alpha\n:PROPERTIES:\n:ID: aaaa1111\n:END:\n- one\n",
			fixtureFile:    "tasks.org",
			ops:            `{"parent_uid":"aaaa1111","format":"md","content":"# Gamma\n- g1\n"}`,
			wantFile:       []string{"** Gamma", "- g1"},
			wantOutline: `header Alpha lvl=1
  bullet one
  header Gamma lvl=2
    bullet g1
`,
		},
		{
			caseName:       "org fragment renders as markdown in an md file",
			fixtureContent: "# Alpha <!-- ID: aaaa1111 -->\n- one\n",
			fixtureFile:    "tasks.md",
			ops:            `{"parent_uid":"aaaa1111","format":"org","content":"* Gamma\n- g1\n"}`,
			wantFile:       []string{"## Gamma", "- g1"},
			wantOutline: `header Alpha lvl=1
  bullet one
  header Gamma lvl=2
    bullet g1
`,
		},
		{
			// Regression (battle-test refinements): an org fragment
			// without a trailing newline used to parse to nothing
			// (single-line) or silently drop its last line.
			caseName:    "org fragment without trailing newline keeps its last bullet",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"org","content":"- four\n- dangling"}`,
			wantResp:    []string{"affected_count:3"},
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
  bullet four
  bullet dangling
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:    "single-line org fragment without trailing newline is not empty",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"bbbb2222","format":"org","content":"- solo"}`,
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet yankee
  bullet solo
`,
		},
		{
			caseName:    "flush-left nested org fragment keeps its nesting",
			fixtureName: "bullets",
			ops:         `{"parent_uid":"aaaa1111","format":"org","content":"- aa\n  - bb\n- cc\n"}`,
			wantOutline: `header Alpha lvl=1
  bullet one
  bullet two
  bullet three
  bullet aa
    bullet bb
  bullet cc
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:       "md table and codeblock render as org in an org file",
			fixtureContent: "* Alpha\n:PROPERTIES:\n:ID: aaaa1111\n:END:\n- one\n",
			fixtureFile:    "tasks.org",
			ops:            mdTableOps,
			wantFile:       []string{"| A | B |", "#+BEGIN_SRC go", "fmt.Println(1)"},
			wantOutline: `header Alpha lvl=1
  bullet one
  table | A | B |
  codeblock CODE BLOCK ; LANG=` + "`go`; FIRST LINE: fmt.Println(1)" + `
`,
		},
		{
			caseName:       "org table and codeblock render as markdown in an md file",
			fixtureContent: "# Alpha <!-- ID: aaaa1111 -->\n- one\n",
			fixtureFile:    "tasks.md",
			ops:            `{"parent_uid":"aaaa1111","format":"org","content":"| A | B |\n|---+---|\n| 1 | 2 |\n\n#+BEGIN_SRC go\nfmt.Println(1)\n#+END_SRC\n"}`,
			wantFile:       []string{"| A | B |", "```go", "fmt.Println(1)"},
			wantOutline: `header Alpha lvl=1
  bullet one
  table | A | B |
  codeblock CODE BLOCK ; LANG=` + "`go`; FIRST LINE: fmt.Println(1)" + `
`,
		},
		{
			caseName:       "plain text fragment nests under a bullet with working indent",
			fixtureContent: "* Alpha\n:PROPERTIES:\n:ID: aaaa1111\n:END:\n- one\n",
			fixtureFile:    "tasks.org",
			ops:            `{"parent_uid":"aaaa1111.b0","format":"md","content":"hello text\n"}`,
			wantResp:       []string{"affected_count:2"},
			wantOutline: `header Alpha lvl=1
  bullet one
    text hello text
`,
		},
		{
			caseName:       "error: leaf text item cannot be a parent",
			fixtureContent: "* Alpha\n:PROPERTIES:\n:ID: aaaa1111\n:END:\nplain body\n",
			fixtureFile:    "tasks.org",
			ops:            `{"parent_uid":"aaaa1111.t0","format":"org","content":"- x\n"}`,
			wantResp:       []string{fmt.Sprintf(INSERT_RAW_INVALID_PARENT, NewUid("aaaa1111.t0"), "text")},
			wantOutline: `header Alpha lvl=1
  text plain body
`,
		},
	}

	harness := toolHarness{
		fixtureDir: filepath.Join("..", "..", "test_fixtures", "insert_raw"),
		invoke:     liveInsertRawTool{}.insert,
	}
	harness.RunCases(t, cases)
}

// A bullet appended under a header that already has a subheader must
// not count the subheader in its positional index: render order puts
// the header's body before its subheaders, so the reloaded file
// assigns body indexes among body items only. Sequential insert_raw
// calls build exactly that slice shape ([body, subheader, bullet]).
func TestInsertRawAppendUnderHeaderWithSubheaderUIDStable(t *testing.T) {
	original := "* Alpha\n:PROPERTIES:\n:ID: aaaa1111\n:END:\n- one\n- two\n- three\n"
	dir := writeOrgTree(t, map[string]string{"tasks.org": original})
	path := filepath.Join(dir, "tasks.org")

	resp := liveInsertRawTool{}.insert(t, path, `{"parent_uid":"aaaa1111","format":"org","content":"* Gamma\n- g1\n"}`)
	if !strings.Contains(resp, "Gamma") {
		t.Fatalf("subheader insert failed:\n%s", resp)
	}
	resp = liveInsertRawTool{}.insert(t, path, `{"parent_uid":"aaaa1111","format":"org","content":"- latebit\n"}`)
	if want := "aaaa1111.b3,latebit"; !strings.Contains(resp, want) {
		t.Fatalf("expected %q in response (subheader must not consume a positional index), got:\n%s", want, resp)
	}
}

// Rejected grafts must leave the destination file byte-identical:
// the tool returns the error without writing.
func TestInsertRawRejectedLeavesFileUntouched(t *testing.T) {
	original := "* Alpha\n:PROPERTIES:\n:ID: aaaa1111\n:END:\n- one\n"
	dir := writeOrgTree(t, map[string]string{"tasks.org": original})
	path := filepath.Join(dir, "tasks.org")

	rejections := []struct{ name, ops string }{
		{"header under bullet", `{"parent_uid":"aaaa1111.b0","format":"org","content":"* Nope\n"}`},
		{"id collision", `{"parent_uid":"0","format":"org","content":"* Dup\n:PROPERTIES:\n:ID: aaaa1111\n:END:\n"}`},
	}
	for _, tc := range rejections {
		t.Run(tc.name, func(t *testing.T) {
			resp := liveInsertRawTool{}.insert(t, path, tc.ops)
			if want := "ERROR | insert_raw:"; !strings.Contains(resp, want) {
				t.Fatalf("expected %q in response, got:\n%s", want, resp)
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != original {
				t.Fatalf("rejected insert modified the file:\n--- before ---\n%s\n--- after ---\n%s", original, after)
			}
		})
	}
}
