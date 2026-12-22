package orgmcp

import (
	"regexp"
	"strings"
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
type MarkdownWriter struct {
	Source FileType
}

func (w MarkdownWriter) WriteContent(builder *strings.Builder, content string) {
	if w.Source == MarkdownFileType {
		builder.WriteString(content)
		return
	}
	builder.WriteString(orgToMarkdownStyle(content))
}

var (
	orgBoldRegex   = regexp.MustCompile(`\*(.*?)\*`)
	orgItalicRegex = regexp.MustCompile(`//(.*?)//`)
	orgCodeRegex   = regexp.MustCompile("~(.*?)~")
)

func orgToMarkdownStyle(content string) string {
	// Protect URL scheme separators from the italic regex.
	content = strings.ReplaceAll(content, "://", ":\x00")

	content = orgCodeRegex.ReplaceAllString(content, "`$1`")
	content = orgBoldRegex.ReplaceAllString(content, "**$1**")
	content = orgItalicRegex.ReplaceAllString(content, "*$1*")

	return strings.ReplaceAll(content, ":\x00", "://")
}
