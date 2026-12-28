package orgmcp_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
	codeblock "github.com/p3rtang/org-mcp/orgmcp/code-block"
	"github.com/p3rtang/org-mcp/orgmcp/table"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/reader"
)

func openMarkdownFixture(t *testing.T, name string) *os.File {
	t.Helper()
	file, err := os.Open(filepath.Join("testdata", "markdown", name))
	if err != nil {
		t.Fatalf("open fixture %s: %v", name, err)
	}
	t.Cleanup(func() { file.Close() })
	return file
}

func assertEqual(t *testing.T, label string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got: %+v\nwant: %+v", label, got, want)
	}
}

func findHeaderByUID(t *testing.T, of *orgmcp.OrgFile, uid string) *orgmcp.Header {
	t.Helper()
	item, ok := of.GetUid(NewUid(uid)).Split()
	if !ok {
		t.Fatalf("header UID %s not found", uid)
	}
	header, ok := item.(*orgmcp.Header)
	if !ok {
		t.Fatalf("UID %s is %T, want *orgmcp.Header", uid, item)
	}
	return header
}

func findHeaderByPreview(t *testing.T, children []Render, preview string) *orgmcp.Header {
	t.Helper()
	for _, child := range children {
		header, ok := child.(*orgmcp.Header)
		if ok && strings.TrimSpace(header.Preview(100)) == preview {
			return header
		}
	}
	t.Fatalf("header with preview %q not found", preview)
	return nil
}

func findBulletByPreview(t *testing.T, children []Render, preview string) *orgmcp.Bullet {
	t.Helper()
	for _, child := range children {
		bullet, ok := child.(*orgmcp.Bullet)
		if ok && strings.TrimSpace(bullet.Preview(100)) == preview {
			return bullet
		}
	}
	t.Fatalf("bullet with preview %q not found", preview)
	return nil
}

func findPlainTextByPreview(t *testing.T, children []Render, preview string) *orgmcp.PlainText {
	t.Helper()
	for _, child := range children {
		text, ok := child.(*orgmcp.PlainText)
		if ok && strings.TrimSpace(text.Preview(100)) == preview {
			return text
		}
	}
	t.Fatalf("plain text with preview %q not found", preview)
	return nil
}

func findCodeBlock(t *testing.T, children []Render) *codeblock.CodeBlock {
	t.Helper()
	for _, child := range children {
		if block, ok := child.(*codeblock.CodeBlock); ok {
			return block
		}
	}
	t.Fatal("code block child not found")
	return nil
}

func findTable(t *testing.T, children []Render) *table.Table {
	t.Helper()
	for _, child := range children {
		if tbl, ok := child.(*table.Table); ok {
			return tbl
		}
	}
	t.Fatal("table child not found")
	return nil
}

func ownTags(header *orgmcp.Header) string {
	return strings.Join(header.Tags.UnwrapOrDefault(), ",")
}

func scheduledDate(header *orgmcp.Header) string {
	schedule, ok := header.Schedule().Split()
	if !ok {
		return ""
	}
	scheduled, ok := schedule.Values[orgmcp.Scheduled]
	if !ok {
		return ""
	}
	return scheduled.T.Format("2006-01-02")
}

type headerView struct {
	Level     int
	Status    RenderStatus
	Content   string
	Tags      string
	Owner     string
	Progress  string
	Scheduled string
}

func headerViewOf(header *orgmcp.Header) headerView {
	return headerView{
		Level:   header.Level(),
		Status:  header.Status(),
		Content: strings.TrimSpace(header.Preview(100)),
		Tags:    ownTags(header),
		Owner:   header.GetProperty("OWNER").UnwrapOrDefault(),
		Progress: header.Progress.Map(func(progress Progress) string {
			return fmt.Sprintf("%d/%d", progress.Complete, progress.Total)
		}).UnwrapOrDefault(),
		Scheduled: scheduledDate(header),
	}
}

type bulletView struct {
	Content  string
	Status   RenderStatus
	Checkbox bool
}

func bulletViewOf(bullet *orgmcp.Bullet) bulletView {
	return bulletView{
		Content:  strings.TrimSpace(bullet.Preview(100)),
		Status:   bullet.Status(),
		Checkbox: bullet.HasCheckbox(),
	}
}

type codeBlockView struct {
	Language string
	Content  string
}

func codeBlockViewOf(block *codeblock.CodeBlock) codeBlockView {
	return codeBlockView{
		Language: block.Language().UnwrapOrDefault(),
		Content:  strings.TrimSpace(block.Content()),
	}
}

func trimmedCells(items []string) []string {
	cells := make([]string, len(items))
	for i, item := range items {
		cells[i] = strings.TrimSpace(item)
	}
	return cells
}

func tableView(tbl *table.Table) []string {
	rows := tbl.ContentRows(true)
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = strings.Join(trimmedCells(row.Items()), "|")
	}
	return lines
}

func assertPlainMarkdown(t *testing.T, of *orgmcp.OrgFile) {
	t.Helper()
	root := findHeaderByPreview(t, of.Children(), "Project plan")
	assertEqual(t, "root header", headerViewOf(root), headerView{
		Level:   1,
		Status:  RenderStatus(orgmcp.None),
		Content: "Project plan",
	})
	findPlainTextByPreview(t, root.Children(), "Intro paragraph.")

	tasks := findHeaderByPreview(t, root.Children(), "Tasks")
	assertEqual(t, "Tasks header", headerViewOf(tasks), headerView{
		Level:   2,
		Status:  RenderStatus(orgmcp.None),
		Content: "Tasks",
	})
	assertEqual(t, "write spec bullet", bulletViewOf(findBulletByPreview(t, tasks.Children(), "write spec")), bulletView{
		Content:  "write spec",
		Status:   RenderStatus("UNCHECKED"),
		Checkbox: true,
	})
	parserBullet := findBulletByPreview(t, tasks.Children(), "implement parser")
	assertEqual(t, "implement parser bullet", bulletViewOf(parserBullet), bulletView{
		Content:  "implement parser",
		Status:   RenderStatus("CHECKED"),
		Checkbox: true,
	})
	assertEqual(t, "nested item bullet", bulletViewOf(findBulletByPreview(t, parserBullet.Children(), "nested item")), bulletView{
		Content:  "nested item",
		Status:   RenderStatus("UNCHECKED"),
		Checkbox: true,
	})

	data := findHeaderByPreview(t, tasks.Children(), "Data")
	assertEqual(t, "Data header", headerViewOf(data), headerView{
		Level:   3,
		Status:  RenderStatus(orgmcp.None),
		Content: "Data",
	})
	assertEqual(t, "Data table", tableView(findTable(t, data.Children())), []string{"Name|Value", "alpha|1"})
	assertEqual(t, "Data code block", codeBlockViewOf(findCodeBlock(t, data.Children())), codeBlockView{
		Language: "go",
		Content:  `fmt.Println("hi")`,
	})
}

func assertOrgMarkup(t *testing.T, of *orgmcp.OrgFile) {
	t.Helper()
	root := findHeaderByUID(t, of, "87654321")
	assertEqual(t, "root header", headerViewOf(root), headerView{
		Level:    1,
		Status:   RenderStatus(orgmcp.Todo),
		Content:  "Ship Markdown import",
		Owner:    "alice",
		Progress: "1/2",
	})
	findPlainTextByPreview(t, root.Children(), "Ship the importer.")
	assertEqual(t, "write parser bullet", bulletViewOf(findBulletByPreview(t, root.Children(), "write parser")), bulletView{
		Content:  "write parser",
		Status:   RenderStatus("UNCHECKED"),
		Checkbox: true,
	})
	assertEqual(t, "write fixtures bullet", bulletViewOf(findBulletByPreview(t, root.Children(), "write fixtures")), bulletView{
		Content:  "write fixtures",
		Status:   RenderStatus("CHECKED"),
		Checkbox: true,
	})
	assertEqual(t, "code block", codeBlockViewOf(findCodeBlock(t, root.Children())), codeBlockView{
		Language: "go",
		Content:  `fmt.Println("imported")`,
	})
}

type failingMarkdownReader struct {
	err error
}

func (r failingMarkdownReader) Read([]byte) (int, error) {
	return 0, r.err
}

type parsedItemView struct {
	TypeName string
	Preview  string
	Parent   int
}

func parsedItemPreview(item Render) string {
	switch item.TypeName() {
	case "header", "bullet", "text":
		return strings.TrimSpace(item.Preview(100))
	default:
		return ""
	}
}

func parsedItemViews(items []orgmcp.ParsedItem) []parsedItemView {
	views := make([]parsedItemView, len(items))
	for i, parsed := range items {
		parentIndex := -2
		if parsed.Parent == nil {
			parentIndex = -1
		} else {
			for j, candidate := range items {
				if candidate.Item == parsed.Parent {
					parentIndex = j
					break
				}
			}
		}
		view := parsedItemView{TypeName: "<nil>", Parent: parentIndex}
		if parsed.Item != nil {
			view.TypeName = parsed.Item.TypeName()
			view.Preview = parsedItemPreview(parsed.Item)
		}
		views[i] = view
	}
	return views
}

func errorMessages(errs []error) []string {
	messages := make([]string, len(errs))
	for i, err := range errs {
		messages[i] = fmt.Sprint(err)
	}
	return messages
}

type markdownParserItemsTest struct {
	name   string
	source func(t *testing.T) *reader.PeekReader
	check  func(t *testing.T, items []orgmcp.ParsedItem, errs []error)
}

func TestMarkdownParserItems(t *testing.T) {
	tests := []markdownParserItemsTest{
		{
			name: "yields items in order with resolved parents",
			source: func(t *testing.T) *reader.PeekReader {
				return reader.NewPeekReader(bufio.NewReader(openMarkdownFixture(t, "plain.md")))
			},
			check: func(t *testing.T, items []orgmcp.ParsedItem, errs []error) {
				t.Helper()
				assertEqual(t, "iterator errors", errorMessages(errs), []string{})
				assertEqual(t, "yielded items", parsedItemViews(items), []parsedItemView{
					{TypeName: "header", Preview: "Project plan", Parent: -1},
					{TypeName: "blank", Parent: 0},
					{TypeName: "text", Preview: "Intro paragraph.", Parent: 0},
					{TypeName: "blank", Parent: 0},
					{TypeName: "header", Preview: "Tasks", Parent: 0},
					{TypeName: "blank", Parent: 4},
					{TypeName: "bullet", Preview: "write spec", Parent: 4},
					{TypeName: "bullet", Preview: "implement parser", Parent: 4},
					{TypeName: "bullet", Preview: "nested item", Parent: 7},
					{TypeName: "blank", Parent: 4},
					{TypeName: "header", Preview: "Data", Parent: 4},
					{TypeName: "blank", Parent: 10},
					{TypeName: "table", Parent: 10},
					{TypeName: "blank", Parent: 10},
					{TypeName: "codeblock", Parent: 10},
				})
			},
		},
		{
			name: "yields reader errors and stops",
			source: func(t *testing.T) *reader.PeekReader {
				return reader.NewPeekReader(bufio.NewReader(failingMarkdownReader{err: errors.New("read failure")}))
			},
			check: func(t *testing.T, items []orgmcp.ParsedItem, errs []error) {
				t.Helper()
				assertEqual(t, "items on reader error", len(items), 0)
				assertEqual(t, "yielded errors", errorMessages(errs), []string{"read failure"})
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parser := orgmcp.NewMarkdownParser()
			var (
				items []orgmcp.ParsedItem
				errs  []error
			)
			for item, err := range parser.Items(tt.source(t)) {
				if err != nil {
					errs = append(errs, err)
					continue
				}
				items = append(items, item)
			}
			tt.check(t, items, errs)
		})
	}
}

type markdownImportTest struct {
	name      string
	fixture   string
	viaParser bool
	check     func(t *testing.T, of *orgmcp.OrgFile)
}

func TestMarkdownImport(t *testing.T) {
	tests := []markdownImportTest{
		{
			name:    "plain markdown baseline",
			fixture: "plain.md",
			check:   assertPlainMarkdown,
		},
		{
			name:      "org-mcp superset through MarkdownParser",
			fixture:   "org_markup.md",
			viaParser: true,
			check:     assertOrgMarkup,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := openMarkdownFixture(t, tt.fixture)
			var (
				of  *orgmcp.OrgFile
				err error
			)
			if tt.viaParser {
				of, err = orgmcp.OrgFileFromParser(context.Background(), orgmcp.NewMarkdownParser(), file).Split()
			} else {
				of, err = orgmcp.OrgFileFromMarkdown(context.Background(), file).Split()
			}
			if err != nil {
				t.Fatalf("parse markdown: %v", err)
			}
			assertEqual(t, "file type", of.FileType(), orgmcp.MarkdownFileType)
			tt.check(t, of)
		})
	}
}

func assertRoundTripTree(t *testing.T, of *orgmcp.OrgFile, edited bool) {
	t.Helper()
	root := findHeaderByUID(t, of, "11111111")
	// Render-time derivation turns the fixture's stored TODO [1/2]
	// into PROG [2/3] (2 of 3 progress-bearing children done: one
	// checked bullet + the DONE subheader; the nested unchecked
	// sub-bullet is not a direct child). The edited case flips the
	// word to DONE in the markdown text; the stored cookie text is
	// unchanged by the human edits.
	assertEqual(t, "root header", headerViewOf(root), headerView{
		Level:     1,
		Status:    map[bool]RenderStatus{false: RenderStatus(orgmcp.Prog), true: RenderStatus(orgmcp.Done)}[edited],
		Content:   "Release",
		Tags:      "release,docs",
		Owner:     "alice",
		Progress:  "2/3",
		Scheduled: "2026-12-22",
	})
	assertEqual(t, "write importer bullet", bulletViewOf(findBulletByPreview(t, root.Children(), "write importer")), bulletView{
		Content:  "write importer",
		Status:   map[bool]RenderStatus{false: RenderStatus("UNCHECKED"), true: RenderStatus("CHECKED")}[edited],
		Checkbox: true,
	})
	fixtures := findBulletByPreview(t, root.Children(), "add fixtures")
	assertEqual(t, "add fixtures bullet", bulletViewOf(fixtures), bulletView{
		Content:  "add fixtures",
		Status:   RenderStatus("CHECKED"),
		Checkbox: true,
	})
	assertEqual(t, "nested follow-up bullet", bulletViewOf(findBulletByPreview(t, fixtures.Children(), "nested follow-up")), bulletView{
		Content:  "nested follow-up",
		Status:   RenderStatus("UNCHECKED"),
		Checkbox: true,
	})

	bodyPreview := map[bool]string{false: "A body paragraph", true: "A human-edited paragraph"}[edited]
	findPlainTextByPreview(t, root.Children(), bodyPreview)
	assertEqual(t, "code block", codeBlockViewOf(findCodeBlock(t, root.Children())), codeBlockView{
		Language: "go",
		Content:  `fmt.Println("hi")`,
	})
	assertEqual(t, "table", tableView(findTable(t, root.Children())), []string{"Name|Value", "a|1"})

	child := findHeaderByUID(t, of, "22222222")
	assertEqual(t, "child header", headerViewOf(child), headerView{
		Level:   2,
		Status:  RenderStatus(orgmcp.Done),
		Content: "Child task",
		Tags:    "child",
	})
	assertEqual(t, "child parent UID", child.ParentUid().String(), "11111111")
}

type markdownRoundTripTest struct {
	name   string
	edit   func(markdown string) string
	edited bool
}

func TestMarkdownRoundTrip(t *testing.T) {
	tests := []markdownRoundTripTest{
		{
			name: "preserves org metadata and structure",
		},
		{
			name: "human markdown edits flow back into org",
			edit: func(markdown string) string {
				markdown = strings.Replace(markdown, "# PROG Release", "# DONE Release", 1)
				markdown = strings.Replace(markdown, "- [ ] write importer", "- [x] write importer", 1)
				markdown = strings.Replace(markdown, "A body paragraph", "A human-edited paragraph", 1)
				return markdown
			},
			edited: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original, err := orgmcp.OrgFileFromReader(context.Background(), openMarkdownFixture(t, "roundtrip.org")).Split()
			if err != nil {
				t.Fatalf("OrgFileFromReader: %v", err)
			}
			assertEqual(t, "original file type", original.FileType(), orgmcp.OrgFileType)

			var rendered strings.Builder
			original.RenderMarkdown(&rendered, -1)
			markdown := rendered.String()
			if tt.edit != nil {
				markdown = tt.edit(markdown)
			}

			imported, err := orgmcp.OrgFileFromMarkdown(context.Background(), strings.NewReader(markdown)).Split()
			if err != nil {
				t.Fatalf("OrgFileFromMarkdown: %v\nmarkdown:\n%s", err, markdown)
			}
			assertEqual(t, "imported file type", imported.FileType(), orgmcp.MarkdownFileType)
			assertRoundTripTree(t, imported, tt.edited)
		})
	}
}
