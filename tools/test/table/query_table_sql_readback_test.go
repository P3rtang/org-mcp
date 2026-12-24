package table_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/mcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/tools"
)

// sqlPersistSubject is the interface under test: running SQL
// through query_table against a real file and reading the file
// back from disk. Mutating statements must persist; SELECTs must
// not change content.
type sqlPersistSubject interface {
	run(path string, uid Uid, queries ...string) (fileContent string, response string, err error)
}

type sqlPersistRunner struct{}

func (sqlPersistRunner) run(path string, uid Uid, queries ...string) (string, string, error) {
	input := tools.QueryTableInput{Path: path, HideTypes: true}
	for _, q := range queries {
		input.Queries = append(input.Queries, intoTableOneOfArray(tools.QueryTableSql{Uid: uid, Method: "sql", Query: q})...)
	}
	resp, err := tools.QueryTableTool.Callback(context.Background(), input, mcp.FuncOptions{})
	if err != nil {
		return "", "", err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	parts := []string{}
	for _, r := range resp {
		if s, ok := r.(string); ok {
			parts = append(parts, s)
		}
	}
	return string(raw), strings.Join(parts, "\n"), nil
}

type sqlPersistCase struct {
	caseName string
	f_suffix string
	fixture  string
	uid      Uid
	queries  []string
	contains []string
	notIn    []string
}

func (c sqlPersistCase) name() string { return c.caseName }

func (c sqlPersistCase) run(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t"+c.f_suffix)
	if err := os.WriteFile(path, []byte(c.fixture), 0o644); err != nil {
		t.Fatal(err)
	}
	content, response, err := sqlPersistSubject(sqlPersistRunner{}).run(path, c.uid, c.queries...)
	if err != nil {
		t.Fatalf("run: %v (response %q)", err, response)
	}
	for _, want := range c.contains {
		if !strings.Contains(content, want) && !strings.Contains(response, want) {
			t.Errorf("expected %q on disk or in response\nfile:\n%s\nresponse:\n%s", want, content, response)
		}
	}
	for _, unwanted := range c.notIn {
		if strings.Contains(content, unwanted) {
			t.Errorf("file unexpectedly contains %q:\n%s", unwanted, content)
		}
	}
}

const sqlPersistOrg = "* TODO Head\n  :PROPERTIES:\n  :ID: 77777777\n  :END:\n  #+NAME: inventory\n  #+TYPE: Name=text,Price=int\n  | Name | Price |\n  |------+-------|\n  | apple | 3 |\n"

const sqlPersistMd = "# Head <!-- ID: 88888888 -->\n\n<!-- #+NAME: inventory; #+TYPE: Name=text,Price=int -->\n| Name | Price |\n| --- | --- |\n| apple | 3 |\n"

func TestQueryTableSQLPersistsToFile(t *testing.T) {
	cases := []sqlPersistCase{
		{
			caseName: "org insert persists to disk",
			f_suffix: ".org", fixture: sqlPersistOrg, uid: NewUid("77777777.inventory"),
			queries:  []string{`INSERT INTO inventory VALUES ('plum', 7)`},
			contains: []string{"plum"},
		},
		{
			caseName: "md update persists to disk",
			f_suffix: ".md", fixture: sqlPersistMd, uid: NewUid("88888888.inventory"),
			queries:  []string{`UPDATE inventory SET Price = 42 WHERE Name = 'apple'`},
			contains: []string{"42"},
			notIn:    []string{"| apple | 3 |"},
		},
		{
			caseName: "insert visible to select in same call",
			f_suffix: ".org", fixture: sqlPersistOrg, uid: NewUid("77777777.inventory"),
			queries: []string{
				`INSERT INTO inventory VALUES ('plum', 7)`,
				`SELECT Price FROM t WHERE Name = 'plum'`,
			},
			contains: []string{"plum"},
		},
		{
			caseName: "org delete persists to disk",
			f_suffix: ".org", fixture: sqlPersistOrg, uid: NewUid("77777777.inventory"),
			queries: []string{`DELETE FROM inventory`},
			notIn:   []string{"apple"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}
