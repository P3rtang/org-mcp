package orgmcp_test

import (
	"context"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

// emphasisSubject is the interface under test: rendering a single
// parsed item's own content (the CONTENT-column path). Markdown
// emphasis must round-trip verbatim; Org emphasis must still be
// converted when an Org item is rendered as Markdown.
type emphasisSubject interface {
	renderedContent(item Render) string
	renderMarkdown(item Render) string
}

type emphasisRenderer struct{}

func (emphasisRenderer) renderedContent(item Render) string {
	return orgmcp.RenderedContent(item)
}

func (emphasisRenderer) renderMarkdown(item Render) string {
	var b strings.Builder
	item.RenderMarkdown(&b, 0)
	return b.String()
}

type emphasisCase struct {
	caseName string
	input    string
	markdown bool // parse as .md (true) or .org (false)
	target   string
	via      string // "content" (RenderedContent) or "markdown" (RenderMarkdown)
	contains []string
	notIn    []string
}

func (c emphasisCase) name() string { return c.caseName }

func findItemByType(t *testing.T, of *orgmcp.OrgFile, typeName string) Render {
	t.Helper()
	var found Render
	var walk func(items []Render)
	walk = func(items []Render) {
		for _, item := range items {
			if found == nil && item.TypeName() == typeName {
				found = item
			}
			walk(item.Children())
		}
	}
	walk(of.Children())
	if found == nil {
		t.Fatalf("no item of type %q in fixture", typeName)
	}
	return found
}

func (c emphasisCase) run(t *testing.T) {
	t.Helper()
	path := "fixture.org"
	if c.markdown {
		path = "fixture.md"
	}
	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), path, strings.NewReader(c.input)).Split()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	item := findItemByType(t, of, c.target)
	subject := emphasisSubject(emphasisRenderer{})
	var rendered string
	if c.via == "markdown" {
		rendered = subject.renderMarkdown(item)
	} else {
		rendered = subject.renderedContent(item)
	}
	for _, want := range c.contains {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered content lost %q\nrendered: %q", want, rendered)
		}
	}
	for _, unwanted := range c.notIn {
		if strings.Contains(rendered, unwanted) {
			t.Errorf("rendered content contains doubled emphasis %q\nrendered: %q", unwanted, rendered)
		}
	}
}

func TestMarkdownEmphasisRoundTrip(t *testing.T) {
	cases := []emphasisCase{
		{
			caseName: "md plain text keeps emphasis verbatim via CONTENT",
			input:    "# Head\n\nPara **bold** and *italic* and __strong__ and _em_ and `code`.\n",
			markdown: true, target: "text", via: "content",
			contains: []string{"**bold**", "*italic*", "__strong__", "_em_", "`code`"},
			notIn:    []string{"****", "**italic**"},
		},
		{
			caseName: "md plain text keeps emphasis verbatim via RenderMarkdown",
			input:    "# Head\n\nPara **bold** and *italic*.\n",
			markdown: true, target: "text", via: "markdown",
			contains: []string{"**bold**", "*italic*"},
			notIn:    []string{"****"},
		},
		{
			caseName: "md header keeps emphasis verbatim",
			input:    "# A **bold** heading\n\nBody.\n",
			markdown: true, target: "header", via: "content",
			contains: []string{"**bold**"},
			notIn:    []string{"****"},
		},
		{
			caseName: "md bullet keeps emphasis verbatim",
			input:    "# Head\n\n- item with **bold** text\n",
			markdown: true, target: "bullet", via: "content",
			contains: []string{"**bold**"},
			notIn:    []string{"****"},
		},
		{
			caseName: "org emphasis still converts to markdown",
			input:    "* Head\n  :PROPERTIES:\n  :ID: 12121212\n  :END:\n  Para with *bold* and /italic/ words.\n",
			markdown: false, target: "text", via: "markdown",
			contains: []string{"**bold**"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}
