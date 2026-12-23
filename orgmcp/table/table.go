package table

import (
	"strings"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/slice"
)

func escapePipe(in []string) []string {
	return slice.Map(in, func(str string) string {
		if strings.HasSuffix(str, "|") {
			str = str[:len(str)-1] + "\\vert"
		}

		return strings.ReplaceAll(str, "|", "\\vert{}")
	})
}

type TableRow interface {
	ColWidths() []int
	Items() []string
	setCells([]string)
	HasContent() bool
	Render(*strings.Builder, []int)
	String() string
}

type Table struct {
	uid    Uid
	parent Render
	types  string

	columns    int
	header     TableRow
	rows       []TableRow
	alignments []string
}

// SetMarkdownAlignments records the per-column alignment from a Markdown
// table delimiter row ("left", "right", "center", or "" for default).
func (t *Table) SetMarkdownAlignments(alignments []string) {
	t.alignments = append([]string(nil), alignments...)
}

// MarkdownAlignments returns the recorded Markdown column alignments.
func (t *Table) MarkdownAlignments() []string {
	return append([]string(nil), t.alignments...)
}

func NewTable(name string, header []string) *Table {
	return &Table{
		uid:     NewUid(name),
		columns: len(header),
		header: &ContentRow{
			cells: escapePipe(header),
		},
		rows: []TableRow{
			&ContentRow{
				cells: escapePipe(header),
			},
			&DividerRow{},
		},
	}
}

func (t *Table) ContentRows(includeHeader bool) (rows []TableRow) {
	for idx, r := range t.rows {
		if r.HasContent() {
			if !includeHeader && idx == 0 {
				continue
			}

			rows = append(rows, r)
		}
	}

	return
}

func (t *Table) GetHeader() TableRow {
	return t.header
}

func (t *Table) Len(includeHeader bool) int {
	if includeHeader {
		return len(t.rows)
	}

	return len(t.rows) - 1
}

// TODO: This might need to become structured data if we ever want to validate of do auto defaults
func (t *Table) GetTypes() string {
	return t.types
}

// SetTypes sets the table's #+TYPE: metadata hint row.
func (t *Table) SetTypes(types string) {
	t.types = types
}

// Assert Table is a Render interface
var _ Render = (*Table)(nil)

type DividerRow struct{}

func (tr *DividerRow) ColWidths() []int  { return []int{} }
func (tr *DividerRow) Items() []string   { return []string{} }
func (tr *DividerRow) setCells([]string) {}
func (tr *DividerRow) HasContent() bool  { return false }
func (tr *DividerRow) String() string    { return "<divider/>" }

type ContentRow struct {
	cells []string
}

func NewContentRow(cells []string) ContentRow {
	// Escape pipes here too: setCells (the parser/update path)
	// already escapes, but constructing rows directly bypassed it
	// and wrote raw `|` cell values into the file, corrupting the
	// table on reparse.
	return ContentRow{escapePipe(cells)}
}

func (tr *ContentRow) ColWidths() (widths []int) {
	for _, item := range tr.cells {
		widths = append(widths, len(item))
	}

	return
}

func (tr *ContentRow) Items() []string {
	return tr.cells
}

// HasContent reports whether the row is a content row at all
// (as opposed to a divider): a row of empty cells still occupies
// a row index, so it counts — only zero-cell rows don't.
func (tr *ContentRow) HasContent() bool {
	return len(tr.cells) > 0
}

func (tr *ContentRow) setCells(cells []string) {
	tr.cells = escapePipe(cells)
}

func (tr *ContentRow) String() string {
	builder := strings.Builder{}

	builder.WriteString(slice.Joins(slice.Map(tr.cells, func(str string) string {
		str = strings.ReplaceAll(strings.ReplaceAll(str, "\\vert{}", "|"), "\\vert", "|")
		if strings.ContainsRune(str, ',') {
			str = "\"" + str + "\""
		}

		return str
	}), ","))

	return builder.String()
}
