package orgmcp

import (
	"fmt"
	"os"
	"strings"

	"github.com/p3rtang/org-mcp/orgmcp/table"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

type markdownContentRenderer interface {
	renderMarkdown(builder *strings.Builder, depth int, writer ContentWriter)
}

func renderMarkdownChild(child Render, builder *strings.Builder, depth int, writer ContentWriter) {
	if renderer, ok := child.(markdownContentRenderer); ok {
		renderer.renderMarkdown(builder, depth, writer)
		return
	}
	child.RenderMarkdown(builder, depth)
}

func renderMarkdownChildren(children []Render, builder *strings.Builder, depth int, writer ContentWriter) {
	for i, child := range children {
		renderMarkdownChild(child, builder, depth, writer)
		if _, isTable := child.(*table.Table); isTable && i < len(children)-1 {
			builder.WriteRune('\n')
		}
	}
}

func (of *OrgFile) RenderMarkdown(builder *strings.Builder, depth int) {
	of.renderMarkdown(builder, depth, MarkdownWriter{Source: of.fileType})
}

func (of *OrgFile) renderMarkdown(builder *strings.Builder, depth int, writer ContentWriter) {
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
		renderMarkdownChild(child, builder, depth-1, writer)
	}
}

func (h *Header) RenderMarkdown(builder *strings.Builder, depth int) {
	h.renderMarkdown(builder, depth, MarkdownWriter{})
}

func (h *Header) renderMarkdown(builder *strings.Builder, depth int, writer ContentWriter) {
	if h.level > 1 {
		builder.WriteRune('\n')
	}

	builder.WriteString(strings.Repeat("#", h.level))

	builder.WriteRune(' ')
	h.status.RenderMarkdown(builder)

	writer.WriteContent(builder, h.Content)
	builder.WriteRune(' ')

	h.Progress.Then(func(p Progress) {
		p.Render(builder)
		builder.WriteRune(' ')
	})

	h.Tags.Then(func(tl TagList) {
		tl.Render(builder)
		builder.WriteRune(' ')
	})

	h.properties.RenderMarkdown(builder)

	h.schedule.Then(func(s Schedule) {
		var scheduleBuilder strings.Builder
		s.Render(&scheduleBuilder)
		if line := strings.TrimSpace(scheduleBuilder.String()); line != "" {
			fmt.Fprintf(builder, "<!-- %s -->\n", line)
		}
	})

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
		renderMarkdownChild(child, builder, depth-1, writer)
	}
}

func (b *Bullet) RenderMarkdown(builder *strings.Builder, depth int) {
	b.renderMarkdown(builder, depth, MarkdownWriter{})
}

func (b *Bullet) renderMarkdown(builder *strings.Builder, depth int, writer ContentWriter) {
	builder.WriteString(strings.Repeat(" ", b.BulletLevel()*2))

	// Render checkbox status
	switch b.checkbox {
	case NoCheck:
		fmt.Fprintf(builder, "%s ", string(b.prefix))
	case Unchecked:
		fmt.Fprintf(builder, "%s [ ] ", string(b.prefix))
	case Checked:
		fmt.Fprintf(builder, "%s [x] ", string(b.prefix))
	}

	// Render content
	writer.WriteContent(builder, b.content)
	builder.WriteRune('\n')

	if depth == 0 {
		return
	}

	renderMarkdownChildren(b.children, builder, depth-1, writer)
}

func (t *PlainText) RenderMarkdown(builder *strings.Builder, depth int) {
	t.renderMarkdown(builder, depth, MarkdownWriter{})
}

func (t *PlainText) renderMarkdown(builder *strings.Builder, depth int, writer ContentWriter) {
	builder.WriteString(strings.Repeat(" ", t.indent))
	writer.WriteContent(builder, strings.TrimRight(t.content, "\n"))
	builder.WriteRune('\n')
}

func (s HeaderStatus) RenderMarkdown(builder *strings.Builder) {
	if s == None {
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
