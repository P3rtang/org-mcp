package table

import (
	"strconv"
	"strings"

	"github.com/p3rtang/org-mcp/utils/slice"
)

// ColumnHints owns a table's #+TYPE: column type hints and every
// SQL-facing conversion they imply: column definitions (with
// identifier quoting and affinities), typed insertion values, and
// the hint row rendered back after read-back. Callers deal only
// with this structure — SQL safety (quoted identifiers, fixed
// affinity names, parameterized values) lives inside it, so using
// hints anywhere cannot produce malformed or injectable SQL.
type ColumnHints struct {
	declared  map[string]string
	effective map[string]string
}

// ParseColumnHints parses a #+TYPE: hint row ("Name=text,Price=int").
func ParseColumnHints(types string) ColumnHints {
	hints := ColumnHints{
		declared:  map[string]string{},
		effective: map[string]string{},
	}
	for _, part := range strings.Split(types, ",") {
		name, hint, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.TrimSpace(name) != "" {
			name = strings.TrimSpace(name)
			hints.declared[name] = strings.TrimSpace(hint)
			hints.effective[name] = strings.TrimSpace(hint)
		}
	}
	return hints
}

// WithInference returns a copy whose effective hints fill missing
// columns by inference from the data (all non-empty cells int-like
// -> int, float-like -> float, else text), so hint-less numeric
// columns still compare and order numerically. Declared hints are
// preserved untouched for TypesString.
func (h ColumnHints) WithInference(columns []string, rows []TableRow) ColumnHints {
	out := ColumnHints{
		declared:  h.declared,
		effective: map[string]string{},
	}
	for col, hint := range h.effective {
		out.effective[col] = hint
	}
	for ci, col := range columns {
		if _, ok := out.effective[col]; ok {
			continue
		}
		out.effective[col] = inferColumnHint(ci, rows)
	}
	return out
}

func inferColumnHint(index int, rows []TableRow) string {
	allInt, allFloat, seen := true, true, false
	for _, row := range rows {
		if _, isDivider := row.(*DividerRow); isDivider {
			continue
		}
		cells := row.Items()
		if index >= len(cells) || strings.TrimSpace(cells[index]) == "" {
			continue
		}
		seen = true
		cell := strings.TrimSpace(cells[index])
		if _, err := strconv.ParseInt(cell, 10, 64); err != nil {
			allInt = false
		}
		if _, err := strconv.ParseFloat(cell, 64); err != nil {
			allFloat = false
		}
	}
	switch {
	case seen && allInt:
		return "int"
	case seen && allFloat:
		return "float"
	default:
		return "text"
	}
}

// Hint returns the effective hint for a column ("text" when none).
func (h ColumnHints) Hint(col string) string {
	if hint, ok := h.effective[col]; ok {
		return hint
	}
	return "text"
}

// affinity maps a hint to a SQLite column type so ordering and
// comparison follow the declared types (Price=int sorts
// numerically) instead of treating every value as text. The
// returned names come from a fixed set — never from input.
func (h ColumnHints) affinity(col string) string {
	switch strings.ToLower(strings.TrimSpace(h.Hint(col))) {
	case "int", "bool", "boolean":
		return "INTEGER"
	case "float", "real", "double":
		return "REAL"
	default:
		return "TEXT"
	}
}

// ColumnDefsSQL renders the CREATE TABLE column-definition list
// for the given columns, quoting every identifier safely.
func (h ColumnHints) ColumnDefsSQL(columns []string) string {
	return slice.Joins(slice.Map(columns, func(name string) string {
		return quoteIdent(name) + " " + h.affinity(name)
	}), ",")
}

// Value converts a stored cell string to the Go value matching the
// column's hint, for parameterized insertion. Values that do not
// parse keep their text form (SQLite affinity leaves them as-is).
func (h ColumnHints) Value(col, cell string) any {
	cell = strings.ReplaceAll(strings.ReplaceAll(cell, `\vert{}`, "|"), `\vert`, "|")
	switch strings.ToLower(strings.TrimSpace(h.Hint(col))) {
	case "int":
		if n, err := strconv.ParseInt(strings.TrimSpace(cell), 10, 64); err == nil {
			return n
		}
	case "float", "real", "double":
		if f, err := strconv.ParseFloat(strings.TrimSpace(cell), 64); err == nil {
			return f
		}
	case "bool", "boolean":
		switch strings.ToLower(strings.TrimSpace(cell)) {
		case "true", "t", "1":
			return int64(1)
		case "false", "f", "0":
			return int64(0)
		}
	}
	return cell
}

// TypesString renders the #+TYPE: hint row for the given columns
// from the declared hints: columns that still exist keep their
// hint, new columns get text. Empty when nothing was ever
// declared, so hint-less tables stay hint-less after read-back.
func (h ColumnHints) TypesString(columns []string) string {
	if len(h.declared) == 0 {
		return ""
	}
	parts := slice.Map(columns, func(name string) string {
		if hint, ok := h.declared[name]; ok {
			return name + "=" + hint
		}
		return name + "=text"
	})
	return strings.Join(parts, ",")
}
