package orgmcp_test

import (
	"context"
	"io"
	"iter"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/reader"
)

type parserCase interface {
	name() string
	run(t *testing.T)
}

func runParserCases(t *testing.T, cases []parserCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}

func openParserFixture(t *testing.T, name string) *os.File {
	t.Helper()
	file, err := os.Open(filepath.Join("testdata", "parser", name))
	if err != nil {
		t.Fatalf("open fixture %s: %v", name, err)
	}
	t.Cleanup(func() { file.Close() })
	return file
}

type parserEquivalenceCase struct {
	caseName  string
	fixture   string
	wantTypes []string
}

func (c parserEquivalenceCase) name() string { return c.caseName }

func (c parserEquivalenceCase) run(t *testing.T) {
	fromReader, err := orgmcp.OrgFileFromReader(context.Background(), openParserFixture(t, c.fixture)).Split()
	if err != nil {
		t.Fatalf("OrgFileFromReader: %v", err)
	}
	fromParser, err := orgmcp.OrgFileFromParser(context.Background(), orgmcp.NewOrgParser(), openParserFixture(t, c.fixture)).Split()
	if err != nil {
		t.Fatalf("OrgFileFromParser: %v", err)
	}

	var readerRender, parserRender strings.Builder
	fromReader.Render(&readerRender, -1)
	fromParser.Render(&parserRender, -1)
	if readerRender.String() != parserRender.String() {
		t.Errorf("parser output differs from default Org reader\nwant:\n%s\ngot:\n%s", readerRender.String(), parserRender.String())
	}

	gotTypes := map[string]bool{}
	var collectTypes func(items []Render)
	collectTypes = func(items []Render) {
		for _, item := range items {
			gotTypes[item.TypeName()] = true
			collectTypes(item.Children())
		}
	}
	collectTypes(fromParser.Children())
	for _, want := range c.wantTypes {
		if !gotTypes[want] {
			t.Errorf("expected parsed item type %q, got types %v", want, gotTypes)
		}
	}
}

// markdownishParser is a tiny non-Org front-end used to prove the shared
// builder accepts another syntax without Org-specific branches.
type markdownishParser struct{}

func (markdownishParser) Items(r *reader.PeekReader) iter.Seq2[orgmcp.ParsedItem, error] {
	return func(yield func(orgmcp.ParsedItem, error) bool) {
		var parent Render
		for {
			line, err := r.ReadBytes('\n')
			if err == io.EOF {
				return
			}
			if err != nil {
				yield(orgmcp.ParsedItem{}, err)
				return
			}
			text := strings.TrimSpace(string(line))
			var item orgmcp.ParsedItem
			switch {
			case strings.HasPrefix(text, "# "):
				header := orgmcp.NewHeader(orgmcp.Todo, strings.TrimPrefix(text, "# "))
				header.SetLevel(1)
				parent = &header
				item = orgmcp.ParsedItem{Item: &header}
			case strings.HasPrefix(text, "> "):
				textItem := orgmcp.NewPlainText(strings.TrimPrefix(text, "> "))
				item = orgmcp.ParsedItem{Item: &textItem, Parent: parent}
			case strings.HasPrefix(text, "### "):
				header := orgmcp.NewHeader(orgmcp.None, strings.TrimPrefix(text, "### "))
				header.SetLevel(3)
				item = orgmcp.ParsedItem{Item: &header, Parent: parent}
			default:
				continue
			}
			if !yield(item, nil) {
				return
			}
		}
	}
}

type parserFrontendCase struct{}

func (parserFrontendCase) name() string { return "custom frontend builds shared tree" }

func (parserFrontendCase) run(t *testing.T) {
	of, err := orgmcp.OrgFileFromParser(context.Background(), markdownishParser{}, openParserFixture(t, "markdownish.md")).Split()
	if err != nil {
		t.Fatalf("OrgFileFromParser: %v", err)
	}

	children := of.Children()
	if len(children) != 1 {
		t.Fatalf("expected 1 root child, got %d", len(children))
	}
	header, ok := children[0].(*orgmcp.Header)
	if !ok {
		t.Fatalf("expected header root child, got %T", children[0])
	}
	if header.Status() != RenderStatus(orgmcp.Todo) || strings.TrimSpace(header.Preview(100)) != "Mixed title" {
		t.Errorf("unexpected header: status=%q preview=%q", header.Status(), header.Preview(100))
	}

	var bodyText *orgmcp.PlainText
	var deep *orgmcp.Header
	for _, child := range header.Children() {
		switch typed := child.(type) {
		case *orgmcp.PlainText:
			bodyText = typed
		case *orgmcp.Header:
			deep = typed
		}
	}
	if bodyText == nil {
		t.Fatal("expected plain text child under header")
	}
	if got := strings.TrimSpace(bodyText.Preview(100)); got != "Mixed body" {
		t.Errorf("plain text preview = %q, want %q", got, "Mixed body")
	}
	if deep == nil {
		t.Fatal("expected nested header child")
	}
	if deep.Level() != 3 {
		t.Errorf("markdown heading level = %d, want 3", deep.Level())
	}
}

func TestParserCleanup(t *testing.T) {
	runParserCases(t, []parserCase{
		parserEquivalenceCase{
			caseName:  "header hierarchy",
			fixture:   "header_hierarchy.org",
			wantTypes: []string{"header"},
		},
		parserEquivalenceCase{
			caseName:  "body items from reader",
			fixture:   "body_items.org",
			wantTypes: []string{"header", "bullet", "text", "codeblock", "table"},
		},
		parserEquivalenceCase{
			caseName:  "schedule and properties travel with header",
			fixture:   "schedule_properties.org",
			wantTypes: []string{"header"},
		},
		parserFrontendCase{},
	})
}
