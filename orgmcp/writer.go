package orgmcp

import (
	"strings"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

// ContentWriter writes item text content for an output syntax.
type ContentWriter interface {
	WriteContent(builder *strings.Builder, content string)
}

// OrgWriter writes content unchanged for Org output.
type OrgWriter struct{}

func (OrgWriter) WriteContent(builder *strings.Builder, content string) {
	builder.WriteString(content)
}

// MarkdownWriter writes content for Markdown output. Content parsed from an
// Org source has Org inline styles converted to Markdown; content that already
// came from Markdown is emitted verbatim so repeated write-backs are stable.
// Detail selects how much tracking metadata renders carry (see
// MarkdownDetail); the zero value is Full, matching write-back.
type MarkdownWriter struct {
	Source      FileType
	DetailLevel MarkdownDetail
}

// KeepTracking reports whether this writer's detail level keeps
// tracking comments (header properties/schedule, block names).
func (w MarkdownWriter) KeepTracking() bool {
	return w.DetailLevel.KeepTracking()
}

// Detail returns this writer's tracking detail level.
func (w MarkdownWriter) Detail() MarkdownDetail {
	return w.DetailLevel
}

func (w MarkdownWriter) WriteContent(builder *strings.Builder, content string) {
	if w.Source == MarkdownFileType {
		builder.WriteString(content)
		return
	}
	builder.WriteString(orgToMarkdownStyle(content))
}

func orgEmphasisBoundary(content string, index int) bool {
	if index < 0 || index >= len(content) {
		return true
	}
	c := content[index]
	switch c {
	case ' ', '\t', '\n', '\r', '(', '[', '{', '"', '\'':
		return true
	default:
		return false
	}
}

func orgDelimiterBoundaryAfter(content string, index int) bool {
	if index >= len(content) {
		return true
	}
	switch content[index] {
	case ' ', '\t', '\n', '\r', '.', ',', ';', ':', '!', '?', ')', ']', '}', '"', '\'':
		return true
	default:
		return false
	}
}

func findOrgDelimiter(content string, from int, delimiter string) int {
	for {
		rel := strings.Index(content[from:], delimiter)
		if rel < 0 {
			return -1
		}
		index := from + rel
		beforeOK := index > 0 && !strings.ContainsRune(" \t\n\r", rune(content[index-1]))
		afterIndex := index + len(delimiter)
		if beforeOK && orgDelimiterBoundaryAfter(content, afterIndex) {
			return index
		}
		from = index + len(delimiter)
	}
}

func orgToMarkdownStyle(content string) string {
	var out strings.Builder
	for i := 0; i < len(content); {
		if strings.HasPrefix(content[i:], "[[") {
			if end := strings.Index(content[i+2:], "]]"); end >= 0 {
				raw := content[i+2 : i+2+end]
				target := raw
				label := raw
				if sep := strings.Index(raw, "]["); sep >= 0 {
					target = raw[:sep]
					label = raw[sep+2:]
				}
				out.WriteString("[" + label + "](" + target + ")")
				i += 2 + end + 2
				continue
			}
		}
		if content[i] == '*' && i+1 < len(content) && !strings.ContainsRune(" \t\n\r", rune(content[i+1])) && orgEmphasisBoundary(content, i-1) {
			if close := findOrgDelimiter(content, i+1, "*"); close > i+1 {
				inner := content[i+1 : close]
				if strings.TrimSpace(inner) != "" {
					out.WriteString("**" + orgToMarkdownStyle(inner) + "**")
					i = close + 1
					continue
				}
			}
		}
		if strings.HasPrefix(content[i:], "//") && i+2 < len(content) && !strings.ContainsRune(" \t\n\r", rune(content[i+2])) && orgEmphasisBoundary(content, i-1) {
			if close := findOrgDelimiter(content, i+2, "//"); close > i+2 {
				inner := content[i+2 : close]
				if strings.TrimSpace(inner) != "" {
					out.WriteString("*" + orgToMarkdownStyle(inner) + "*")
					i = close + 2
					continue
				}
			}
		}
		if content[i] == '~' && i+1 < len(content) && !strings.ContainsRune(" \t\n\r", rune(content[i+1])) && orgEmphasisBoundary(content, i-1) {
			if close := findOrgDelimiter(content, i+1, "~"); close > i+1 {
				inner := content[i+1 : close]
				if strings.TrimSpace(inner) != "" && !strings.ContainsRune(inner, '~') {
					out.WriteString("`" + inner + "`")
					i = close + 1
					continue
				}
			}
		}
		out.WriteByte(content[i])
		i++
	}
	return out.String()
}
