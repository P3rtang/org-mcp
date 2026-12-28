package orgmcp

import (
	"errors"
	"fmt"
	"strings"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
)

// BlankLine is an explicit empty line in a document. Blank lines
// used to be discarded by the parsers and re-improvised by the
// renderers (separators between blocks), which made first-edit
// rewrites move or delete them. As a first-class item, a parsed
// blank run (collapsed to one item — canonical layout is still
// enforced on write) renders back as exactly one blank line, and
// renderers no longer invent spacing of their own. The blank line
// that must separate two adjacent tables is the exception: it is
// structural and stays renderer-owned.
//
// BlankLine carries no content, so it is excluded from the search
// index and from embedding generation (see ItemSnapshots and
// GenerateEmbeddings) even though it appears in query results.
type BlankLine struct {
	parent option.Option[Render]
	index  int
}

// Enforce that BlankLine implements the Render interface at compile time
var _ Render = (*BlankLine)(nil)

func (b *BlankLine) Render(builder *strings.Builder, depth int) {
	builder.WriteByte('\n')
}

func (b *BlankLine) RenderMarkdown(builder *strings.Builder, depth int) {
	b.RenderMarkdownWithWriter(builder, depth, FullMarkdownWriter{})
}

func (b *BlankLine) RenderMarkdownWithWriter(builder *strings.Builder, depth int, writer MarkdownContentWriter) {
	builder.WriteByte('\n')
}

func (b *BlankLine) IndentLevel() int {
	return b.parent.Map(func(r Render) int {
		return r.ChildIndentLevel()
	}).UnwrapOr(0)
}

func (b *BlankLine) ChildIndentLevel() int {
	return b.IndentLevel() + 2
}

func (b *BlankLine) Level() int {
	return b.parent.Map(func(r Render) int {
		return r.Level() + 1
	}).UnwrapOr(0)
}

func (b *BlankLine) Location(table map[Uid]int) (loc int) {
	if val, ok := table[b.Uid()]; ok {
		return val
	}

	if parent, ok := b.parent.Split(); ok {
		loc += parent.Location(table)

		for i, child := range parent.Children() {
			if child.Uid() == b.Uid() {
				loc += i + 1
				break
			}
		}
	}

	return
}

func (b *BlankLine) AddChildren(r ...Render) error {
	return errors.New("BlankLine cannot have children")
}

func (b *BlankLine) SetIndex(index int) {
	b.index = index
}

func (b *BlankLine) SetParent(r Render) error {
	b.parent = option.Some(r)
	b.SetIndex(CountBlankSiblings(r))
	return nil
}

func (b *BlankLine) RemoveChildren(...Uid) error {
	return errors.New("BlankLine cannot have children")
}

func (b *BlankLine) Insert(index int, render Render) error {
	return errors.New("BlankLine cannot have children")
}

func (b *BlankLine) Move(op MoveOperation) error {
	return errors.New("BlankLine cannot have children")
}

func (b *BlankLine) Children() []Render {
	return []Render{}
}

func (b *BlankLine) ChildrenRec(_ int) []Render {
	return []Render{}
}

func (b *BlankLine) Uid() Uid {
	if b.parent.IsNone() {
		return NewUid(-1)
	}

	return NewUid(fmt.Sprintf("%s.n%d", b.parent.Unwrap().Uid(), b.index))
}

func (b *BlankLine) ParentUid() Uid {
	if b.parent.IsNone() {
		return NewUid(0)
	}
	return b.parent.Unwrap().Uid()
}

// ParentRender returns the parent item for embedding breadcrumb traversal.
func (b *BlankLine) ParentRender() Render {
	if parent, ok := b.parent.Split(); ok {
		return parent
	}
	return nil
}

func (b *BlankLine) FileType() FileType {
	if parent, ok := b.parent.Split(); ok {
		return parent.FileType()
	}
	return OrgFileType
}

func (b *BlankLine) Project() string {
	if parent, ok := b.parent.Split(); ok {
		return parent.Project()
	}
	return ""
}

func (b *BlankLine) MarkdownChildIndent() int {
	if parent, ok := b.parent.Split(); ok {
		return parent.MarkdownChildIndent()
	}
	return 0
}

func (b *BlankLine) Status() RenderStatus {
	return ""
}

func (b *BlankLine) CheckProgress() option.Option[Progress] {
	return option.None[Progress]()
}

func (b *BlankLine) TagList() (list TagList) {
	if parent, ok := b.parent.Split(); ok {
		list = parent.TagList()
	}
	return
}

func (b *BlankLine) Preview(length int) string {
	return ""
}

func (b *BlankLine) Path() string {
	if parent, ok := b.parent.Split(); ok {
		return parent.Path() + "/" + b.Uid().String()
	}

	return b.Uid().String()
}

func (b *BlankLine) TypeName() string { return "blank" }

// IsBlank is a capability marker (see Header.IsHeader): packages
// that cannot import this concrete type assert it instead of
// comparing TypeName() strings.
func (b *BlankLine) IsBlank() bool { return true }

// Blank lines appear under the root, headers, and bullets.
func (b *BlankLine) CanBeChildOf(parent Render) bool {
	switch parent.(type) {
	case *OrgFile, *Header, *Bullet:
		return true
	}
	return false
}

func (b *BlankLine) CanAcceptChildren() bool { return false }

func (b *BlankLine) File() string {
	if parent, ok := b.parent.Split(); ok {
		return parent.File()
	}
	return ""
}
