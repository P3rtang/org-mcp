package orgmcp

import (
	"fmt"
	"os"
	"strings"

	"github.com/p3rtang/org-mcp/orgmcp/table"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
)

// markdownFaithful reports whether the writer renders a
// Markdown-sourced tree faithfully: blank lines are BlankLine
// items in the tree and render exactly where they were parsed, so
// the renderer must not improvise separators. Org-sourced trees
// (export) carry no BlankLine items and keep the legacy
// auto-separator behaviour unchanged.
func markdownFaithful(writer MarkdownContentWriter) bool {
	w, ok := writer.(MarkdownWriter)
	return ok && w.Source == MarkdownFileType
}

// bulletFollowedByNonBulletText reports whether child is a bullet
// and next is plain text whose parent is not a bullet: the
// faithful-mode inherent separator case, where the text would
// otherwise reparse as the bullet's lazy continuation. Text under a
// bullet parent renders indented and reparses as that bullet's
// child, so it needs no separator.
func bulletFollowedByNonBulletText(child, next Render) bool {
	if _, ok := child.(*Bullet); !ok {
		return false
	}

	return option.Some(next).Cast[*PlainText]().IsSomeAnd(func(text *PlainText) bool {
		return text.parent.IsSomeAnd(func(parent Render) bool {
			_, parentIsBullet := parent.(*Bullet)
			return !parentIsBullet
		})
	})
}

func renderMarkdownChildren(children []Render, builder *strings.Builder, depth int, writer MarkdownContentWriter) {
	for i, child := range children {
		child.RenderMarkdownWithWriter(builder, depth, writer)
		if i >= len(children)-1 {
			continue
		}
		_, childIsBullet := child.(*Bullet)
		_, nextIsBullet := children[i+1].(*Bullet)
		_, childIsTable := child.(*table.Table)
		_, nextIsTable := children[i+1].(*table.Table)
		if markdownFaithful(writer) {
			// Faithful: spacing comes from BlankLine items. The
			// inherent separators kept are the ones reparse cannot
			// recover from adjacency alone: between adjacent tables
			// (they would merge into one), and between a bullet and
			// a following text sibling (the text would reparse as
			// the bullet's lazy continuation and change parent).
			// Text under a bullet parent renders indented and
			// reparses as that bullet's child, so it needs none.
			if childIsTable && nextIsTable {
				builder.WriteRune('\n')
			}
			if bulletFollowedByNonBulletText(child, children[i+1]) {
				builder.WriteRune('\n')
			}
			// Text followed directly by a divider would reparse as
			// a setext heading (the divider line becomes the text's
			// underline) — always blank-separate that adjacency.
			if _, childIsText := child.(*PlainText); childIsText {
				if _, nextIsDivider := children[i+1].(*Divider); nextIsDivider {
					builder.WriteRune('\n')
				}
			}
			continue
		}
		if childIsBullet && nextIsBullet {
			continue
		}
		if childIsTable {
			builder.WriteRune('\n')
			continue
		}
		if nextIsTable {
			builder.WriteRune('\n')
			continue
		}
		if !childIsBullet || !nextIsBullet {
			builder.WriteRune('\n')
		}
	}
}

func (of *OrgFile) RenderMarkdown(builder *strings.Builder, depth int) {
	of.RenderMarkdownDetail(builder, depth, MarkdownDetailFull)
}

// RenderMarkdownDetail renders the file as Markdown at the given
// detail level: Full keeps tracking comments (write-back), Clean
// strips them (export). This is the single Markdown rendering
// path — export and write-back differ only in the writer/detail
// they pass through it.
func (of *OrgFile) RenderMarkdownDetail(builder *strings.Builder, depth int, detail MarkdownDetail) {
	of.RenderMarkdownWithWriter(builder, depth, MarkdownWriter{Source: of.fileType, DetailLevel: detail})
}

func (of *OrgFile) RenderMarkdownWithWriter(builder *strings.Builder, depth int, writer MarkdownContentWriter) {
	if depth == 0 {
		return
	}

	var headers []Render
	var content []Render

	for _, child := range of.children {
		if _, ok := child.(*Header); ok {
			headers = append(headers, child)
		} else {
			content = append(content, child)
		}
	}

	renderMarkdownChildren(content, builder, depth-1, writer)

	for _, child := range headers {
		child.RenderMarkdownWithWriter(builder, depth-1, writer)
	}
}

// markdownWriterFor derives the content writer from the item's own
// source format. Item-level RenderMarkdown entry points used to pass
// a zero MarkdownWriter{} (Source = Org), so Markdown-sourced items
// got Org->Markdown style conversion applied to already-Markdown
// content: **bold** rendered as ****bold**** on every CONTENT read,
// doubling again on each write-back round trip.
func markdownWriterFor(item Render) MarkdownWriter {
	return MarkdownWriter{Source: item.FileType()}
}

func (h *Header) RenderMarkdown(builder *strings.Builder, depth int) {
	h.RenderMarkdownWithWriter(builder, depth, markdownWriterFor(h))
}

func (h *Header) RenderMarkdownWithWriter(builder *strings.Builder, depth int, writer MarkdownContentWriter) {
	// Refresh the derived cookie/status before writing (see
	// Header.Render): a save must never persist a stale cookie.
	h.CheckProgress()
	if markdownFaithful(writer) {
		// Canonical heading spacing: a heading is always preceded
		// by a blank line unless the output so far is empty or
		// already blank-terminated (a parsed BlankLine item).
		// This covers headings inserted by tools — appended at
		// the end of their parent's subtree — which have no
		// preceding BlankLine item in the tree.
		if rendered := builder.String(); rendered != "" && !strings.HasSuffix(rendered, "\n\n") {
			builder.WriteRune('\n')
		}
	} else if h.level > 1 {
		builder.WriteRune('\n')
	}

	// Setext form (Markdown only): title line, then === (level 1)
	// or --- (level 2) underline. The title composition below is
	// shared; only the leading hashes are replaced by the trailing
	// underline.
	setext := h.Setext && h.level >= 1 && h.level <= 2
	if !setext {
		builder.WriteString(strings.Repeat("#", h.level))
		builder.WriteRune(' ')
	}
	h.status.RenderMarkdown(builder)

	renderedContent := h.Content
	if h.literal {
		renderedContent = escapeMarkdownHeaderLiteral(renderedContent, h.status == None || h.status == "")
	}
	writer.WriteContent(builder, renderedContent)
	builder.WriteRune(' ')

	h.Progress.Then(func(p Progress) {
		p.Render(builder)
		builder.WriteRune(' ')
	})

	h.Tags.Then(func(tl TagList) {
		tl.Render(builder)
		builder.WriteRune(' ')
	})

	if writer.KeepTracking() {
		h.properties.RenderMarkdown(builder)

		h.schedule.Then(func(s Schedule) {
			var scheduleBuilder strings.Builder
			s.Render(&scheduleBuilder)
			if line := strings.TrimSpace(scheduleBuilder.String()); line != "" {
				fmt.Fprintf(builder, "<!-- %s -->\n", line)
			}
		})
	}

	if setext {
		// The tracking renderer may already have terminated the
		// title line; the underline must follow it directly (a
		// blank line in between would reparse as plain text).
		if !strings.HasSuffix(builder.String(), "\n") {
			builder.WriteRune('\n')
		}
		if h.level == 1 {
			builder.WriteString("===")
		} else {
			builder.WriteString("---")
		}
		// Terminate the underline line when children follow:
		// faithful spacing relies on BlankLine items, and the
		// underline itself is not a line terminator a BlankLine
		// child can replace on reparse (it would glue the first
		// body line onto the underline).
		if depth != 0 {
			builder.WriteRune('\n')
		}
	}

	if depth == 0 {
		return
	}

	var headers []Render
	var content []Render

	for _, child := range h.children {
		if _, ok := child.(*Header); ok {
			headers = append(headers, child)
		} else {
			content = append(content, child)
		}
	}

	renderMarkdownChildren(content, builder, depth-1, writer)

	for _, child := range headers {
		child.RenderMarkdownWithWriter(builder, depth-1, writer)
	}
}

func (b *Bullet) RenderMarkdown(builder *strings.Builder, depth int) {
	b.RenderMarkdownWithWriter(builder, depth, markdownWriterFor(b))
}

func (b *Bullet) RenderMarkdownWithWriter(builder *strings.Builder, depth int, writer MarkdownContentWriter) {
	indent := 0
	if parent, ok := b.parent.Split(); ok {
		indent = parent.MarkdownChildIndent()
	}
	builder.WriteString(strings.Repeat(" ", indent))

	// Render checkbox status
	if b.checkbox == NoCheck {
		fmt.Fprintf(builder, "%s ", string(b.prefix))
	} else {
		fmt.Fprintf(builder, "%s %s ", string(b.prefix), bulletCheckboxMarker(b.checkbox))
	}

	// Render content
	content := b.content
	if b.literal {
		content = escapeMarkdownBulletLiteral(content)
	}
	writer.WriteContent(builder, content)
	builder.WriteRune('\n')

	if depth == 0 {
		return
	}

	renderMarkdownChildren(b.children, builder, depth-1, writer)
}

func (t *PlainText) RenderMarkdown(builder *strings.Builder, depth int) {
	t.RenderMarkdownWithWriter(builder, depth, markdownWriterFor(t))
}

func (t *PlainText) RenderMarkdownWithWriter(builder *strings.Builder, depth int, writer MarkdownContentWriter) {
	indent := t.indent
	if parent, ok := t.parent.Split(); ok {
		if parentIndent := parent.MarkdownChildIndent(); parentIndent > 0 {
			indent = parentIndent
		} else if t.indent < 4 {
			indent = 0
		}
	}
	builder.WriteString(strings.Repeat(" ", indent))
	content := strings.TrimRight(t.content, "\n")
	if t.literal {
		content = escapeMarkdownLiteralBlock(content)
	}
	writer.WriteContent(builder, content)
	builder.WriteRune('\n')
}

func (s HeaderStatus) RenderMarkdown(builder *strings.Builder) {
	if s == None || s == "" {
		return
	}

	// check if the show-color flag has been set
	if os.Getenv("MARKDOWN_COLOR") == "" {
		builder.WriteString(s.String())
		builder.WriteRune(' ')
		return
	}

	color := "green"
	switch s {
	case Todo:
		color = "red"
	case Next:
		color = "orange"
	case Prog:
		color = "blue"
	}

	fmt.Fprintf(builder, "$\\color{%s}{\\textsf{%s}}$ ", color, s.String())
}
