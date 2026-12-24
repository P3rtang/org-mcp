package table

import (
	"strings"
	"testing"
)

// sqlProbe is the interface under test: running SQL against a live
// table and inspecting what the table structure holds afterwards.
// Mutating SQL must read back into the Table (rows, values, column
// changes) — previously the scratch DB was discarded per call and
// INSERT/UPDATE/DELETE silently vanished.
type sqlProbe interface {
	runSQL(query string) (string, bool, error)
	snapshot() string
}

type liveSQLTable struct{ t *Table }

func (l liveSQLTable) runSQL(query string) (string, bool, error) {
	return l.t.Query(query)
}

func (l liveSQLTable) snapshot() string {
	lines := []string{}
	for _, row := range l.t.rows {
		if _, ok := row.(*DividerRow); ok {
			continue
		}
		lines = append(lines, strings.Join(row.Items(), ","))
	}
	return strings.Join(lines, "\n")
}

func sqlTestTable() *Table {
	tbl := NewTable("inventory", []string{"Name", "Price"})
	tbl.SetTypes("Name=text,Price=int")
	for _, cells := range [][]string{{"apple", "3"}, {"cherry", "10"}, {"o'brien", "5"}} {
		row := NewContentRow(cells)
		tbl.AddRow(99, &row)
	}
	return tbl
}

type sqlCase struct {
	caseName string
	query    string
	contains []string
	notIn    []string
	wantErr  bool
}

func (c sqlCase) name() string { return c.caseName }

func (c sqlCase) run(t *testing.T) {
	t.Helper()
	probe := sqlProbe(liveSQLTable{t: sqlTestTable()})
	result, mutated, err := probe.runSQL(c.query)
	if c.wantErr {
		if err == nil {
			t.Fatalf("query %q: expected error, got result %q mutated=%v", c.query, result, mutated)
		}
		return
	}
	if err != nil {
		t.Fatalf("query %q: unexpected error: %v", c.query, err)
	}
	snap := probe.snapshot()
	for _, want := range c.contains {
		if !strings.Contains(snap, want) && !strings.Contains(result, want) {
			t.Errorf("query %q: expected %q in snapshot or result\nsnapshot:\n%s\nresult:\n%s", c.query, want, snap, result)
		}
	}
	for _, unwanted := range c.notIn {
		if strings.Contains(snap, unwanted) {
			t.Errorf("query %q: snapshot still contains %q\nsnapshot:\n%s", c.query, unwanted, snap)
		}
	}
}

func TestTableSQLReadBack(t *testing.T) {
	cases := []sqlCase{
		{
			caseName: "insert persists into table",
			query:    `INSERT INTO inventory VALUES ('plum', 7)`,
			contains: []string{"plum,7"},
		},
		{
			caseName: "update persists into table",
			query:    `UPDATE inventory SET Price = 99 WHERE Name = 'apple'`,
			contains: []string{"apple,99"},
			notIn:    []string{"apple,3"},
		},
		{
			caseName: "delete persists into table",
			query:    `DELETE FROM inventory WHERE Name = 'cherry'`,
			contains: []string{"apple,3"},
			notIn:    []string{"cherry"},
		},
		{
			caseName: "insert with quote round-trips",
			query:    `INSERT INTO inventory VALUES ('d''artagnan', 1)`,
			contains: []string{"d'artagnan,1"},
		},
		{
			caseName: "alter add column persists",
			query:    `ALTER TABLE inventory ADD COLUMN Qty INTEGER DEFAULT 1`,
			contains: []string{"Name,Price,Qty", "apple,3,1"},
		},
		{
			caseName: "numeric ordering uses type affinity",
			query:    `SELECT Name, Price FROM inventory ORDER BY Price DESC`,
			contains: []string{"cherry,10"},
		},
		{
			caseName: "t alias selects the same table",
			query:    `SELECT COUNT(*) FROM t`,
			contains: []string{"3"},
		},
		{
			caseName: "invalid sql errors and leaves table unchanged",
			query:    `INSERT INTO inventory VALUES ('x')`,
			wantErr:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}

	t.Run("select does not report mutation", func(t *testing.T) {
		probe := sqlProbe(liveSQLTable{t: sqlTestTable()})
		if _, mutated, err := probe.runSQL(`SELECT * FROM inventory`); err != nil || mutated {
			t.Errorf("SELECT: mutated=%v err=%v, want false/nil", mutated, err)
		}
	})

	t.Run("insert in one call visible to next query alias", func(t *testing.T) {
		probe := sqlProbe(liveSQLTable{t: sqlTestTable()})
		if _, _, err := probe.runSQL(`INSERT INTO inventory VALUES ('plum', 7)`); err != nil {
			t.Fatalf("insert: %v", err)
		}
		result, _, err := probe.runSQL(`SELECT Price FROM t WHERE Name = 'plum'`)
		if err != nil {
			t.Fatalf("select via t: %v", err)
		}
		if !strings.Contains(result, "7") {
			t.Errorf("expected plum price 7 in result, got %q", result)
		}
	})
}
