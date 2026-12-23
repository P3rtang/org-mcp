package orgmcp_test

import (
	"context"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

// embeddingContentSubject is the interface under test: embedding
// content for items, including ancestor header breadcrumbs and (for
// depth1 items) direct children only; grandchildren are excluded.
type embeddingContentSubject interface {
	depth1Content(item Render) string
	itemContent(item Render) string
}

type embeddingContentRunner struct{}

func (embeddingContentRunner) depth1Content(item Render) string {
	return orgmcp.Depth1Content(item)
}

func (embeddingContentRunner) itemContent(item Render) string {
	return orgmcp.ItemEmbeddingContent(item)
}

type embeddingContentCase struct {
	caseName string
	input    string
	markdown bool
	uid      string
	item     bool
	contains []string
	notIn    []string
}

func (c embeddingContentCase) name() string { return c.caseName }

func findItemByUID(t *testing.T, of *orgmcp.OrgFile, uid string) Render {
	t.Helper()
	item, ok := of.GetUid(NewUid(uid)).Split()
	if !ok || item == nil {
		t.Fatalf("item %s not found", uid)
	}
	return item
}

func (c embeddingContentCase) run(t *testing.T) {
	t.Helper()
	path := "fixture.org"
	if c.markdown {
		path = "fixture.md"
	}
	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), path, strings.NewReader(c.input)).Split()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	item := findItemByUID(t, of, c.uid)
	subject := embeddingContentSubject(embeddingContentRunner{})
	rendered := subject.depth1Content(item)
	if c.item {
		rendered = subject.itemContent(item)
	}
	for _, want := range c.contains {
		if !strings.Contains(rendered, want) {
			t.Errorf("embedding content lost %q\nrendered:\n%s", want, rendered)
		}
	}
	for _, unwanted := range c.notIn {
		if strings.Contains(rendered, unwanted) {
			t.Errorf("embedding content contains grandchild/deeper text %q\nrendered:\n%s", unwanted, rendered)
		}
	}
}

const embeddingOrgFixture = "* TODO Head\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\n  - direct bullet words\n    - nested sub-bullet words\n  - second direct bullet\n"

const embeddingNestedFixture = "* Root\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\n** Headers\n   :PROPERTIES:\n   :ID: 22222222\n   :END:\n*** Parsing\n    :PROPERTIES:\n    :ID: 33333333\n    :END:\n    - parse child words\n"

func TestEmbeddingContentDepth1(t *testing.T) {
	cases := []embeddingContentCase{
		{
			caseName: "org header includes direct bullets, excludes sub-bullets",
			input:    embeddingOrgFixture,
			uid:      "11111111",
			contains: []string{"direct bullet words", "second direct bullet"},
			notIn:    []string{"nested sub-bullet words"},
		},
		{
			caseName: "org bullet with children includes sub-bullet",
			input:    embeddingOrgFixture,
			uid:      "11111111.b0",
			contains: []string{"direct bullet words", "nested sub-bullet words"},
		},
		{
			caseName: "org leaf bullet unchanged",
			input:    embeddingOrgFixture,
			uid:      "11111111.b1",
			contains: []string{"second direct bullet"},
			notIn:    []string{"direct bullet words", "nested sub-bullet"},
		},
		{
			caseName: "md header includes direct children only",
			input:    "# Head <!-- ID: 22222222 -->\n\n- direct bullet words\n  - nested sub-bullet words\n",
			markdown: true,
			uid:      "22222222",
			contains: []string{"direct bullet words"},
			notIn:    []string{"nested sub-bullet words"},
		},
		{
			caseName: "md bullet includes sub-bullet",
			input:    "# Head <!-- ID: 22222222 -->\n\n- direct bullet words\n  - nested sub-bullet words\n",
			markdown: true,
			uid:      "22222222.b0",
			contains: []string{"direct bullet words", "nested sub-bullet words"},
		},
		{
			caseName: "nested header depth1 includes ancestor header path",
			input:    embeddingNestedFixture,
			uid:      "33333333",
			contains: []string{"Path: Root / Headers", "Parsing", "parse child words"},
		},
		{
			caseName: "leaf item includes full ancestor header path",
			input:    embeddingNestedFixture,
			uid:      "33333333.b0",
			item:     true,
			contains: []string{"Path: Root / Headers / Parsing", "parse child words"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}
