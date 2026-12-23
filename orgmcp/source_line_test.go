package orgmcp_test

import (
	"context"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

// sourceLineSubject is the interface under test: parsing a document
// and reading the 1-based source line recorded for each item.
type sourceLineSubject interface {
	parse(t *testing.T, markdown bool, source string) *orgmcp.OrgFile
}

type liveSourceLineParser struct{}

func (liveSourceLineParser) parse(t *testing.T, markdown bool, source string) *orgmcp.OrgFile {
	t.Helper()
	path := "fixture.org"
	if markdown {
		path = "fixture.md"
	}
	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), path, strings.NewReader(source)).Split()
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return of
}

type sourceLineWant struct {
	itemType string
	preview  string
	line     int
}

type sourceLineCase struct {
	caseName string
	markdown bool
	source   string
	wants    []sourceLineWant
}

func (c sourceLineCase) name() string { return c.caseName }

func findSourceLineItem(t *testing.T, of *orgmcp.OrgFile, want sourceLineWant) Render {
	t.Helper()
	var found Render
	var walk func(items []Render)
	walk = func(items []Render) {
		for _, item := range items {
			if found == nil && item.TypeName() == want.itemType && strings.TrimSpace(item.Preview(100)) == want.preview {
				found = item
			}
			walk(item.Children())
		}
	}
	walk(of.Children())
	if found == nil {
		t.Fatalf("no %s item with preview %q in fixture", want.itemType, want.preview)
	}
	return found
}

func (c sourceLineCase) run(t *testing.T) {
	t.Helper()
	of := sourceLineSubject(liveSourceLineParser{}).parse(t, c.markdown, c.source)
	for _, want := range c.wants {
		item := findSourceLineItem(t, of, want)
		if got := of.SourceLine(item); got != want.line {
			t.Errorf("%s %q source line = %d, want %d", want.itemType, want.preview, got, want.line)
		}
	}
}

const sourceLineMarkdownFixture = "# Top\n\n" +
	"- bullet\n" +
	"  - child\n\n" +
	"| A |\n| --- |\n| 1 |\n\n" +
	"```go\nx\n```\n\n" +
	"Text\n"

const sourceLineOrgFixture = "* TODO Task\n" +
	"  SCHEDULED: <2026-01-02 Fri>\n" +
	"  :PROPERTIES:\n" +
	"  :ID: 11111111\n" +
	"  :END:\n" +
	"  - [ ] child\n" +
	"  Body\n"

func TestSourceLineNumbers(t *testing.T) {
	cases := []sourceLineCase{
		{
			caseName: "markdown headings, bullets, table, fence and text report their start lines",
			markdown: true,
			source:   sourceLineMarkdownFixture,
			wants: []sourceLineWant{
				{itemType: "header", preview: "Top", line: 1},
				{itemType: "bullet", preview: "bullet", line: 3},
				{itemType: "bullet", preview: "child", line: 4},
				{itemType: "table", preview: "| A |", line: 6},
				{itemType: "codeblock", preview: "CODE BLOCK ; LANG=`go`; FIRST LINE: x", line: 10},
				{itemType: "text", preview: "Text", line: 14},
			},
		},
		{
			caseName: "org header metadata drawer and body items report their start lines",
			source:   sourceLineOrgFixture,
			wants: []sourceLineWant{
				{itemType: "header", preview: "Task", line: 1},
				{itemType: "bullet", preview: "child", line: 6},
				{itemType: "text", preview: "Body", line: 7},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}
