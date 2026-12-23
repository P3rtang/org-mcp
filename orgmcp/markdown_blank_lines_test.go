package orgmcp_test

import (
	"context"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
)

// blankLineSubject is the interface under test: Markdown parse ->
// render round trips. Canonical formatting on write is intended,
// but blank lines are data (BlankLine items): a blank in the
// source survives as exactly one blank line, and a missing blank
// is not invented.
type blankLineSubject interface {
	roundTrip(input string) string
}

type blankLineRoundTripper struct{}

func (blankLineRoundTripper) roundTrip(input string) string {
	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "fixture.md", strings.NewReader(input)).Split()
	if err != nil {
		panic(err)
	}
	var b strings.Builder
	of.RenderMarkdown(&b, -1)
	return b.String()
}

type blankLineCase struct {
	caseName string
	input    string
	contains []string
	notIn    []string
}

func (c blankLineCase) name() string { return c.caseName }

func (c blankLineCase) run(t *testing.T) {
	t.Helper()
	subject := blankLineSubject(blankLineRoundTripper{})
	rendered := subject.roundTrip(c.input)
	// Idempotence: a second round trip renders the same output.
	again := subject.roundTrip(rendered)
	if again != rendered {
		t.Errorf("round trip not idempotent\nfirst:\n%q\nsecond:\n%q", rendered, again)
	}
	for _, want := range c.contains {
		if !strings.Contains(rendered, want) {
			t.Errorf("round trip lost %q\ninput:\n%s\noutput:\n%s", want, c.input, rendered)
		}
	}
	for _, unwanted := range c.notIn {
		if strings.Contains(rendered, unwanted) {
			t.Errorf("round trip contains %q\ninput:\n%s\noutput:\n%s", unwanted, c.input, rendered)
		}
	}
}

func TestMarkdownBlankLinesRoundTrip(t *testing.T) {
	cases := []blankLineCase{
		{
			caseName: "blank after front matter preserved",
			input:    "---\ntitle: T\n---\n\n# Head\n\nBody.\n",
			contains: []string{"---\n\n# Head", "Body."},
		},
		{
			caseName: "blank before subheading preserved, absent blank not invented",
			input:    "# One\n\nPara one.\n\n## Two\n\nPara two.\n",
			contains: []string{"Para one.\n\n## Two", "Para two."},
		},
		{
			caseName: "headings get canonical blank after body text",
			input:    "# One\nPara immediately.\n## Two\nMore.\n",
			contains: []string{"Para immediately.\n\n## Two"},
			notIn:    []string{"Para immediately.\n\n\n## Two"},
		},
		{
			caseName: "blank runs collapse to one",
			input:    "# One\n\n\n\nPara after gaps.\n",
			contains: []string{"\n\nPara after gaps."},
			notIn:    []string{"\n\n\nPara"},
		},
		{
			caseName: "loose list blanks preserved",
			input:    "# List\n\n- one\n\n- two\n",
			contains: []string{"- one\n\n- two"},
		},
		{
			caseName: "blank after table preserved",
			input:    "# T\n\n| A |\n| --- |\n| 1 |\n\nAfter table.\n",
			contains: []string{"| 1 |\n\nAfter table."},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}
