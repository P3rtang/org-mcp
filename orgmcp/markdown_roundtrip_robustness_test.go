package orgmcp_test

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/p3rtang/org-mcp/orgmcp"
	codeblock "github.com/p3rtang/org-mcp/orgmcp/code-block"
	"github.com/p3rtang/org-mcp/orgmcp/table"
)

func TestMarkdownMetadataCaseAndInlineComments(t *testing.T) {
	of := mustParseMarkdownString(t, "# Task <!-- id: 99999999; owner: bob -->\n")
	header := findHeaderByUID(t, of, "99999999")
	assertEqual(t, "lowercase owner metadata", header.GetProperty("OWNER").UnwrapOrDefault(), "bob")
	rendered := renderMarkdownForTest(t, of)
	if !strings.Contains(rendered, "<!-- ID: 99999999; OWNER: bob-->") {
		t.Errorf("metadata keys were not canonicalized:\n%s", rendered)
	}

	comments := mustParseMarkdownString(t, `# Task <!-- ID: 123 -->`+"\n\n"+
		"<!-- just a note: hello there -->\n"+
		"- item <!-- OWNER: inline -->\n\n"+
		"<!--\nfreeform: first\nsecond line\n-->\n")
	commentsHeader := findHeaderByUID(t, comments, "123")
	if commentsHeader.GetProperty("OWNER").IsSome() {
		t.Errorf("inline bullet comment leaked onto header: %#v", commentsHeader.GetProperty("OWNER"))
	}
	renderedComments := renderMarkdownForTest(t, comments)
	for _, literal := range []string{
		"<!-- just a note: hello there -->",
		"- item <!-- OWNER: inline -->",
		"<!--\nfreeform: first\nsecond line\n-->",
	} {
		if !strings.Contains(renderedComments, literal) {
			t.Errorf("comment lost or rewritten %q:\n%s", literal, renderedComments)
		}
	}
	assertEqual(t, "comment round-trip is idempotent", renderMarkdownForTest(t, mustParseMarkdownString(t, renderedComments)), renderedComments)

	preamble := mustParseMarkdownString(t, "<!-- ID: 44444444 -->\n# Heading\n")
	findHeaderByUID(t, preamble, "44444444")
}

func TestMarkdownDeepHeadingBodyBlocksStayFlushLeft(t *testing.T) {
	source := "### Deep <!-- ID: 10000001 -->\n\n" +
		"| A | B |\n| --- | --- |\n| 1 | 2 |\n\n" +
		"```go\nfmt.Println()\n```\n\n" +
		"Paragraph.\n"
	of := mustParseMarkdownString(t, source)
	header := findHeaderByUID(t, of, "10000001")
	assertEqual(t, "deep header child count", len(header.Children()), 3)
	rendered := renderMarkdownForTest(t, of)
	if strings.Contains(rendered, "    | A | B |") || strings.Contains(rendered, "    ```go") {
		t.Errorf("deep heading body blocks were indented into code:\n%s", rendered)
	}
	reparsed := mustParseMarkdownString(t, rendered)
	reparsedHeader := findHeaderByUID(t, reparsed, "10000001")
	assertEqual(t, "deep header children survive", len(reparsedHeader.Children()), 3)
	if _, ok := reparsedHeader.Children()[0].(*table.Table); !ok {
		t.Errorf("table became %T after round-trip", reparsedHeader.Children()[0])
	}
	if _, ok := reparsedHeader.Children()[1].(*codeblock.CodeBlock); !ok {
		t.Errorf("codeblock became %T after round-trip", reparsedHeader.Children()[1])
	}
	findPlainTextByPreview(t, reparsedHeader.Children(), "Paragraph.")
	assertEqual(t, "deep heading write-back is idempotent", renderMarkdownForTest(t, reparsed), rendered)

	listAndBlock := mustParseMarkdownString(t, "## Heading <!-- ID: 20000002 -->\n\n- plain bullet\n\n| A | B |\n| --- | --- |\n| 1 | 2 |\n")
	blockRendered := renderMarkdownForTest(t, listAndBlock)
	blockReparsed := mustParseMarkdownString(t, blockRendered)
	blockHeader := findHeaderByUID(t, blockReparsed, "20000002")
	tbl := findTable(t, blockHeader.Children())
	assertEqual(t, "block after list stays under header", tbl.ParentUid().String(), "20000002")
	assertEqual(t, "list/block write-back is idempotent", renderMarkdownForTest(t, blockReparsed), blockRendered)
}

func TestMarkdownLevelSevenHeadingRoundTrip(t *testing.T) {
	of := mustParseMarkdownString(t, "####### Deep seven <!-- ID: 70000007 -->\n")
	header := findHeaderByUID(t, of, "70000007")
	assertEqual(t, "level seven parsed", header.Level(), 7)
	rendered := renderMarkdownForTest(t, of)
	reparsed := mustParseMarkdownString(t, rendered)
	reparsedHeader := findHeaderByUID(t, reparsed, "70000007")
	assertEqual(t, "level seven survives round-trip", reparsedHeader.Level(), 7)
	assertEqual(t, "level seven is idempotent", renderMarkdownForTest(t, reparsed), rendered)
}

func TestMarkdownTableCodeSpanAndAlignment(t *testing.T) {
	source := "# Table <!-- ID: 30000003 -->\n\n" +
		"| Name | Expr | Num |\n" +
		"| :--- | :---: | ---: |\n" +
		"| banana | `x|y` | 7 |\n"
	of := mustParseMarkdownString(t, source)
	header := findHeaderByUID(t, of, "30000003")
	tbl := findTable(t, header.Children())
	assertEqual(t, "alignments parsed", tbl.MarkdownAlignments(), []string{"left", "center", "right"})
	assertEqual(t, "content row cells", trimmedCells(tbl.ContentRows(false)[0].Items()), []string{"banana", "`x\\vert{}y`", "7"})
	rendered := renderMarkdownForTest(t, of)
	for _, literal := range []string{"| :--- | :---: | ---: |", "| banana | `x\\|y` | 7 |"} {
		if !strings.Contains(rendered, literal) {
			t.Errorf("table write-back missing %q:\n%s", literal, rendered)
		}
	}
	reparsed := mustParseMarkdownString(t, rendered)
	reparsedTable := findTable(t, findHeaderByUID(t, reparsed, "30000003").Children())
	assertEqual(t, "alignments survive round-trip", reparsedTable.MarkdownAlignments(), []string{"left", "center", "right"})
	assertEqual(t, "table code-span round-trip is idempotent", renderMarkdownForTest(t, reparsed), rendered)
}

func TestMarkdownFenceInfoMetadataAndTrailingBlankLines(t *testing.T) {
	source := "# Fence <!-- ID: 40000004 -->\n\n```go <!-- #+NAME: mycode -->\nline\n\n```\n"
	of := mustParseMarkdownString(t, source)
	header := findHeaderByUID(t, of, "40000004")
	block := findCodeBlock(t, header.Children())
	assertEqual(t, "fence language", block.Language().UnwrapOrDefault(), "go")
	assertEqual(t, "fence block name", block.Name().UnwrapOrDefault(), "mycode")
	assertEqual(t, "fence trailing blank line retained", block.Content(), "line\n\n")
	rendered := renderMarkdownForTest(t, of)
	if !strings.Contains(rendered, "<!-- #+NAME: mycode -->") || !strings.Contains(rendered, "```go\nline\n\n```\n") {
		t.Errorf("fence write-back lost metadata/content:\n%s", rendered)
	}
	reparsed := mustParseMarkdownString(t, rendered)
	reparsedBlock := findCodeBlock(t, findHeaderByUID(t, reparsed, "40000004").Children())
	assertEqual(t, "fence blank lines survive", reparsedBlock.Content(), "line\n\n")
	assertEqual(t, "fence write-back is idempotent", renderMarkdownForTest(t, reparsed), rendered)
}

func TestMarkdownUnnamedTableAvoidsExistingNamedCollision(t *testing.T) {
	baseOf := mustParseMarkdownString(t, "# T <!-- ID: 50000005 -->\n\n| A |\n| --- |\n| 1 |\n")
	baseHeader := findHeaderByUID(t, baseOf, "50000005")
	baseUID := strings.TrimPrefix(findTable(t, baseHeader.Children()).Uid().String(), "50000005.")
	source := "# T <!-- ID: 50000005 -->\n\n" +
		"<!-- #+NAME: " + baseUID + " -->\n| A |\n| --- |\n| 1 |\n\n" +
		"| A |\n| --- |\n| 1 |\n"
	of := mustParseMarkdownString(t, source)
	tables := markdownTables(findHeaderByUID(t, of, "50000005").Children())
	assertEqual(t, "table count", len(tables), 2)
	assertEqual(t, "existing named table uid", tables[0].Uid().String(), "50000005."+baseUID)
	assertEqual(t, "new unnamed table uid", tables[1].Uid().String(), "50000005."+baseUID+"_2")
}

func TestOrgToMarkdownStylePreservesProseAndConvertsLinks(t *testing.T) {
	orgContent := "* Task\n  :PROPERTIES:\n  :ID: 60000006\n  :END:\n  See 2 * 3 * 4 and approx ~5 items and ~code~ and [[https://example.com][Example]].\n"
	of, err := orgmcp.OrgFileFromReader(context.Background(), strings.NewReader(orgContent)).Split()
	if err != nil {
		t.Fatalf("OrgFileFromReader: %v", err)
	}
	rendered := renderMarkdownForTest(t, of)
	if strings.Contains(rendered, "2 ** 3 ** 4") {
		t.Errorf("multiplication was converted as bold:\n%s", rendered)
	}
	for _, want := range []string{"2 * 3 * 4", "approx ~5 items and `code`", "[Example](https://example.com)"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("markdown export missing %q:\n%s", want, rendered)
		}
	}
}

func TestPreviewTruncatesOnUTF8Boundary(t *testing.T) {
	content := strings.Repeat("a", 59) + "🚀tail"
	of := mustParseMarkdownString(t, "# "+content+" <!-- ID: 61000061 -->\n")
	header := findHeaderByUID(t, of, "61000061")
	preview := header.Preview(60)
	if !utf8.ValidString(preview) || strings.Contains(preview, "\uFFFD") {
		t.Errorf("preview split UTF-8 rune: %q", preview)
	}
	if len(preview) > 60 {
		t.Errorf("preview exceeds 60 bytes: %d", len(preview))
	}
}

func TestMarkdownCRLineEndingsAndMidFileBOM(t *testing.T) {
	of := mustParseMarkdownString(t, "# Title\rBody\r- item\r")
	headers := headersAmong(of.Children())
	if len(headers) != 1 || headers[0].Preview(100) != "Title" {
		t.Fatalf("CR-only heading not parsed: %+v", of.Children())
	}
	header := headers[0]
	assertEqual(t, "CR-only text body", plainTextPreviews(header.Children()), []string{"Body"})
	bullets := bulletsAmong(header.Children())
	assertEqual(t, "CR-only bullet count", len(bullets), 1)
	assertEqual(t, "CR-only bullet text", strings.TrimSpace(bullets[0].Preview(100)), "item")

	midBOM := mustParseMarkdownString(t, "Text\n\n\ufeff# Heading\n")
	if headers := headersAmong(midBOM.Children()); len(headers) != 1 || headers[0].Preview(100) != "Heading" {
		t.Fatalf("mid-file BOM heading was not parsed: %+v", midBOM.Children())
	}
}

func TestMarkdownSchedulePreservesTime(t *testing.T) {
	of := mustParseMarkdownString(t, "# Task <!-- ID: 62000062; SCHEDULED: <2026-01-02 Fri 10:30>; DEADLINE: <2026-01-06 Tue +1w> -->\n")
	header := findHeaderByUID(t, of, "62000062")
	schedule, ok := header.Schedule().Split()
	if !ok {
		t.Fatal("schedule missing")
	}
	if got := schedule.Values[orgmcp.Scheduled].T.Format("2006-01-02 15:04"); got != "2026-01-02 10:30" {
		t.Errorf("scheduled time = %q, want 2026-01-02 10:30", got)
	}
	rendered := renderMarkdownForTest(t, of)
	if !strings.Contains(rendered, "SCHEDULED: <2026-01-02 Fri 10:30>") {
		t.Errorf("markdown schedule lost time:\n%s", rendered)
	}
}
