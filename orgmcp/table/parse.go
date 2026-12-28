package table

import (
	"errors"
	"fmt"
	"io"
	"math/rand"
	"strings"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/reader"
)

var (
	ErrNotATable = errors.New("Line could not be parsed as a table.")
)

func isTableRow(line string) bool {
	upper := strings.ToUpper(line)
	return ((strings.HasPrefix(line, "| ") &&
		strings.HasSuffix(line, "|")) ||
		strings.HasPrefix(line, "|--")) ||
		strings.HasPrefix(upper, "#+NAME:") ||
		strings.HasPrefix(upper, "#+TYPE:")
}

// TODO: this probably has to be generalized to a section parser
func parseNameMetadata(line string) (uid Uid, ok bool) {
	prefix := "#+NAME:"
	line = strings.TrimSpace(line)

	// #+ keywords are case-insensitive; the value keeps its case.
	ok = strings.HasPrefix(strings.ToUpper(line), prefix)

	if ok {
		uidString := strings.TrimSpace(line[len(prefix):])
		uid = NewUid(uidString)
	}

	return
}

func parseTypeMetadata(line string) (types string, ok bool) {
	prefix := "#+TYPE:"

	line = strings.TrimSpace(line)

	ok = strings.HasPrefix(strings.ToUpper(line), prefix)

	if ok {
		return strings.TrimSpace(line[len(prefix):]), ok
	}

	return
}

func NewTableFromReader(r *reader.PeekReader) (t Table, err error) {
	var bytes []byte
	bytes, err = r.PeekBytes('\n')
	// Unterminated final row arrives as data + io.EOF; only an empty
	// read means "not a table".
	if err != nil && len(bytes) == 0 {
		return
	}

	if name, ok := parseNameMetadata(string(bytes)); ok {
		r.Discard()
		bytes, err = r.PeekBytes('\n')

		if err != nil {
			return
		}

		t.uid = name
	}

	if !isTableRow(strings.TrimSpace(string(bytes))) {
		err = ErrNotATable

		return
	}

	for ; (err == nil || len(bytes) > 0) && isTableRow(strings.TrimSpace(string(bytes))); bytes, err = r.PeekBytes('\n') {
		line := strings.TrimSpace(string(bytes))

		// A #+NAME:/#+TYPE: line after rows, when this table already
		// has a name/type, belongs to the next block (e.g. a named
		// codeblock following the table) — stop without consuming it.
		// Legacy files with trailing metadata still work: their first
		// trailing #+NAME: sets the uid (consumed below), and only a
		// second one breaks out.
		if len(t.rows) > 0 {
			if _, ok := parseNameMetadata(line); ok && t.uid.String() != "" {
				break
			}
			if _, ok := parseTypeMetadata(line); ok && t.types != "" {
				break
			}
		}

		r.Discard()

		if strings.HasPrefix(line, "| ") {
			items := strings.Split(line[1:len(line)-1], "|")

			for i, item := range items {
				items[i] = strings.TrimSpace(item)
			}

			if t.columns == 0 {
				t.columns = len(items)
			}

			// Keep ragged rows whole: truncating to the header
			// width silently lost extra cells on write-back.
			t.rows = append(t.rows, &ContentRow{cells: items})
		} else if strings.HasPrefix(line, "|--") {
			t.rows = append(t.rows, &DividerRow{})
		} else if meta, ok := parseNameMetadata(line); ok {
			t.uid = meta
		} else if types, ok := parseTypeMetadata(line); ok {
			t.types = types
		} else {
			err = ErrNotATable
		}
	}

	if t.uid.String() == "" {
		t.uid = NewUid(fmt.Sprintf("table_%d", rand.Intn(100000000)))
	}

	if errors.Is(err, ErrNotATable) || errors.Is(err, io.EOF) {
		err = nil
	}

	// A metadata-only or empty block (#+NAME: / #+TYPE: / stream end with no
	// | rows) is not a table; return ErrNotATable so the caller falls through
	// to plain text instead of panicking on an empty rows slice.
	if len(t.rows) == 0 {
		return t, ErrNotATable
	}

	t.header = t.rows[0]

	return
}
