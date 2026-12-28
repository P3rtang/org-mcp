package orgmcp

import (
	"errors"
	"fmt"
	"strings"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/reader"
)

type PlainText struct {
	content string
	indent  int
	index   int
	literal bool

	parent option.Option[Render]
}

// Enforce that PlainText implements the Render interface at compile time
var _ Render = (*PlainText)(nil)

func NewPlainText(content string) PlainText {
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return PlainText{content: content, literal: true}
}

func NewPlainTextFromReader(reader *reader.PeekReader) option.Option[*PlainText] {
	line, err := reader.ReadBytes('\n')

	// Unterminated final line: io.EOF arrives with the line's bytes;
	// only an empty read means "no text".
	if err != nil && len(line) == 0 {
		return option.None[*PlainText]()
	}

	content := strings.TrimLeft(string(line), " \t")
	indent := orgIndentColumns(line)

	content = strings.TrimSpace(content)

	return option.Some(&PlainText{content: content, indent: indent})
}

func (p *PlainText) SetContent(content string) {
	p.content = strings.TrimSpace(content)
	p.literal = true
}

func (p *PlainText) CheckProgress() option.Option[Progress] {
	return option.None[Progress]()
}

func (p *PlainText) Render(builder *strings.Builder, depth int) {
	// Parented text derives its indent from the parent chain (like
	// Bullet.Render and the Markdown renderer), not the stored
	// absolute indent: the stored value is only bumped in SetParent
	// for org parents, so cross-format items (e.g. a Markdown
	// lazy-continuation text grafted under an org bullet at indent
	// 0) rendered flush-left and reparsed as header-level text
	// instead of staying under their bullet. Render-time derivation
	// cannot desync on moves. Detached text has no parent chain to
	// derive from and keeps its stored source indent.
	indent := p.indent
	if _, ok := p.parent.Split(); ok {
		indent = p.IndentLevel()
	}
	builder.WriteString(strings.Repeat(" ", indent))
	OrgWriter{}.WriteContent(builder, p.content)
	builder.WriteByte('\n')
}

func (p *PlainText) IndentLevel() int {
	return p.parent.Map(func(r Render) int {
		return r.ChildIndentLevel()
	}).UnwrapOr(0)
}

func (p *PlainText) ChildIndentLevel() int {
	return p.IndentLevel() + 2
}

func (p *PlainText) Level() int {
	return p.parent.Map(func(r Render) int {
		return r.Level() + 1
	}).UnwrapOr(0)
}

func (p *PlainText) Location(table map[Uid]int) (loc int) {
	if val, ok := table[p.Uid()]; ok {
		return val
	}

	if parent, ok := p.parent.Split(); ok {
		loc += parent.Location(table)

		for i, child := range parent.Children() {
			if child.Uid() == p.Uid() {
				loc += i + 1
				break
			}
		}
	}

	return
}

func (p *PlainText) AddChildren(r ...Render) error {
	return errors.New("PlainText cannot have children")
}

func (p *PlainText) SetIndex(index int) {
	p.index = index
}

func (p *PlainText) SetParent(r Render) error {
	p.parent = option.Some(r)
	p.SetIndex(CountPositionalSiblings(r))
	if r.FileType() != MarkdownFileType {
		p.indent = max(p.indent, r.ChildIndentLevel())
	}

	return nil
}

func (p *PlainText) RemoveChildren(...Uid) error {
	return errors.New("PlainText cannot have children")
}

func (p *PlainText) Children() []Render {
	return []Render{}
}

func (p *PlainText) ChildrenRec(_ int) []Render {
	return []Render{}
}

func (p *PlainText) Uid() Uid {
	if p.parent.IsNone() {
		return NewUid(-1)
	}

	return NewUid(fmt.Sprintf("%s.t%d", p.parent.Unwrap().Uid(), p.index))
}
func (p *PlainText) ParentUid() Uid {
	if p.parent.IsNone() {
		return NewUid(0)
	}
	return p.parent.Unwrap().Uid()
}

// ParentRender returns the parent item for embedding breadcrumb traversal.
func (p *PlainText) ParentRender() Render {
	if parent, ok := p.parent.Split(); ok {
		return parent
	}
	return nil
}

func (p *PlainText) FileType() FileType {
	if parent, ok := p.parent.Split(); ok {
		return parent.FileType()
	}
	return OrgFileType
}

func (p *PlainText) Project() string {
	if parent, ok := p.parent.Split(); ok {
		return parent.Project()
	}
	return ""
}

func (p *PlainText) MarkdownChildIndent() int {
	if parent, ok := p.parent.Split(); ok {
		return parent.MarkdownChildIndent()
	}
	return 0
}

func (p *PlainText) Status() RenderStatus {
	return ""
}

func (p *PlainText) TagList() (list TagList) {
	if parent, ok := p.parent.Split(); ok {
		list = parent.TagList()
	}

	return
}

func (p *PlainText) Preview(length int) string {
	return truncatePreview(p.content, length)
}

func (p *PlainText) Path() string {
	if parent, ok := p.parent.Split(); ok {
		return parent.Path() + "/" + p.Uid().String()
	}

	return p.Uid().String()
}

func (p *PlainText) TypeName() string { return "text" }

// Plain text lives under the root, headers, and bullets.
func (p *PlainText) CanBeChildOf(parent Render) bool {
	switch parent.(type) {
	case *OrgFile, *Header, *Bullet:
		return true
	}
	return false
}

func (p *PlainText) CanAcceptChildren() bool { return false }

func (p *PlainText) File() string {
	if parent, ok := p.parent.Split(); ok {
		return parent.File()
	}

	return ""
}
