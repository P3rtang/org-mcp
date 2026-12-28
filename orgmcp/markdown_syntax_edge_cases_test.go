package orgmcp_test

import (
	"context"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
	codeblock "github.com/p3rtang/org-mcp/orgmcp/code-block"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

func codeBlocksAmong(children []Render) []*codeblock.CodeBlock {
	blocks := []*codeblock.CodeBlock{}
	for _, child := range children {
		if block, ok := child.(*codeblock.CodeBlock); ok {
			blocks = append(blocks, block)
		}
	}
	return blocks
}

func directBulletPreviews(children []Render) []string {
	previews := []string{}
	for _, child := range children {
		if bullet, ok := child.(*orgmcp.Bullet); ok {
			previews = append(previews, strings.TrimSpace(bullet.Preview(200)))
		}
	}
	return previews
}

func headersAmong(children []Render) []*orgmcp.Header {
	headers := []*orgmcp.Header{}
	for _, child := range children {
		if header, ok := child.(*orgmcp.Header); ok {
			headers = append(headers, header)
		}
	}
	return headers
}

func bulletsAmong(children []Render) []*orgmcp.Bullet {
	bullets := []*orgmcp.Bullet{}
	for _, child := range children {
		if bullet, ok := child.(*orgmcp.Bullet); ok {
			bullets = append(bullets, bullet)
		}
	}
	return bullets
}

func TestMarkdownFenceEdgeCases(t *testing.T) {
	of := mustParseMarkdownFixture(t, "fences.md")
	header := findHeaderByUID(t, of, "33333333")

	blocks := codeBlocksAmong(header.Children())
	assertEqual(t, "fence block count", len(blocks), 3)
	views := make([]codeBlockView, len(blocks))
	for i, block := range blocks {
		views[i] = codeBlockViewOf(block)
	}
	assertEqual(t, "fenced block contents", views, []codeBlockView{
		{Language: "go", Content: "fmt.Println(\"hi\")\n```go\nfmt.Println(\"bye\")"},
		{Language: "markdown", Content: "```\nnested fence\n```"},
		{Language: "text", Content: "```\ninner"},
	})
	findPlainTextByPreview(t, header.Children(), "```inline``` prose stays text")

	rendered := renderMarkdownForTest(t, of)
	if !strings.Contains(rendered, "````go") {
		t.Errorf("renderer did not lengthen fence around embedded backticks:\n%s", rendered)
	}
	reparsed := mustParseMarkdownString(t, rendered)
	reparsedHeader := findHeaderByUID(t, reparsed, "33333333")
	reparsedBlocks := codeBlocksAmong(reparsedHeader.Children())
	assertEqual(t, "reparsed fence block count", len(reparsedBlocks), 3)
	for i, block := range reparsedBlocks {
		assertEqual(t, "reparsed fenced block", codeBlockViewOf(block), views[i])
	}
	findPlainTextByPreview(t, reparsedHeader.Children(), "```inline``` prose stays text")
	assertEqual(t, "fence write-back is idempotent", renderMarkdownForTest(t, reparsed), rendered)
}

func TestMarkdownIndentationAndListVariants(t *testing.T) {
	of := mustParseMarkdownFixture(t, "lists.md")
	if headers := headersAmong(of.Children()); len(headers) != 1 {
		t.Fatalf("indented headings split the document into %d headers: %+v", len(headers), headers)
	}
	header := findHeaderByUID(t, of, "44444444")

	assertEqual(t, "direct bullet structure", directBulletPreviews(header.Children()), []string{
		"top",
		"parent",
		"tab separated item",
		"plus item",
		"first ordered",
		"second ordered",
		"",
		"",
		"",
		"half",
		"circle",
	})
	findPlainTextByPreview(t, header.Children(), "# indented code not heading")

	top := findBulletByPreview(t, header.Children(), "top")
	findPlainTextByPreview(t, top.Children(), "continuation text")

	parent := findBulletByPreview(t, header.Children(), "parent")
	findPlainTextByPreview(t, parent.Children(), "# not a heading inside list")
	tabChild := findBulletByPreview(t, parent.Children(), "tab child")
	assertEqual(t, "tab-indented child is nested under parent", tabChild.ParentUid().String(), parent.Uid().String())

	rendered := renderMarkdownForTest(t, of)
	for _, literal := range []string{
		"    # indented code not heading",
		"+ plus item",
		"1. first ordered",
		"2) second ordered",
		"- [-] half",
		"- [o] circle",
		"- [ ] ",
		"- [x] ",
		"tab separated item",
	} {
		if !strings.Contains(rendered, literal) {
			t.Errorf("markdown write-back lost list variant %q:\n%s", literal, rendered)
		}
	}

	reparsed := mustParseMarkdownString(t, rendered)
	if headers := headersAmong(reparsed.Children()); len(headers) != 1 {
		t.Fatalf("round-trip produced extra headers: %+v", headers)
	}
	assertEqual(t, "list write-back is idempotent", renderMarkdownForTest(t, reparsed), rendered)
}

func TestIndeterminateCheckboxDistinctionAcrossOrgAndMarkdown(t *testing.T) {
	original, err := orgmcp.OrgFileFromReader(context.Background(), openMarkdownFixture(t, "indeterminate.org")).Split()
	if err != nil {
		t.Fatalf("OrgFileFromReader: %v", err)
	}
	header := findHeaderByUID(t, original, "55555555")
	want := []string{"unchecked", "checked", "half", "circle"}
	assertEqual(t, "org bullet contents", directBulletPreviews(header.Children()), want)

	markers := []string{"- [ ] unchecked", "- [x] checked", "- [-] half", "- [o] circle"}
	orgRendered := renderOrgForTest(t, original)
	markdownRendered := renderMarkdownForTest(t, original)
	for _, literal := range markers {
		if !strings.Contains(orgRendered, literal) {
			t.Errorf("org write-back lost checkbox marker %q:\n%s", literal, orgRendered)
		}
		if !strings.Contains(markdownRendered, literal) {
			t.Errorf("markdown write-back lost checkbox marker %q:\n%s", literal, markdownRendered)
		}
	}

	reparsed := mustParseMarkdownString(t, markdownRendered)
	reparsedHeader := findHeaderByUID(t, reparsed, "55555555")
	assertEqual(t, "markdown bullet contents", directBulletPreviews(reparsedHeader.Children()), want)
	assertEqual(t, "checkbox marker write-back is idempotent", renderMarkdownForTest(t, reparsed), markdownRendered)
}

func TestMarkdownFrontMatterIsOpaquePreamble(t *testing.T) {
	of := mustParseMarkdownFixture(t, "frontmatter.md")
	if bullets := bulletsAmong(of.Children()); len(bullets) != 0 {
		t.Fatalf("front matter list lines became root bullets: %+v", bullets)
	}
	plains := plainTextPreviews(of.Children())
	if len(plains) == 0 {
		t.Fatal("front matter preamble was dropped")
	}
	wantPreamble := "---\ntitle: Example\ntags:\n  - docs\n  - markdown\n---"
	assertEqual(t, "front matter preamble", plains[0], wantPreamble)

	findHeaderByUID(t, of, "66666666")
	rendered := renderMarkdownForTest(t, of)
	if !strings.HasPrefix(rendered, wantPreamble) {
		t.Errorf("rendered markdown lost front matter preamble:\n%s", rendered)
	}

	reparsed := mustParseMarkdownString(t, rendered)
	if bullets := bulletsAmong(reparsed.Children()); len(bullets) != 0 {
		t.Fatalf("front matter became root bullets after round-trip: %+v", bullets)
	}
	assertEqual(t, "front matter write-back is idempotent", renderMarkdownForTest(t, reparsed), rendered)

	unclosed := mustParseMarkdownString(t, "---\n# Heading <!-- ID: 12121212 -->\n")
	findHeaderByUID(t, unclosed, "12121212")
}

func TestMarkdownUnsupportedConstructsStayPlainText(t *testing.T) {
	of := mustParseMarkdownFixture(t, "unsupported.md")
	header := findHeaderByUID(t, of, "77777777")
	if headers := headersAmong(header.Children()); len(headers) != 0 {
		t.Fatalf("unexpected structured headers under unsupported heading: %+v", headers)
	}

	// Setext is supported now: the underlined title is a level-1
	// header (sibling of the ATX heading above it) carrying the
	// Setext property, and the following lines nest under it.
	var setextHeader *orgmcp.Header
	for _, child := range of.Children() {
		if h, ok := child.(*orgmcp.Header); ok && h.Preview(60) == "Setext title" {
			setextHeader = h
		}
	}
	if setextHeader == nil {
		t.Fatal("setext title did not become a header")
	}
	if !setextHeader.Setext || setextHeader.Level() != 1 {
		t.Fatalf("setext header = level %d setext=%v, want level 1 setext", setextHeader.Level(), setextHeader.Setext)
	}
	if bullets := bulletsAmong(setextHeader.Children()); len(bullets) != 0 {
		t.Fatalf("blockquote lines became bullets: %+v", bullets)
	}
	if tables := markdownTables(setextHeader.Children()); len(tables) != 0 {
		t.Fatalf("blockquote table lines became structured tables: %+v", tables)
	}
	wantPlain := []string{
		"> quote line",
		"> - quoted bullet",
		"> | A | B |",
		"> | --- | --- |",
		"<div>",
		"raw html",
		"</div>",
		`[id]: https://example.com "title"`,
	}
	assertEqual(t, "preserved plain text lines", plainTextPreviews(setextHeader.Children()), wantPlain)

	rendered := renderMarkdownForTest(t, of)
	reparsed := mustParseMarkdownString(t, rendered)
	reparsedSetext := findHeaderByUID(t, reparsed, setextHeader.Uid().String())
	assertEqual(t, "unsupported construct write-back is idempotent", renderMarkdownForTest(t, reparsed), rendered)
	assertEqual(t, "unsupported plain text survives", plainTextPreviews(reparsedSetext.Children()), wantPlain)
}
