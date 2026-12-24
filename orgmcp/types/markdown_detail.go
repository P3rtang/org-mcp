package orgmcp_types

import "strings"

// MarkdownDetail controls how much tracking metadata a Markdown
// render carries. Full (the zero value) keeps every HTML-comment
// tracking block — header ID/properties, schedule comments, and
// table/codeblock NAME/TYPE comments — which Markdown write-back
// needs to re-parse items with stable UIDs. Clean strips those
// comments for human-facing export; all content is kept.
type MarkdownDetail int

const (
	MarkdownDetailFull MarkdownDetail = iota
	MarkdownDetailClean
)

// KeepTracking reports whether tracking comments are emitted at
// this detail level.
func (d MarkdownDetail) KeepTracking() bool {
	return d != MarkdownDetailClean
}

// String returns the CLI/export name of the detail level.
func (d MarkdownDetail) String() string {
	if d == MarkdownDetailClean {
		return "clean"
	}
	return "full"
}

// ParseMarkdownDetail parses an export --detail value ("full" or
// "clean", case-insensitive); ok is false for anything else.
func ParseMarkdownDetail(s string) (MarkdownDetail, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "full", "":
		return MarkdownDetailFull, true
	case "clean":
		return MarkdownDetailClean, true
	default:
		return MarkdownDetailFull, false
	}
}
