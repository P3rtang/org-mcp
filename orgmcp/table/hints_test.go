package table

import "testing"

// hintsSubject is the interface under test: the ColumnHints
// structure's SQL generation and value conversion, with all SQL
// safety encapsulated inside it.
type hintsSubject interface {
	defs(types string, columns []string, rows [][]string) string
	value(types, col, cell string) any
	typesString(types string, columns []string) string
}

type liveHints struct{}

func (liveHints) defs(types string, columns []string, rows [][]string) string {
	hints := ParseColumnHints(types).WithInference(columns, testRows(rows))
	return hints.ColumnDefsSQL(columns)
}

func (liveHints) value(types, col, cell string) any {
	return ParseColumnHints(types).Value(col, cell)
}

func (liveHints) typesString(types string, columns []string) string {
	return ParseColumnHints(types).TypesString(columns)
}

func testRows(cells [][]string) []TableRow {
	rows := []TableRow{}
	for _, c := range cells {
		row := NewContentRow(c)
		rows = append(rows, &row)
	}
	return rows
}

type hintsCase struct {
	caseName string
	types    string
	columns  []string
	rows     [][]string
	wantDefs string
}

func (c hintsCase) name() string { return c.caseName }

func (c hintsCase) run(t *testing.T) {
	t.Helper()
	subject := hintsSubject(liveHints{})
	if got := subject.defs(c.types, c.columns, c.rows); got != c.wantDefs {
		t.Errorf("ColumnDefsSQL(%q, %v) = %q, want %q", c.types, c.columns, got, c.wantDefs)
	}
}

func TestColumnHintsDefs(t *testing.T) {
	cases := []hintsCase{
		{
			caseName: "declared hints map to affinities",
			types:    "Name=text,Price=int,Ratio=float,Flag=bool",
			columns:  []string{"Name", "Price", "Ratio", "Flag"},
			rows:     [][]string{{"a", "1", "1.5", "true"}},
			wantDefs: `"Name" TEXT,"Price" INTEGER,"Ratio" REAL,"Flag" INTEGER`,
		},
		{
			caseName: "missing hints inferred from data",
			types:    "",
			columns:  []string{"Name", "Count", "Score"},
			rows:     [][]string{{"a", "1", "1.5"}, {"b", "2", "2.5"}},
			wantDefs: `"Name" TEXT,"Count" INTEGER,"Score" REAL`,
		},
		{
			caseName: "identifiers are quoted safely",
			types:    "",
			columns:  []string{`we"ird`, "x); DROP TABLE t; --"},
			rows:     [][]string{{"a", "b"}},
			wantDefs: `"we""ird" TEXT,"x); DROP TABLE t; --" TEXT`,
		},
		{
			caseName: "unknown hint falls back to text",
			types:    "When=whenever",
			columns:  []string{"When"},
			rows:     [][]string{{"2026-01-01"}},
			wantDefs: `"When" TEXT`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}

type hintsValueCase struct {
	caseName string
	types    string
	col      string
	cell     string
	want     any
}

func (c hintsValueCase) name() string { return c.caseName }

func TestColumnHintsValues(t *testing.T) {
	cases := []hintsValueCase{
		{"int parses", "N=int", "N", "42", int64(42)},
		{"int falls back to text", "N=int", "N", "abc", "abc"},
		{"float parses", "N=float", "N", "1.5", 1.5},
		{"bool true", "B=bool", "B", "true", int64(1)},
		{"text unescapes vert", "T=text", "T", `a\vert{}b`, "a|b"},
		{"undeclared column is text", "", "X", "42", "42"},
	}
	subject := hintsSubject(liveHints{})
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			if got := subject.value(tc.types, tc.col, tc.cell); got != tc.want {
				t.Errorf("Value(%q, %q) = %#v (%T), want %#v (%T)", tc.col, tc.cell, got, got, tc.want, tc.want)
			}
		})
	}
}

type hintsTypesCase struct {
	caseName string
	types    string
	columns  []string
	want     string
}

func (c hintsTypesCase) name() string { return c.caseName }

func TestColumnHintsTypesString(t *testing.T) {
	cases := []hintsTypesCase{
		{"declared survive, new columns get text", "Name=text,Price=int", []string{"Name", "Price", "Qty"}, "Name=text,Price=int,Qty=text"},
		{"dropped columns lose their hint", "Name=text,Price=int", []string{"Name"}, "Name=text"},
		{"nothing declared stays empty", "", []string{"Name"}, ""},
	}
	subject := hintsSubject(liveHints{})
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			if got := subject.typesString(tc.types, tc.columns); got != tc.want {
				t.Errorf("TypesString(%q, %v) = %q, want %q", tc.types, tc.columns, got, tc.want)
			}
		})
	}
}
