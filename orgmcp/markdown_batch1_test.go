package orgmcp_test

import (
	"context"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/table"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

func renderMarkdownForTest(t *testing.T, of *orgmcp.OrgFile) string {
	t.Helper()
	var rendered strings.Builder
	of.RenderMarkdown(&rendered, -1)
	return rendered.String()
}

func renderOrgForTest(t *testing.T, of *orgmcp.OrgFile) string {
	t.Helper()
	var rendered strings.Builder
	of.Render(&rendered, -1)
	return rendered.String()
}

func markdownTables(children []Render) []*table.Table {
	tables := []*table.Table{}
	for _, child := range children {
		if tbl, ok := child.(*table.Table); ok {
			tables = append(tables, tbl)
		}
	}
	return tables
}

func TestMarkdownLiteralWriteBack(t *testing.T) {
	markdown := renderMarkdownForTest(t, mustParseMarkdownFixture(t, "literals.md"))
	for _, literal := range []string{
		"https://example.com/a",
		"https://example.org/b",
		"**strong**",
		"*emph*",
		"`code`",
		"~literal~",
		"2 * 3",
	} {
		if !strings.Contains(markdown, literal) {
			t.Errorf("markdown write-back lost literal %q:\n%s", literal, markdown)
		}
	}

	reparsed := mustParseMarkdownString(t, markdown)
	assertEqual(t, "markdown write-back is idempotent", renderMarkdownForTest(t, reparsed), markdown)

	orgFile, err := orgmcp.OrgFileFromReader(context.Background(), openMarkdownFixture(t, "literals.org")).Split()
	if err != nil {
		t.Fatalf("OrgFileFromReader: %v", err)
	}
	exported := renderMarkdownForTest(t, orgFile)
	if !strings.Contains(exported, "See https://example.com/a and https://example.org/b.") {
		t.Errorf("Org->Markdown export mangled URLs:\n%s", exported)
	}
}

func TestMarkdownTableWriteBack(t *testing.T) {
	of := mustParseMarkdownFixture(t, "tables.md")
	header := findHeaderByUID(t, of, "22222222")

	tables := markdownTables(header.Children())
	assertEqual(t, "table count", len(tables), 4)
	findPlainTextByPreview(t, header.Children(), "|")

	rendered := renderMarkdownForTest(t, of)
	if !strings.Contains(rendered, `| a \| b | c |`) {
		t.Errorf("escaped pipe cell not rendered correctly:\n%s", rendered)
	}
	if !strings.Contains(rendered, "| 1 | 2 |\n\n  | E | F |") {
		t.Errorf("adjacent tables missing separator blank line:\n%s", rendered)
	}
	if !strings.Contains(rendered, "|  |  |") {
		t.Errorf("empty table row was dropped:\n%s", rendered)
	}

	reparsed := mustParseMarkdownString(t, rendered)
	reparsedHeader := findHeaderByUID(t, reparsed, "22222222")
	assertEqual(t, "table count after reparse", len(markdownTables(reparsedHeader.Children())), 4)
	assertEqual(t, "table write-back is idempotent", renderMarkdownForTest(t, reparsed), rendered)
}

func TestOrgPropertiesPreserveOrder(t *testing.T) {
	original, err := orgmcp.OrgFileFromReader(context.Background(), openMarkdownFixture(t, "properties.org")).Split()
	if err != nil {
		t.Fatalf("OrgFileFromReader: %v", err)
	}
	rendered := renderOrgForTest(t, original)
	wantDrawer := "  :PROPERTIES:\n  :OWNER: alice\n  :NOTE: a;b;c\n  :ID: 33333333\n  :ARROW: x-->y\n  :END:\n"
	if !strings.Contains(rendered, wantDrawer) {
		t.Fatalf("org property drawer lost source order:\n%s", rendered)
	}
	for i := 0; i < 20; i++ {
		assertEqual(t, "org property order is stable across renders", renderOrgForTest(t, original), rendered)
	}

	reparsed, err := orgmcp.OrgFileFromReader(context.Background(), strings.NewReader(rendered)).Split()
	if err != nil {
		t.Fatalf("reparse org: %v", err)
	}
	assertEqual(t, "org property render is idempotent", renderOrgForTest(t, reparsed), rendered)
}

func TestMarkdownPropertiesOrderingAndEscaping(t *testing.T) {
	orgFile, err := orgmcp.OrgFileFromReader(context.Background(), openMarkdownFixture(t, "properties.org")).Split()
	if err != nil {
		t.Fatalf("OrgFileFromReader: %v", err)
	}
	rendered := renderMarkdownForTest(t, orgFile)
	start := strings.Index(rendered, "<!--")
	end := strings.Index(rendered, "-->")
	if start < 0 || end < start {
		t.Fatalf("property comment missing:\n%s", rendered)
	}
	assertEqual(t, "property comment", rendered[start:end+3], "<!-- OWNER: alice; NOTE: a\\;b\\;c; ID: 33333333; ARROW: x--\\>y-->")

	reparsed := mustParseMarkdownString(t, rendered)
	header := findHeaderByUID(t, reparsed, "33333333")
	assertEqual(t, "OWNER property", header.GetProperty("OWNER").UnwrapOrDefault(), "alice")
	assertEqual(t, "NOTE property", header.GetProperty("NOTE").UnwrapOrDefault(), "a;b;c")
	assertEqual(t, "ARROW property", header.GetProperty("ARROW").UnwrapOrDefault(), "x-->y")
	assertEqual(t, "property write-back is idempotent", renderMarkdownForTest(t, reparsed), rendered)
}

func mustParseMarkdownFixture(t *testing.T, fixture string) *orgmcp.OrgFile {
	t.Helper()
	of, err := orgmcp.OrgFileFromMarkdown(context.Background(), openMarkdownFixture(t, fixture)).Split()
	if err != nil {
		t.Fatalf("OrgFileFromMarkdown(%s): %v", fixture, err)
	}
	return of
}

func mustParseMarkdownString(t *testing.T, markdown string) *orgmcp.OrgFile {
	t.Helper()
	of, err := orgmcp.OrgFileFromMarkdown(context.Background(), strings.NewReader(markdown)).Split()
	if err != nil {
		t.Fatalf("OrgFileFromMarkdown: %v\nmarkdown:\n%s", err, markdown)
	}
	return of
}
