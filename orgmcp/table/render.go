package table

import (
	"fmt"
	"strings"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

func (t *Table) Render(
	builder *strings.Builder,
	// Depth is ignored since a table is always a leaf node
	_ int,
) {
	indent := t.parent.ChildIndentLevel()
	indentStr := strings.Repeat(" ", indent)
	colWidth := make([]int, t.columns)

	for _, row := range t.rows {
		// Ragged rows may exceed the header width; widen so
		// their extra cells render instead of being dropped.
		if len(row.Items()) > len(colWidth) {
			colWidth = append(colWidth, make([]int, len(row.Items())-len(colWidth))...)
		}
		for i, w := range row.ColWidths() {
			colWidth[i] = max(colWidth[i], w)
		}
	}

	// org-mode binds #+NAME:/#+TYPE: to the element that follows them,
	// so they must precede the rows. Writing them after the rows would
	// name the next block instead (and our own parser would eat a
	// following codeblock's #+NAME: line into this table).
	fmt.Fprintf(builder, "%s#+NAME: %s\n", indentStr, t.uid)
	// An empty #+TYPE: line is pure noise on every untyped table;
	// only emit the binding when a type is actually set (mirrors
	// the Markdown metadata rendering).
	if t.types != "" {
		fmt.Fprintf(builder, "%s#+TYPE: %s\n", indentStr, t.types)
	}

	for _, row := range t.rows {
		builder.WriteString(indentStr)
		row.Render(builder, colWidth)
		builder.WriteRune('\n')
	}
}

func markdownCell(cell string) string {
	cell = strings.ReplaceAll(cell, `\vert{}`, "|")
	cell = strings.ReplaceAll(cell, `\vert`, "|")
	return strings.ReplaceAll(cell, "|", `\|`)
}

func (t *Table) markdownRows() [][]string {
	rows := make([][]string, 0, len(t.rows))
	for _, row := range t.rows {
		if _, ok := row.(*DividerRow); ok {
			continue
		}
		rows = append(rows, row.Items())
	}
	return rows
}

func escapeMarkdownTableMetadata(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `;`, `\;`)
	value = strings.ReplaceAll(value, `-->`, `--\>`)
	return value
}

func markdownAlignmentDelimiter(alignment string) string {
	switch alignment {
	case "left":
		return ":---"
	case "right":
		return "---:"
	case "center":
		return ":---:"
	default:
		return "---"
	}
}

func (t *Table) RenderMarkdown(builder *strings.Builder, depth int) {
	t.RenderMarkdownWithWriter(builder, depth, FullMarkdownWriter{})
}

func (t *Table) RenderMarkdownWithWriter(builder *strings.Builder, depth int, writer MarkdownContentWriter) {
	rows := t.markdownRows()
	if len(rows) == 0 {
		return
	}
	indentWidth := 0
	if t.parent != nil {
		indentWidth = t.parent.MarkdownChildIndent()
	}
	indent := strings.Repeat(" ", indentWidth)
	metadata := []string{}
	if writer.KeepTracking() {
		if name := t.uid.String(); name != "" {
			metadata = append(metadata, "#+NAME: "+escapeMarkdownTableMetadata(name))
		}
		if t.types != "" {
			metadata = append(metadata, "#+TYPE: "+escapeMarkdownTableMetadata(t.types))
		}
	}
	if len(metadata) > 0 {
		fmt.Fprintf(builder, "%s<!-- %s -->\n", indent, strings.Join(metadata, "; "))
	}
	for i, cells := range rows {
		builder.WriteString(indent)
		builder.WriteRune('|')
		for _, cell := range cells {
			fmt.Fprintf(builder, " %s |", markdownCell(cell))
		}
		builder.WriteRune('\n')
		if i == 0 {
			builder.WriteString(indent)
			builder.WriteRune('|')
			for col := range cells {
				alignment := ""
				if col < len(t.alignments) {
					alignment = t.alignments[col]
				}
				fmt.Fprintf(builder, " %s |", markdownAlignmentDelimiter(alignment))
			}
			builder.WriteRune('\n')
		}
	}
}

// Ignore the length argument since we want to inform with a consistent message regardless of the length of the preview.
func (t *Table) Preview(int) string {
	builder := strings.Builder{}
	t.rows[0].Render(&builder, t.rows[0].ColWidths())

	return builder.String()
}

func (tr *ContentRow) Render(b *strings.Builder, widths []int) {
	items := tr.Items()

	for i, w := range widths {
		var item string
		if len(items) > i {
			item = items[i]
		}

		fmt.Fprintf(b, "| %-*s ", w, item)
	}

	b.WriteRune('|')
}

func (tr *DividerRow) Render(b *strings.Builder, widths []int) {
	b.WriteRune('|')

	for i, width := range widths {
		fmt.Fprintf(b, "%s", strings.Repeat("-", width+2))

		if i < len(widths)-1 {
			b.WriteRune('+')
		}
	}

	b.WriteRune('|')
}
