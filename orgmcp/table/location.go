package table

import (
	"fmt"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

// SetName sets the table's short name (the part after #+NAME:), mirroring
// codeblock.SetName. Used when a leading #+NAME: line was captured by the
// caller before the table parser ran.
func (t *Table) SetName(s string) {
	if s != "" {
		t.uid = NewUid(s)
	}
}

func (t *Table) Uid() Uid {
	if t.parent == nil {
		return t.uid
	}

	return NewUid(fmt.Sprintf("%s.%s", t.parent.Uid(), t.uid))
}

func (t *Table) ParentUid() Uid {
	return t.parent.Uid()
}

// ParentRender returns the parent item for embedding breadcrumb traversal.
func (t *Table) ParentRender() Render {
	if t.parent == nil {
		return nil
	}
	return t.parent
}

func (t *Table) Level() int {
	return t.parent.Level() + 1
}

func (t *Table) IndentLevel() int {
	return t.parent.ChildIndentLevel()
}

func (t *Table) Location(table map[Uid]int) (loc int) {
	if val, ok := table[t.Uid()]; ok {
		return val
	}

	loc += t.parent.Location(table)

	for i, child := range t.parent.Children() {
		if child.Uid() == t.Uid() {
			loc += i + 1
			break
		}
	}

	return
}

func (t *Table) Path() string {
	return t.parent.Path() + "/" + t.uid.String()
}

func (t *Table) TypeName() string { return "table" }

// Tables live under the root, headers, and bullets. (TypeName
// switch: concrete parent types live in the parent package.)
func (t *Table) CanBeChildOf(parent Render) bool {
	switch parent.TypeName() {
	case "file", "header", "bullet":
		return true
	}
	return false
}

func (t *Table) CanAcceptChildren() bool { return false }

func (t *Table) File() string {
	if t.parent == nil {
		return ""
	}
	return t.parent.File()
}

func (t *Table) FileType() SourceFormat {
	if t.parent == nil {
		return OrgSourceFormat
	}
	return t.parent.FileType()
}

func (t *Table) Project() string {
	if t.parent == nil {
		return ""
	}
	return t.parent.Project()
}

func (t *Table) MarkdownChildIndent() int {
	if t.parent == nil {
		return 0
	}
	return t.parent.MarkdownChildIndent()
}
