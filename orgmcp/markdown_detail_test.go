package orgmcp_test

import (
	"context"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
	orgmcp_types "github.com/p3rtang/org-mcp/orgmcp/types"
)

// detailSubject is the interface under test: rendering a whole file
// as Markdown at a given detail level. Full keeps the tracking
// comments write-back needs (IDs, properties, schedule, block
// names); Clean strips them for human-facing export while keeping
// all content.
type detailSubject interface {
	renderDetail(input string, markdown bool, detail orgmcp_types.MarkdownDetail) string
}

type detailRenderer struct{}

func (detailRenderer) renderDetail(input string, markdown bool, detail orgmcp_types.MarkdownDetail) string {
	path := "fixture.org"
	if markdown {
		path = "fixture.md"
	}
	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), path, strings.NewReader(input)).Split()
	if err != nil {
		panic(err)
	}
	var b strings.Builder
	of.RenderMarkdownDetail(&b, -1, detail)
	return b.String()
}

type detailCase struct {
	caseName string
	input    string
	markdown bool
	detail   orgmcp_types.MarkdownDetail
	contains []string
	notIn    []string
}

func (c detailCase) name() string { return c.caseName }

func (c detailCase) run(t *testing.T) {
	t.Helper()
	rendered := detailSubject(detailRenderer{}).renderDetail(c.input, c.markdown, c.detail)
	for _, want := range c.contains {
		if !strings.Contains(rendered, want) {
			t.Errorf("detail render lost %q\nrendered:\n%s", want, rendered)
		}
	}
	for _, unwanted := range c.notIn {
		if strings.Contains(rendered, unwanted) {
			t.Errorf("detail render kept tracking %q\nrendered:\n%s", unwanted, rendered)
		}
	}
}

const detailOrgFixture = "* TODO Head :work:\n  SCHEDULED: <2026-12-23 Wed>\n  :PROPERTIES:\n  :ID: 42424242\n  :CUSTOM: keepme\n  :END:\n  Indented paragraph stays.\nFlush-left paragraph here.\n  - a bullet\n  #+NAME: mycode\n  #+BEGIN_SRC go\n  fmt.Println(\"hi\")\n  #+END_SRC\n  #+NAME: inventory\n  #+TYPE: Name=text,Price=int\n  | Name | Price |\n  |------+-------|\n  | apple | 3 |\n"

func TestMarkdownDetailLevels(t *testing.T) {
	cases := []detailCase{
		{
			caseName: "org full keeps tracking and all content",
			input:    detailOrgFixture,
			detail:   orgmcp_types.MarkdownDetailFull,
			contains: []string{"<!-- ID: 42424242", "CUSTOM: keepme", "SCHEDULED:", "#+NAME: mycode", "#+NAME: inventory", "Name=text,Price=int", "Indented paragraph stays.", "Flush-left paragraph here.", "a bullet", "apple", `fmt.Println("hi")`},
		},
		{
			caseName: "org clean strips tracking, keeps all content",
			input:    detailOrgFixture,
			detail:   orgmcp_types.MarkdownDetailClean,
			contains: []string{"TODO Head", "Indented paragraph stays.", "Flush-left paragraph here.", "a bullet", "apple", `fmt.Println("hi")`},
			notIn:    []string{"<!-- ID:", "CUSTOM: keepme", "SCHEDULED:", "#+NAME:", "#+TYPE:"},
		},
		{
			caseName: "md clean strips ID comment, keeps content",
			input:    "# Head <!-- ID: 77777777 -->\n\nBody paragraph.\n",
			markdown: true,
			detail:   orgmcp_types.MarkdownDetailClean,
			contains: []string{"# Head", "Body paragraph."},
			notIn:    []string{"ID: 77777777"},
		},
		{
			caseName: "md full keeps ID comment",
			input:    "# Head <!-- ID: 77777777 -->\n\nBody paragraph.\n",
			markdown: true,
			detail:   orgmcp_types.MarkdownDetailFull,
			contains: []string{"ID: 77777777", "Body paragraph."},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}
