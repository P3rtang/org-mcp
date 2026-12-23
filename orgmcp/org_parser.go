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
		currentContent := map[int]Render{}
		var currentHeader Render
		contentIndex, contentIndent := 0, 0

		for {
			line, err := r.PeekBytes('\n')
			if err == io.EOF {
				return
			}
			if err != nil {
				yield(ParsedItem{}, err)
				return
			}

			startLine := r.LineNumber()
			if len(strings.TrimSpace(string(line))) == 0 {
				r.Discard()
				continue
			}

			indent := len(line) - len(strings.TrimLeft(string(line), " "))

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
					currentContent = map[int]Render{}
					contentIndex, contentIndent = 0, 0
					if !yield(ParsedItem{Item: header, Parent: parent, Line: startLine}, nil) {
						return
					}
				}
			default:
				if item, ok := parseIndentedLine(r, option.None[string]()).Split(); ok {
					if contentIndent != 0 {
						if contentIndent < indent {
							contentIndex++
						} else if contentIndent > indent {
							contentIndex--
						}
					}
					contentIndent = indent

					var parent Render
					if contentIndex >= 1 {
						parent = currentContent[contentIndex-1]
					} else {
						parent = currentHeader
					}
					currentContent[contentIndex] = item
					if !yield(ParsedItem{Item: item, Parent: parent, Line: startLine}, nil) {
						return
					}
				}
			}
		}
	}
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
			if strings.HasPrefix(trimmed[2:], "NAME: ") {
				r.Discard()
				name = option.Some(trimmed[8:])
				return parseIndentedLine(r, name)
			}

			if strings.HasPrefix(trimmed[2:], "BEGIN_SRC") {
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
