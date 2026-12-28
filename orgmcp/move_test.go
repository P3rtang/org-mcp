package orgmcp_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/internal/testutil"
	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

// moveSubject is the interface under test: parse a fixture file, apply a
// move operation, and inspect the resulting tree.
type moveSubject interface {
	parse(t *testing.T, fixture string) *orgmcp.OrgFile
	apply(t *testing.T, of *orgmcp.OrgFile, parentUID string, op MoveOperation) error
}

type liveMove struct{}

func (liveMove) parse(t *testing.T, fixture string) *orgmcp.OrgFile {
	t.Helper()
	path := filepath.Join("..", "test_fixtures", "move", fixture)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), path, strings.NewReader(string(content))).Split()
	if err != nil {
		t.Fatalf("parse fixture %s: %v", path, err)
	}
	return of
}

// apply runs op on the named parent (the OrgFile root when parentUID is
// empty), mirroring how the tool layer will dispatch moves.
func (liveMove) apply(t *testing.T, of *orgmcp.OrgFile, parentUID string, op MoveOperation) error {
	t.Helper()
	if parentUID == "" {
		return of.Move(op)
	}
	parent, ok := of.GetUid(NewUid(parentUID)).Split()
	if !ok {
		t.Fatalf("fixture parent UID %s not found", parentUID)
	}
	return parent.Move(op)
}

type moveCase struct {
	caseName        string
	fixture         string // base name under test_fixtures/move (no extension)
	formats         []string
	parentUID       string
	op              MoveOperation
	wantOutline     string
	roundTrip       bool // render the moved tree, reparse it, and require the same outline
	wantErrExact    string
	wantErrContains string
	check           func(t *testing.T, of *orgmcp.OrgFile)
}

func (c moveCase) Name() string { return c.caseName }

func (c moveCase) formatsOrDefault() []string {
	if len(c.formats) > 0 {
		return c.formats
	}
	return []string{".org", ".md"}
}

func (c moveCase) Run(t *testing.T) {
	subject := liveMove{}
	for _, ext := range c.formatsOrDefault() {
		t.Run(ext, func(t *testing.T) {
			of := subject.parse(t, c.fixture+ext)
			err := subject.apply(t, of, c.parentUID, c.op)

			checks := []testutil.Check{}
			switch {
			case c.wantErrExact != "":
				checks = append(checks, testutil.ErrExact(err, c.wantErrExact))
			case c.wantErrContains != "":
				checks = append(checks, testutil.ErrContains(err, c.wantErrContains))
			default:
				checks = append(checks, testutil.NoErr(err))
			}
			if c.wantOutline != "" {
				checks = append(checks, testutil.StringEqual(testutil.OutlineOf(of), c.wantOutline))
			}
			if c.roundTrip && c.wantOutline != "" {
				var rendered strings.Builder
				of.Render(&rendered, -1)
				ext := ".org"
				if of.FileType() == MarkdownSourceFormat {
					ext = ".md"
				}
				reparsed, parseErr := orgmcp.OrgFileFromReaderForPath(context.Background(), "fixture"+ext, strings.NewReader(rendered.String())).Split()
				if parseErr != nil {
					t.Fatalf("rendered moved tree does not reparse: %v\nrendered:\n%s", parseErr, rendered.String())
				}
				checks = append(checks, testutil.StringEqual(testutil.OutlineOf(reparsed), c.wantOutline))
			}
			if c.check != nil {
				check := c.check
				checks = append(checks, testutil.Custom(func(t *testing.T) { check(t, of) }))
			}
			testutil.CheckAll(t, checks...)
		})
	}
}

func TestMove(t *testing.T) {
	cases := []moveCase{
		{
			caseName:  "same-parent index reorder moves bullet to final position",
			fixture:   "bullets",
			parentUID: "aaaa1111",
			op:        NewMoveOperation(NewIndexOperation(NewUid("aaaa1111.b0"), 2)),
			wantOutline: `header Alpha lvl=1
  bullet two
  bullet three
  bullet one
header Beta lvl=1
  bullet xray
  bullet yankee
`,
		},
		{
			caseName:  "same-parent swap exchanges two bullets",
			fixture:   "bullets",
			parentUID: "aaaa1111",
			op:        NewMoveOperation(NewSwapOperation(NewUid("aaaa1111.b0"), NewUid("aaaa1111.b2"))),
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
			caseName:  "same-parent relative move shifts bullet by offset",
			fixture:   "bullets",
			parentUID: "aaaa1111",
			op:        NewMoveOperation(NewIndexRelativeOperation(NewUid("aaaa1111.b2"), -1)),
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
			caseName: "cross-parent bullet move inserts at raw index without duplicating",
			fixture:  "bullets",
			op:       NewMoveOperation(NewSwapParentOperation(NewUid("aaaa1111.b0"), NewUid("bbbb2222"), 1)),
			wantOutline: `header Alpha lvl=1
  bullet two
  bullet three
header Beta lvl=1
  bullet xray
  bullet one
  bullet yankee
`,
			check: func(t *testing.T, of *orgmcp.OrgFile) {
				// Snapshot-ID invariant: the pre-move UID still resolves
				// through the OrgFile items map mid-call, while the
				// parent pointer already reflects the new parent.
				item, ok := of.GetUid(NewUid("aaaa1111.b0")).Split()
				if !ok {
					t.Fatalf("pre-move UID aaaa1111.b0 no longer resolves after move")
				}
				if item.Preview(60) != "one" {
					t.Fatalf("resolved item preview = %q, want %q", item.Preview(60), "one")
				}
				if item.ParentUid() != NewUid("bbbb2222") {
					t.Fatalf("moved bullet ParentUid = %s, want bbbb2222", item.ParentUid())
				}
				// Indexes track slice positions after the move: the
				// inserted bullet derives its final UID (position 1),
				// and the displaced sibling shifts to position 2.
				if item.Uid() != NewUid("bbbb2222.b1") {
					t.Fatalf("moved bullet Uid = %s, want bbbb2222.b1", item.Uid())
				}
				sibling, ok := of.GetUid(NewUid("bbbb2222.b1")).Split()
				if !ok || sibling.Uid() != NewUid("bbbb2222.b2") {
					t.Fatalf("displaced sibling yankee Uid = %s, want bbbb2222.b2", sibling.Uid())
				}
			},
		},
		{
			caseName: "cross-parent header move shifts subtree levels recursively",
			fixture:  "headers",
			op:       NewMoveOperation(NewSwapParentOperation(NewUid("aaaa1111"), NewUid("dddd4444"), 0)),
			wantOutline: `header Beta lvl=1
  header BetaChild lvl=2
    header Alpha lvl=3
      header Child lvl=4
`,
		},
		{
			caseName:  "cross-parent demote header subtree with text paragraph round-trips",
			fixture:   "headers_text",
			op:        NewMoveOperation(NewSwapParentOperation(NewUid("topb"), NewUid("topa"), 0)),
			roundTrip: true,
			wantOutline: `header TopA lvl=1
  header TopB lvl=2
    bullet topb bullet
    header ChildC lvl=3
      text childc para
      bullet childc bullet checked
      bullet childc bullet plain
      header GrandD lvl=4
        bullet grandd bullet
`,
		},
		{
			caseName:  "cross-parent promote header subtree with text paragraph round-trips",
			fixture:   "headers_text",
			op:        NewMoveOperation(NewSwapParentOperation(NewUid("childc"), NewUid(0), 0)),
			roundTrip: true,
			wantOutline: `header ChildC lvl=1
  text childc para
  bullet childc bullet checked
  bullet childc bullet plain
  header GrandD lvl=2
    bullet grandd bullet
header TopA lvl=1
header TopB lvl=1
  bullet topb bullet
`,
		},
		{
			caseName:  "cross-parent bullet moved before text paragraph round-trips",
			fixture:   "bullet_text",
			op:        NewMoveOperation(NewSwapParentOperation(NewUid("aaaa1111.b0"), NewUid("bbbb2222"), 0)),
			roundTrip: true,
			wantOutline: `header Alpha lvl=1
header Beta lvl=1
  bullet one
  text Beta para.
  bullet beta bullet0
`,
		},
		{
			caseName:     "cross-parent move into own subtree is a cycle error",
			fixture:      "headers",
			op:           NewMoveOperation(NewSwapParentOperation(NewUid("aaaa1111"), NewUid("cccc3333"), 0)),
			wantErrExact: fmt.Sprintf(MOVE_CYCLE, NewUid("aaaa1111"), NewUid("cccc3333")),
		},
		{
			caseName:        "header cannot be moved under a bullet",
			fixture:         "bullets",
			op:              NewMoveOperation(NewSwapParentOperation(NewUid("bbbb2222"), NewUid("aaaa1111.b0"), 0)),
			wantErrContains: "cannot be moved under bullet",
		},
		{
			caseName:        "plain text cannot be a target parent",
			fixture:         "text",
			op:              NewMoveOperation(NewSwapParentOperation(NewUid("aaaa1111.b1"), NewUid("aaaa1111.t0"), 0)),
			wantErrContains: "cannot have children",
		},
		{
			caseName:        "cross-parent index out of range",
			fixture:         "bullets",
			op:              NewMoveOperation(NewSwapParentOperation(NewUid("aaaa1111.b0"), NewUid("bbbb2222"), 99)),
			wantErrContains: "out of range",
		},
		{
			caseName:        "same-parent index out of range",
			fixture:         "bullets",
			parentUID:       "aaaa1111",
			op:              NewMoveOperation(NewIndexOperation(NewUid("aaaa1111.b0"), 99)),
			wantErrContains: "out of range",
		},
		{
			caseName:     "swap-parent on a header is rejected",
			fixture:      "bullets",
			parentUID:    "aaaa1111",
			op:           NewMoveOperation(NewSwapParentOperation(NewUid("aaaa1111.b0"), NewUid("bbbb2222"), 0)),
			wantErrExact: fmt.Sprintf(MOVE_CROSS_PARENT_ROOT, NewUid("aaaa1111")),
		},
		{
			caseName:     "cross-parent source not found",
			fixture:      "bullets",
			op:           NewMoveOperation(NewSwapParentOperation(NewUid("zzzz9999"), NewUid("bbbb2222"), 0)),
			wantErrExact: fmt.Sprintf(MOVE_SOURCE_NOT_FOUND, NewUid("zzzz9999")),
		},
		{
			caseName:     "OrgFile root cannot be moved",
			fixture:      "bullets",
			op:           NewMoveOperation(NewSwapParentOperation(NewUid(0), NewUid("bbbb2222"), 0)),
			wantErrExact: MOVE_ROOT,
		},
	}

	testutil.RunCases(t, cases)
}
