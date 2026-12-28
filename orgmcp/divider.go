package orgmcp

import (
	"errors"
	"fmt"
	"strings"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
)

// Divider is a thematic break (horizontal rule): org `-----`,
// Markdown `---`/`***`/`___` blank-separated. It carries no content,
// so it is excluded from the search index and from embedding
// generation alongside BlankLine (see ItemSnapshots and
// GenerateEmbeddings). Setext heading underlines are NOT dividers —
// the Markdown front-end converts them to Header items carrying the
// Setext property instead.
type Divider struct {
	parent option.Option[Render]
	index  int
}

// Enforce that Divider implements the Render interface at compile time
var _ Render = (*Divider)(nil)

func (d *Divider) Render(builder *strings.Builder, depth int) {
	builder.WriteString(strings.Repeat(" ", d.IndentLevel()))
	builder.WriteString("-----\n")
}

func (d *Divider) RenderMarkdown(builder *strings.Builder, depth int) {
	d.RenderMarkdownWithWriter(builder, depth, FullMarkdownWriter{})
}

func (d *Divider) RenderMarkdownWithWriter(builder *strings.Builder, depth int, writer MarkdownContentWriter) {
	indent := 0
	if parent, ok := d.parent.Split(); ok {
		indent = parent.MarkdownChildIndent()
	}
	builder.WriteString(strings.Repeat(" ", indent))
	builder.WriteString("---\n")
}

func (d *Divider) IndentLevel() int {
	return d.parent.Map(func(r Render) int {
		return r.ChildIndentLevel()
	}).UnwrapOr(0)
}

func (d *Divider) ChildIndentLevel() int {
	return d.IndentLevel() + 2
}

func (d *Divider) Level() int {
	return d.parent.Map(func(r Render) int {
		return r.Level() + 1
	}).UnwrapOr(0)
}

func (d *Divider) Location(table map[Uid]int) (loc int) {
	if val, ok := table[d.Uid()]; ok {
		return val
	}

	if parent, ok := d.parent.Split(); ok {
		loc += parent.Location(table)

		for i, child := range parent.Children() {
			if child.Uid() == d.Uid() {
				loc += i + 1
				break
			}
		}
	}

	return
}

func (d *Divider) AddChildren(r ...Render) error {
	return errors.New("Divider cannot have children")
}

func (d *Divider) SetIndex(index int) {
	d.index = index
}

func (d *Divider) SetParent(r Render) error {
	d.parent = option.Some(r)
	d.SetIndex(CountPositionalSiblings(r))
	return nil
}

func (d *Divider) RemoveChildren(...Uid) error {
	return errors.New("Divider cannot have children")
}

func (d *Divider) Insert(index int, render Render) error {
	return errors.New("Divider cannot have children")
}

func (d *Divider) Move(op MoveOperation) error {
	return errors.New("Divider cannot have children")
}

func (d *Divider) Children() []Render {
	return []Render{}
}

func (d *Divider) ChildrenRec(_ int) []Render {
	return []Render{}
}

func (d *Divider) Uid() Uid {
	if d.parent.IsNone() {
		return NewUid(-1)
	}

	return NewUid(fmt.Sprintf("%s.d%d", d.parent.Unwrap().Uid(), d.index))
}

func (d *Divider) ParentUid() Uid {
	if d.parent.IsNone() {
		return NewUid(0)
	}
	return d.parent.Unwrap().Uid()
}

// ParentRender returns the parent item for embedding breadcrumb traversal.
func (d *Divider) ParentRender() Render {
	if parent, ok := d.parent.Split(); ok {
		return parent
	}
	return nil
}

func (d *Divider) FileType() FileType {
	if parent, ok := d.parent.Split(); ok {
		return parent.FileType()
	}
	return OrgFileType
}

func (d *Divider) Project() string {
	if parent, ok := d.parent.Split(); ok {
		return parent.Project()
	}
	return ""
}

func (d *Divider) MarkdownChildIndent() int {
	if parent, ok := d.parent.Split(); ok {
		return parent.MarkdownChildIndent()
	}
	return 0
}

func (d *Divider) Status() RenderStatus {
	return ""
}

func (d *Divider) CheckProgress() option.Option[Progress] {
	return option.None[Progress]()
}

func (d *Divider) TagList() (list TagList) {
	if parent, ok := d.parent.Split(); ok {
		list = parent.TagList()
	}
	return
}

// Preview mirrors the org glyph regardless of length, like Table.Preview.
func (d *Divider) Preview(int) string {
	return "-----"
}

func (d *Divider) Path() string {
	if parent, ok := d.parent.Split(); ok {
		return parent.Path() + "/" + d.Uid().String()
	}

	return d.Uid().String()
}

func (d *Divider) TypeName() string { return "divider" }

// Dividers live under the root, headers, and bullets: a thematic
// break is a divider wherever it appears (Markdown allows it inside
// list items indented to item content; org ----- likewise). The
// round-2 decision (23942026 b3): always a divider, no matter the
// indentation — an indented --- under a bullet is a divider, not
// literal text.
func (d *Divider) CanBeChildOf(parent Render) bool {
	switch parent.(type) {
	case *OrgFile, *Header, *Bullet:
		return true
	}
	return false
}

func (d *Divider) CanAcceptChildren() bool { return false }

func (d *Divider) File() string {
	if parent, ok := d.parent.Split(); ok {
		return parent.File()
	}
	return ""
}
