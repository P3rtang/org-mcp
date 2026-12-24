package codeblock

import (
	"fmt"
	"strings"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

func (c *CodeBlock) Render(builder *strings.Builder, depth int) {
	indent := strings.Repeat(" ", c.IndentLevel())

	c.name.Then(func(s string) { fmt.Fprintf(builder, "%s#+NAME: %s\n", indent, s) })

	fmt.Fprintf(builder, "%s#+BEGIN_SRC", indent)

	c.lang.Then(func(s string) {
		builder.WriteRune(' ')
		builder.WriteString(s)
	})

	builder.WriteRune('\n')

	for line := range strings.Lines(c.content) {
		fmt.Fprintf(builder, "%s%s\n", indent, strings.TrimRight(line, "\n"))
	}

	fmt.Fprintf(builder, "%s#+END_SRC\n", indent)
}

func escapeMarkdownBlockMetadata(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `;`, `\;`)
	value = strings.ReplaceAll(value, `-->`, `--\>`)
	return value
}

func maxRunLength(value string, target byte) int {
	longest, current := 0, 0
	for i := 0; i < len(value); i++ {
		if value[i] == target {
			current++
			if current > longest {
				longest = current
			}
		} else {
			current = 0
		}
	}
	return longest
}

func markdownFenceFor(content, language string) string {
	character := byte('`')
	if strings.ContainsRune(language, '`') {
		character = '~'
	}
	length := max(3, maxRunLength(content, character)+1)
	return strings.Repeat(string(character), length)
}

func (c *CodeBlock) RenderMarkdown(builder *strings.Builder, depth int) {
	c.RenderMarkdownWithWriter(builder, depth, FullMarkdownWriter{})
}

func (c *CodeBlock) RenderMarkdownWithWriter(builder *strings.Builder, depth int, writer MarkdownContentWriter) {
	indentWidth := 0
	if c.parent != nil {
		indentWidth = c.parent.MarkdownChildIndent()
	}
	indent := strings.Repeat(" ", indentWidth)
	language := c.lang.UnwrapOrDefault()
	fence := markdownFenceFor(c.content, language)

	if writer.KeepTracking() {
		c.name.Then(func(s string) {
			fmt.Fprintf(builder, "%s<!-- #+NAME: %s -->\n", indent, escapeMarkdownBlockMetadata(s))
		})
	}
	fmt.Fprintf(builder, "%s%s%s\n", indent, fence, language)
	if c.content != "" {
		content := strings.TrimSuffix(c.content, "\n")
		for _, line := range strings.Split(content, "\n") {
			fmt.Fprintf(builder, "%s%s\n", indent, line)
		}
	}
	fmt.Fprintf(builder, "%s%s\n", indent, fence)
}

func (c *CodeBlock) Preview(length int) string {
	if length < 0 {
		return c.content
	}

	// Empty means no content at all: a single-line block is a real
	// block (its one line may lack a trailing newline, which Split
	// makes indistinguishable from empty by length alone).
	if strings.TrimSpace(c.content) == "" {
		return fmt.Sprintf("EMPTY CODE BLOCK ; LANG=`%s`", c.Language().UnwrapOr("UNKNOWN"))
	}

	return fmt.Sprintf("CODE BLOCK ; LANG=`%s`; FIRST LINE: %s", c.Language().UnwrapOr("UNKNOWN"), c.Lines()[0])
}
