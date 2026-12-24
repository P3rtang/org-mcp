package orgmcp_test

import (
	"context"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
)

// roundTripSubject is the interface under test: parse an Org document
// and render it back. The write-back-on-read behaviour is intentional
// (canonical layout), so a round trip may re-indent and reformat —
// but it must never lose content the document contained.
type roundTripSubject interface {
	roundTrip(input string) string
}

type orgRoundTripper struct{}

func (orgRoundTripper) roundTrip(input string) string {
	of, err := orgmcp.OrgFileFromReader(context.Background(), strings.NewReader(input)).Split()
	if err != nil {
		panic(err)
	}
	var b strings.Builder
	of.Render(&b, -1)
	return b.String()
}

type roundTripCase struct {
	caseName string
	input    string
	contains []string
}

func (c roundTripCase) name() string { return c.caseName }

func (c roundTripCase) run(t *testing.T) {
	subject := roundTripSubject(orgRoundTripper{})
	rendered := subject.roundTrip(c.input)
	// Idempotence: a second round trip must not lose anything further.
	rendered = subject.roundTrip(rendered)
	for _, want := range c.contains {
		if !strings.Contains(rendered, want) {
			t.Errorf("round-tripped output lost %q\ninput:\n%s\noutput:\n%s", want, c.input, rendered)
		}
	}
}

func TestOrgRoundTripPreservesContent(t *testing.T) {
	cases := []roundTripCase{
		{
			caseName: "flush-left document keywords and text survive",
			input:    "#+TITLE: My Document\n#+AUTHOR: Jane Doe\nFree text before any header.\n* TODO Task\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\nFlush-left body text under header.\n  Indented body text too.\n",
			contains: []string{"#+TITLE: My Document", "#+AUTHOR: Jane Doe", "Free text before any header.", "Flush-left body text under header.", "Indented body text too."},
		},
		{
			caseName: "flush-left code block survives",
			input:    "* TODO Task\n  :PROPERTIES:\n  :ID: 22222222\n  :END:\n#+NAME: mycode\n#+BEGIN_SRC go\nfmt.Println(\"hi\")\n#+END_SRC\nText after the block.\n",
			contains: []string{"mycode", "#+BEGIN_SRC go", `fmt.Println("hi")`, "#+END_SRC", "Text after the block."},
		},
		{
			caseName: "flush-left table keeps name and types",
			input:    "* TODO Task\n  :PROPERTIES:\n  :ID: 33333333\n  :END:\n#+NAME: inventory\n#+TYPE: Name=text,Price=int\n| Name | Price |\n|------+-------|\n| apple | 3 |\n",
			contains: []string{"#+NAME: inventory", "Name=text,Price=int", "apple"},
		},
		{
			caseName: "indented table keeps name and types",
			input:    "* TODO Task\n  :PROPERTIES:\n  :ID: 44444444\n  :END:\n  #+NAME: inventory\n  #+TYPE: Name=text,Price=int\n  | Name | Price |\n  |------+-------|\n  | apple | 3 |\n",
			contains: []string{"#+NAME: inventory", "Name=text,Price=int", "apple"},
		},
		{
			caseName: "hand-written properties drawer is not duplicated",
			input:    "* TODO Task\n  CustomKey: not-a-drawer\n  :PROPERTIES:\n  :ID: 55555555\n  :CUSTOM: keepme\n  :END:\n  - a bullet\n",
			contains: []string{":ID: 55555555", ":CUSTOM: keepme", "a bullet"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
	// The drawer case additionally asserts exactly one drawer is rendered.
	t.Run("hand-written properties drawer rendered once", func(t *testing.T) {
		subject := roundTripSubject(orgRoundTripper{})
		rendered := subject.roundTrip("* TODO Task\n  :PROPERTIES:\n  :ID: 55555555\n  :CUSTOM: keepme\n  :END:\n  - a bullet\n")
		if n := strings.Count(rendered, ":PROPERTIES:"); n != 1 {
			t.Errorf("expected exactly 1 properties drawer, got %d\noutput:\n%s", n, rendered)
		}
	})
}
