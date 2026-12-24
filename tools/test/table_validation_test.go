package test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	orgmcp_types "github.com/p3rtang/org-mcp/orgmcp/types"
)

// tableValidationSubject is the interface under test for the
// b10 table-validation gaps: manage_table ops (plus one
// manage_bullet write-back for the ragged round-trip case),
// driven by raw wire JSON like batch_semantics_test.go.
type tableValidationSubject interface {
	table(t *testing.T, path, ops string) string
	bullet(t *testing.T, path, ops string) string
}

type tableValidationCase struct {
	caseName    string
	tool        string
	fixture     string // empty means tableValidationFixture
	ops         string
	wantResp    []string
	wantFile    []string
	wantFileNot []string
	wantExact   bool // file must remain byte-identical to the fixture
}

func (c tableValidationCase) name() string { return c.caseName }

// Fixture is in canonical rendered form (incl. the #+TYPE:
// line the renderer always writes) so rejected ops can be
// asserted byte-identical.
const tableValidationFixture = "* TODO Old header\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\n  #+NAME: t1\n  #+TYPE: \n  | A | B |\n  |---+---|\n  | 1 | 2 |\n"

const tableValidationNoTableFixture = "* TODO Old header\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\n  - [ ] a bullet\n"

const tableValidationRaggedFixture = "* TODO Old header\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\n  - [ ] a bullet\n  #+NAME: t1\n  | A | B |\n  |---+---|\n  | 1 | 2 | 3 |\n"

// Table validation gaps from 96523290.b10: duplicate/empty
// column names and over-long rows error instead of silently
// losing data; create with an empty header errors instead of
// writing stray pipe lines; ragged rows keep their extra
// cells through a write-back.
func TestTableValidationGaps(t *testing.T) {
	cases := []tableValidationCase{
		{
			caseName:  "add_col duplicate name errors and writes nothing",
			tool:      "table",
			ops:       `[{"method":"add_col","uid":"11111111.t1","col":2,"name":"A"}]`,
			wantResp:  []string{fmt.Sprintf(orgmcp_types.DUPLICATE_COLUMN_NAME, "A", "11111111.t1")},
			wantExact: true,
		},
		{
			caseName:  "update_col rename to existing name errors and writes nothing",
			tool:      "table",
			ops:       `[{"method":"update_col","uid":"11111111.t1","col":0,"name":"B"}]`,
			wantResp:  []string{fmt.Sprintf(orgmcp_types.DUPLICATE_COLUMN_NAME, "B", "11111111.t1")},
			wantExact: true,
		},
		{
			caseName:  "add_col empty name errors and writes nothing",
			tool:      "table",
			ops:       `[{"method":"add_col","uid":"11111111.t1","col":2,"name":""}]`,
			wantResp:  []string{fmt.Sprintf(orgmcp_types.EMPTY_COLUMN_NAME)},
			wantExact: true,
		},
		{
			caseName:    "update row with too many cells errors and keeps original row",
			tool:        "table",
			ops:         `[{"method":"update","uid":"11111111.t1","row":0,"cells":["9","9","extra"]}]`,
			wantResp:    []string{fmt.Sprintf(orgmcp_types.TOO_MANY_CELLS, 3, "11111111.t1", 2)},
			wantFile:    []string{"| 1 | 2 |"},
			wantFileNot: []string{"extra"},
		},
		{
			caseName:  "create with empty cells errors and writes nothing",
			tool:      "table",
			fixture:   tableValidationNoTableFixture,
			ops:       `[{"method":"create","uid":"11111111","name":"newt","cells":[]}]`,
			wantResp:  []string{fmt.Sprintf(orgmcp_types.EMPTY_TABLE_HEADER)},
			wantExact: true,
		},
		{
			caseName:  "create with all-blank cells errors and writes nothing",
			tool:      "table",
			fixture:   tableValidationNoTableFixture,
			ops:       `[{"method":"create","uid":"11111111","name":"newt","cells":["","  "]}]`,
			wantResp:  []string{fmt.Sprintf(orgmcp_types.EMPTY_TABLE_HEADER)},
			wantExact: true,
		},
		{
			caseName: "ragged row extra cells survive an unrelated write-back",
			tool:     "bullet",
			fixture:  tableValidationRaggedFixture,
			ops:      `[{"method":"add","parent":"11111111","content":"trigger write-back"}]`,
			wantFile: []string{"| 1 | 2 | 3 |", "trigger write-back"},
			wantResp: []string{"map[affected_count:1]"},
		},
	}
	subject := tableValidationSubject(liveBatch{})
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			fixture := tc.fixture
			if fixture == "" {
				fixture = tableValidationFixture
			}
			dir := writeOrgTree(t, map[string]string{"tasks.org": fixture})
			path := filepath.Join(dir, "tasks.org")
			var resp string
			switch tc.tool {
			case "table":
				resp = subject.table(t, path, tc.ops)
			case "bullet":
				resp = subject.bullet(t, path, tc.ops)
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
			if tc.wantExact && string(after) != fixture {
				t.Errorf("file changed on rejected op:\n got:\n%s\nwant:\n%s", after, fixture)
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
