package table

import (
	"errors"
	"fmt"
	"strings"

	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/result"
)

var InvalidTableRange error = errors.New("invalid table range")

type TableRange struct {
	begin option.Option[int]
	end   option.Option[int]
}

func (t TableRange) GetSchema() map[string]any {
	return map[string]any{
		"type":        "string",
		"description": "The range of rows to return from the given table uid, in Python slice notation (e.g. '[1:5]' to return rows 1 through 4). This includes negative ranges like [-5:-1].",
	}
}

func NewTableRange(str string) result.Result[TableRange] {
	return result.TryFunc(func() (TableRange, error) { return parsePythonRange(str) })
}

func NewTableRangeFull(begin int, end int) TableRange {
	return TableRange{
		begin: option.Some(begin),
		end:   option.Some(end),
	}
}

func NewTableRangeAll() TableRange {
	return TableRange{
		begin: option.Some(0),
		end:   option.Some(-1),
	}
}

func (t *TableRange) UnmarshalText(text []byte) error {
	r, err := parsePythonRange(string(text))
	t.begin = r.begin
	t.end = r.end

	return err
}

func (t *Table) ApplyColumnSelectors(cs []ColumnSelector) (*Table, error) {
	if len(cs) == 0 {
		return t, nil
	}

	newTable := *t
	newTable.rows = []TableRow{}

	colIdcs := []int{}

	for _, selector := range cs {
		cols, err := selector.cols.cols(t)

		if err != nil {
			return nil, err
		}

		colIdcs = append(colIdcs, cols...)
	}

	for _, row := range t.rows {
		if !row.HasContent() {
			newTable.rows = append(newTable.rows, row)
			continue
		}

		newRow := ContentRow{}

		for _, idx := range colIdcs {
			// Ragged rows may be shorter than the selector index;
			// pad with empty cells instead of panicking.
			if idx >= 0 && idx < len(row.Items()) {
				newRow.cells = append(newRow.cells, row.Items()[idx])
			} else {
				newRow.cells = append(newRow.cells, "")
			}
		}

		newTable.rows = append(newTable.rows, &newRow)
	}

	newTable.columns = len(colIdcs)
	if len(newTable.rows) > 0 {
		newTable.header = newTable.rows[0]
	}

	return &newTable, nil
}

func (t *Table) GetRange(rg TableRange) ([]TableRow, error) {
	begin := rg.begin.UnwrapOr(0)
	end := rg.end.UnwrapOr(len(t.rows))

	filteredRows := []TableRow{}

	if len(t.rows) == 0 {
		return filteredRows, nil
	}

	for _, row := range t.rows[1:] {
		if !row.HasContent() {
			continue
		}

		filteredRows = append(filteredRows, row)
	}

	if begin < 0 {
		begin = len(filteredRows) + begin
	}

	if end < 0 {
		end = len(filteredRows) + end
	}

	// Python-slice semantics: clamp both bounds into range; a
	// reversed or fully out-of-range window yields no content rows
	// (previously this panicked the server process).
	begin = max(0, min(begin, len(filteredRows)))
	end = max(0, min(end, len(filteredRows)))
	if begin > end {
		begin = end
	}

	rows := []TableRow{t.rows[0]}
	rows = append(rows, filteredRows[begin:end]...)

	return rows, nil
}

func parsePythonRange(str string) (r TableRange, err error) {
	if str == "" {
		err = InvalidTableRange
		return
	}

	if !strings.Contains(str, ":") {
		err = InvalidTableRange
		return
	}

	str = strings.TrimPrefix(str, "[")
	str = strings.TrimSuffix(str, "]")

	parts := strings.Split(str, ":")

	if len(parts) != 2 {
		err = InvalidTableRange
		return
	}

	if parts[0] != "" {
		var begin int
		_, err = fmt.Sscanf(parts[0], "%d", &begin)
		if err != nil {
			return
		}
		r.begin = option.Some(begin)
	} else {
		r.begin = option.None[int]()
	}

	if parts[1] != "" {
		var end int
		_, err = fmt.Sscanf(parts[1], "%d", &end)
		if err != nil {
			return
		}
		r.end = option.Some(end)
	} else {
		r.end = option.None[int]()
	}

	return
}
