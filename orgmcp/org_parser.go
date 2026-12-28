package orgmcp

import (
	"io"
	"iter"
	"strings"

	codeblock "github.com/p3rtang/org-mcp/orgmcp/code-block"
	"github.com/p3rtang/org-mcp/orgmcp/table"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/reader"
)

// OrgParser is the Org-mode front-end. It owns all Org syntax dispatch
// (headers, bullets, tables, source blocks, NAME metadata, plain text) and
// resolves Org's own tree structure (header levels, body indentation) before
// emitting shared Render items with their parent.
type OrgParser struct{}

func NewOrgParser() *OrgParser {
	return &OrgParser{}
}

var _ Parser = (*OrgParser)(nil)

func (OrgParser) FileType() FileType {
	return OrgFileType
}

func (p *OrgParser) Items(r *reader.PeekReader) iter.Seq2[ParsedItem, error] {
	return func(yield func(ParsedItem, error) bool) {
		// All per-document placement state lives in the iterator closure, so a
		// parser value is reusable and a new parse always starts clean.
		parentByLevel := map[int]Render{}
		var currentHeader Render
		// contentStack is the chain of container items (headers'
		// body items that can accept children: bullets) enclosing the
		// next line, each frame recording the indent that produced
		// it. A line pops every frame at >= its own indent
		// (same-or-shallower items are siblings of the popped frames,
		// not children), then nests under the surviving top — or the
		// current header when the stack empties. Leaf items (text,
		// tables, codeblocks) never enter the stack: they cannot be
		// parents, so an indented bullet after a flush-left paragraph
		// is a header-level list, not a child of the paragraph.
		// Indentation is RELATIVE (org-mode semantics): the first
		// body line's absolute indent anchors nothing, so flush-left
		// lists nest exactly like canonical formatter output (header
		// children at level+1 spaces). The previous directional
		// single-step counter used indent 0 as both "unset" and a
		// real indent, flattening the first nesting step of
		// flush-left lists and mis-parenting dedents spanning
		// multiple levels.
		type contentFrame struct {
			indent int
			item   Render
		}
		var contentStack []contentFrame

		for {
			line, err := r.PeekBytes('\n')
			// An unterminated final line arrives as data + io.EOF:
			// parse it (the constructors consume it) instead of
			// dropping it; the next peek then reports empty EOF.
			if err == io.EOF && len(line) == 0 {
				return
			}
			if err != nil && err != io.EOF {
				yield(ParsedItem{}, err)
				return
			}

			startLine := r.LineNumber()
			if len(strings.TrimSpace(string(line))) == 0 {
				r.Discard()
				continue
			}

			indent := orgIndentColumns(line)

			// Every non-header line is body content, flush-left or
			// indented alike: plain text, document keywords
			// (#+TITLE:, ...), named blocks (#±NAME:/BEGIN_SRC) and
			// tables all reach parseIndentedLine from here. Routing
			// only indented lines used to Discard every other
			// flush-left line, so a read+write-back round trip
			// silently deleted them from the file.
			switch line[0] {
			case '*':
				if header, ok := NewHeaderFromReader(r).Split(); ok {
					level := header.Level()
					parent := parentByLevel[level-1]
					parentByLevel[level] = header
					currentHeader = header
					contentStack = nil
					if !yield(ParsedItem{Item: header, Parent: parent, Line: startLine}, nil) {
						return
					}
				}
			default:
				if item, ok := parseIndentedLine(r, option.None[string]()).Split(); ok {
					for len(contentStack) > 0 && contentStack[len(contentStack)-1].indent >= indent {
						contentStack = contentStack[:len(contentStack)-1]
					}

					var parent Render
					if len(contentStack) > 0 {
						parent = contentStack[len(contentStack)-1].item
					} else {
						parent = currentHeader
					}

					if item.CanAcceptChildren() {
						contentStack = append(contentStack, contentFrame{indent: indent, item: item})
					}
					if !yield(ParsedItem{Item: item, Parent: parent, Line: startLine}, nil) {
						return
					}
				}
			}
		}
	}
}

// orgIndentColumns measures a line's leading indent in columns:
// spaces count 1, tabs count 2 (the agreed tab rule for org input —
// models emit tab-indented lists that must nest like 2-space ones).
// Stops at the first non-whitespace byte.
func orgIndentColumns(line []byte) int {
	columns := 0
	for _, ch := range line {
		switch ch {
		case ' ':
			columns++
		case '\t':
			columns += 2
		default:
			return columns
		}
	}
	return columns
}

// isOrgDividerLine reports whether a trimmed org line is a thematic
// break: five or more hyphens and nothing else.
func isOrgDividerLine(trimmed string) bool {
	if len(trimmed) < 5 {
		return false
	}
	for _, ch := range trimmed {
		if ch != '-' {
			return false
		}
	}
	return true
}

// parseIndentedLine parses one body item (or a named block's continuation)
// from the Org reader. Every item constructor reads directly from the shared
// reader instead of receiving a pre-read raw line.
func parseIndentedLine(r *reader.PeekReader, name option.Option[string]) option.Option[Render] {
	bytes, _ := r.PeekBytes('\n')
	trimmed := strings.TrimSpace(string(bytes))

	// A #+NAME: captured by an enclosing call names the following block,
	// table or codeblock alike. (Codeblocks apply it at their own return
	// site below; tables need the same treatment or they fall back to a
	// random uid.)
	applyName := func(item Render) {
		if name.IsSome() {
			if tbl, ok := item.(*table.Table); ok {
				tbl.SetName(name.Unwrap())
			}
		}
	}

	if len(trimmed) == 0 {
		r.Discard()
		return option.Some(&PlainText{content: "", indent: 0}).Cast[Render]()
	}

	switch trimmed[0] {
	case '-':
		// Org thematic break: a line of 5+ hyphens. Shorter
		// hyphen-only lines keep the historical bullet reading.
		if isOrgDividerLine(trimmed) {
			r.Discard()
			return option.Some(&Divider{}).Cast[Render]()
		}
		fallthrough
	case '*':
		return NewBulletFromReader(r).Cast[Render]()
	case '|':
		t, err := table.NewTableFromReader(r)
		if err == nil {
			applyName(&t)
			return option.Some(&t).Cast[Render]()
		}
	case '#':
		if len(trimmed) > 1 && trimmed[1] == '+' {
			// #+ keywords are case-insensitive (models emit
			// lowercase #+begin_src/#+name: freely); the name
			// VALUE keeps its original case.
			upper := strings.ToUpper(trimmed)
			if strings.HasPrefix(upper[2:], "NAME: ") {
				r.Discard()
				name = option.Some(trimmed[8:])
				return parseIndentedLine(r, name)
			}

			if strings.HasPrefix(upper[2:], "BEGIN_SRC") {
				cb, err := codeblock.NewCodeBlockFromReader(r)
				if err != nil {
					return option.None[Render]()
				}

				name.Then(func(s string) {
					cb.SetName(s)
				})

				return option.Some(&cb).Cast[Render]()
			}

			t, err := table.NewTableFromReader(r)
			if err == nil {
				applyName(&t)
				return option.Some(&t).Cast[Render]()
			}
		}
	}

	return NewPlainTextFromReader(r).Cast[Render]()
}
