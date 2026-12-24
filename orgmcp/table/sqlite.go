package table

import (
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"

	_ "github.com/mattn/go-sqlite3"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/slice"
)

func stringifySQLValue(v any) string {
	switch value := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(value)
	case int64:
		return strconv.FormatInt(value, 10)
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	default:
		return fmt.Sprint(value)
	}
}

func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// Query runs a SQL statement against a scratch in-memory database
// built from this table. SELECT-like statements return CSV and
// never mutate. Mutating statements (INSERT/UPDATE/DELETE/ALTER)
// execute and then read back: every name the table can be
// addressed by (full uid, short #+NAME:, plain `t`) exists as its
// own populated copy, and whichever copy changed is copied back
// into the Table's rows (header, divider, data), so edits persist
// when the caller writes the file back — no SQL text rewriting or
// updatable views needed. Dropping a table, or modifying several
// aliases differently in one statement, is refused. The returned
// bool reports whether the statement was mutating.
func (t *Table) Query(q string) (string, bool, error) {
	if strings.TrimSpace(q) == "" {
		return "", false, fmt.Errorf(EMPTY_SQL_QUERY)
	}
	if len(t.rows) == 0 {
		return "", false, fmt.Errorf(NO_CHILDREN, t, t.Uid())
	}

	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		return "", false, err
	}
	defer db.Close()
	// A :memory: database lives on one connection; the pool must
	// not spawn a second, empty database behind our back.
	db.SetMaxOpenConns(1)

	full := t.Uid().String()
	columns := append([]string(nil), t.rows[0].Items()...)
	// Ragged rows may carry cells beyond the header width;
	// give them generated column names so they reach the
	// scratch DB (and survive read-back) instead of vanishing.
	for _, row := range t.rows[1:] {
		for len(columns) < len(row.Items()) {
			columns = append(columns, fmt.Sprintf("extra_%d", len(columns)+1))
		}
	}
	hints := ParseColumnHints(t.types).WithInference(columns, t.rows[1:])

	columnDefs := hints.ColumnDefsSQL(columns)
	// Every name the table can be addressed by (full uid, short
	// #+NAME:, plain `t`) gets its own populated copy. A mutating
	// statement changes exactly the copy it targets; read-back
	// below picks the copy whose contents changed.
	names := []string{full}
	for _, alias := range []string{t.uid.String(), "t"} {
		if alias != "" && !slices.Contains(names, alias) {
			names = append(names, alias)
		}
	}

	placeholders := strings.Repeat("?,", len(columns))
	placeholders = strings.TrimSuffix(placeholders, ",")
	for _, name := range names {
		if _, err := db.Exec(fmt.Sprintf("CREATE TABLE %s (%s)", quoteIdent(name), columnDefs)); err != nil {
			return "", false, err
		}
		insert := fmt.Sprintf("INSERT INTO %s VALUES (%s)", quoteIdent(name), placeholders)
		for _, row := range t.rows[1:] {
			if _, isDivider := row.(*DividerRow); isDivider {
				continue
			}
			cells := row.Items()
			if len(cells) == 0 {
				continue
			}
			values := slice.Map(columns, func(col string) any { return "" })
			for i, col := range columns {
				if i < len(cells) {
					values[i] = hints.Value(col, cells[i])
				}
			}
			if _, err := db.Exec(insert, values...); err != nil {
				return "", false, err
			}
		}
	}

	keyword := strings.ToUpper(strings.Fields(strings.TrimSpace(q))[0])
	switch keyword {
	case "SELECT", "WITH", "PRAGMA", "EXPLAIN", "VALUES":
		raw, err := t.queryCSV(db, q)
		return raw, false, err
	}

	before := dumpTables(db, names)
	result, err := db.Exec(q)
	if err != nil {
		return "", false, err
	}
	affected, _ := result.RowsAffected()

	after := dumpTables(db, names)
	changed := []string{}
	distinct := map[string]bool{}
	for _, name := range names {
		if after[name] != before[name] {
			changed = append(changed, name)
			distinct[after[name]] = true
		}
	}
	if len(distinct) > 1 {
		return "", false, fmt.Errorf(SQL_AMBIGUOUS_ALIAS, strings.Join(changed, ", "))
	}
	if len(changed) == 1 {
		if err := t.readBack(db, changed[0], hints); err != nil {
			return "", false, err
		}
	}
	return fmt.Sprintf("rows affected: %d\n", affected), true, nil
}

// dumpTables snapshots each named table's schema columns and rows
// (rowid order) as a comparable string; a missing table dumps as
// an error marker so DROPs register as changes.
func dumpTables(db *sql.DB, names []string) map[string]string {
	dumps := map[string]string{}
	for _, name := range names {
		dumps[name] = dumpTable(db, name)
	}
	return dumps
}

func dumpTable(db *sql.DB, name string) string {
	rows, err := db.Query(fmt.Sprintf("SELECT * FROM %s ORDER BY rowid", quoteIdent(name)))
	if err != nil {
		return "\x00error: " + err.Error()
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return "\x00error: " + err.Error()
	}
	var b strings.Builder
	b.WriteString(strings.Join(columns, ","))
	for rows.Next() {
		values := make([]any, len(columns))
		valuePtrs := make([]any, len(columns))
		for i := range columns {
			valuePtrs[i] = &values[i]
		}
		if err := rows.Scan(valuePtrs...); err != nil {
			return "\x00error: " + err.Error()
		}
		b.WriteByte('\n')
		b.WriteString(strings.Join(slice.Map(values, stringifySQLValue), ","))
	}
	if err := rows.Err(); err != nil {
		return "\x00error: " + err.Error()
	}
	return b.String()
}

func (t *Table) queryCSV(db *sql.DB, q string) (string, error) {
	rows, err := db.Query(q)
	if err != nil {
		return "", err
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return "", err
	}

	csvB := strings.Builder{}
	csvB.WriteString(strings.Join(columns, ","))
	csvB.WriteRune('\n')

	for rows.Next() {
		values := make([]string, len(columns))
		valuePtrs := make([]any, len(columns))
		for i := range columns {
			valuePtrs[i] = &values[i]
		}
		if err := rows.Scan(valuePtrs...); err != nil {
			return "", err
		}
		csvB.WriteString(strings.Join(values, ","))
		csvB.WriteRune('\n')
	}
	return csvB.String(), rows.Err()
}

// readBack replaces the table's rows with the scratch table's
// current contents (in rowid order): new header names, divider,
// and data rows. Type hints survive for columns that still exist;
// new columns get a text hint when hints were present at all.
func (t *Table) readBack(db *sql.DB, full string, hints ColumnHints) error {
	rows, err := db.Query(fmt.Sprintf("SELECT * FROM %s ORDER BY rowid", quoteIdent(full)))
	if err != nil {
		return fmt.Errorf(SQL_TABLE_DROPPED, full)
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return err
	}

	header := NewContentRow(columns)
	newRows := []TableRow{&header, &DividerRow{}}
	for rows.Next() {
		values := make([]any, len(columns))
		valuePtrs := make([]any, len(columns))
		for i := range columns {
			valuePtrs[i] = &values[i]
		}
		if err := rows.Scan(valuePtrs...); err != nil {
			return err
		}
		cells := slice.Map(values, stringifySQLValue)
		row := NewContentRow(cells)
		newRows = append(newRows, &row)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	t.columns = len(columns)
	t.header = newRows[0]
	t.rows = newRows

	if types := hints.TypesString(columns); types != "" {
		t.types = types
	}
	return nil
}
