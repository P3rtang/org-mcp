package orgmcp_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
	codeblock "github.com/p3rtang/org-mcp/orgmcp/code-block"
	"github.com/p3rtang/org-mcp/orgmcp/table"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

type scheduleView struct {
	Scheduled string
	Deadline  string
	Closed    string
}

func scheduleViewOf(header *orgmcp.Header) scheduleView {
	schedule, ok := header.Schedule().Split()
	if !ok {
		return scheduleView{}
	}
	format := func(status orgmcp.ScheduleStatus, layout string) string {
		value, ok := schedule.Values[status]
		if !ok || value.T.IsZero() {
			return ""
		}
		return value.T.Format(layout)
	}
	return scheduleView{
		Scheduled: format(orgmcp.Scheduled, "2006-01-02"),
		Deadline:  format(orgmcp.Deadline, "2006-01-02"),
		Closed:    format(orgmcp.Closed, "2006-01-02 15:04"),
	}
}

func TestMarkdownSchedulesMergeAndKeepCaseInsensitiveKeys(t *testing.T) {
	of := mustParseMarkdownFixture(t, "schedules.md")
	header := findHeaderByUID(t, of, "44444444")
	want := scheduleView{
		Scheduled: "2026-01-02",
		Deadline:  "2026-01-06",
		Closed:    "2026-01-03 10:30",
	}
	assertEqual(t, "parsed schedule", scheduleViewOf(header), want)

	rendered := renderMarkdownForTest(t, of)
	reparsed := mustParseMarkdownString(t, rendered)
	assertEqual(t, "schedule survives markdown round-trip", scheduleViewOf(findHeaderByUID(t, reparsed, "44444444")), want)

	orgOf := mustParseMarkdownFixture(t, "schedules.md")
	orgOf.SetFileType(orgmcp.OrgFileType)
	orgRendered := renderOrgForTest(t, orgOf)
	orgReparsed, err := orgmcp.OrgFileFromReader(context.Background(), strings.NewReader(orgRendered)).Split()
	if err != nil {
		t.Fatalf("OrgFileFromReader: %v", err)
	}
	assertEqual(t, "schedule survives org round-trip", scheduleViewOf(findHeaderByUID(t, orgReparsed, "44444444")), want)
}

func TestMarkdownLateStandaloneIDRebuildsIdentity(t *testing.T) {
	of := mustParseMarkdownFixture(t, "standalone_id.md")
	header := findHeaderByUID(t, of, "88888888")
	assertEqual(t, "header uid", header.Uid().String(), "88888888")

	for _, preview := range []string{"early child", "later child"} {
		bullet := findBulletByPreview(t, header.Children(), preview)
		assertEqual(t, preview+" parent uid", bullet.ParentUid().String(), "88888888")
		resolved, ok := of.GetUid(bullet.Uid()).Split()
		if !ok {
			t.Fatalf("bullet %s uid %s missing from index", preview, bullet.Uid())
		}
		assertEqual(t, preview+" resolved bullet", resolved, Render(bullet))
	}
}

type markdownErrorTest struct {
	name    string
	fixture string
	wantID  string
}

func TestMarkdownIdentityErrors(t *testing.T) {
	tests := []markdownErrorTest{
		{name: "duplicate sibling ids", fixture: "duplicate_ids.md", wantID: "77777777"},
		{name: "duplicate root ids", fixture: "duplicate_root_ids.md", wantID: "55555555"},
		{name: "root collision on id zero", fixture: "id_zero.md", wantID: "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := orgmcp.OrgFileFromMarkdown(context.Background(), openMarkdownFixture(t, tt.fixture)).Split()
			if err == nil {
				t.Fatalf("expected duplicate identity error for %s", tt.fixture)
			}
			if !strings.Contains(err.Error(), tt.wantID) {
				t.Errorf("error %q does not name duplicate uid %s", err, tt.wantID)
			}
		})
	}
}

func TestMarkdownBlockIdentityRoundTrip(t *testing.T) {
	original, err := orgmcp.OrgFileFromReader(context.Background(), openMarkdownFixture(t, "block_identity.org")).Split()
	if err != nil {
		t.Fatalf("OrgFileFromReader: %v", err)
	}
	markdown := renderMarkdownForTest(t, original)
	for _, metadata := range []string{
		"#+NAME: sample-code",
		"#+NAME: sample-table",
		"#+TYPE: Name=text,Count=int",
	} {
		if !strings.Contains(markdown, metadata) {
			t.Errorf("markdown export omitted block metadata %q:\n%s", metadata, markdown)
		}
	}

	reparsed := mustParseMarkdownString(t, markdown)
	header := findHeaderByUID(t, reparsed, "99999999")
	code, ok := header.Children()[0].(*codeblock.CodeBlock)
	if !ok {
		t.Fatalf("first child is %T, want codeblock", header.Children()[0])
	}
	assertEqual(t, "codeblock name", code.Name().UnwrapOrDefault(), "sample-code")
	assertEqual(t, "codeblock uid", code.Uid().String(), "99999999.sample-code")

	tbl, ok := header.Children()[1].(*table.Table)
	if !ok {
		t.Fatalf("second child is %T, want table", header.Children()[1])
	}
	assertEqual(t, "table uid", tbl.Uid().String(), "99999999.sample-table")
	assertEqual(t, "table type", tbl.GetTypes(), "Name=text,Count=int")
	assertEqual(t, "block identity markdown is idempotent", renderMarkdownForTest(t, reparsed), markdown)
}

func TestMarkdownBlockIdentityImport(t *testing.T) {
	of := mustParseMarkdownFixture(t, "block_identity.md")
	header := findHeaderByUID(t, of, "99999999")
	code, ok := header.Children()[0].(*codeblock.CodeBlock)
	if !ok {
		t.Fatalf("first child is %T, want codeblock", header.Children()[0])
	}
	assertEqual(t, "imported codeblock name", code.Name().UnwrapOrDefault(), "sample-code")
	assertEqual(t, "imported codeblock uid", code.Uid().String(), "99999999.sample-code")

	tbl, ok := header.Children()[1].(*table.Table)
	if !ok {
		t.Fatalf("second child is %T, want table", header.Children()[1])
	}
	assertEqual(t, "imported table uid", tbl.Uid().String(), "99999999.sample-table")
	assertEqual(t, "imported table type", tbl.GetTypes(), "Name=text,Count=int")
}

func TestMarkdownUnnamedTableUIDIsStableAcrossLoads(t *testing.T) {
	first := mustParseMarkdownFixture(t, "table_identity.md")
	second := mustParseMarkdownFixture(t, "table_identity.md")
	firstTable := findTable(t, findHeaderByUID(t, first, "24681357").Children())
	secondTable := findTable(t, findHeaderByUID(t, second, "24681357").Children())
	assertEqual(t, "unnamed table uid is stable", firstTable.Uid().String(), secondTable.Uid().String())
	if !strings.HasPrefix(firstTable.Uid().String(), "24681357.") {
		t.Fatalf("table uid %q is not scoped to its parent header", firstTable.Uid())
	}
	if _, ok := first.GetUid(firstTable.Uid()).Split(); !ok {
		t.Fatalf("table uid %q missing from OrgFile index", firstTable.Uid())
	}

	rendered := renderMarkdownForTest(t, first)
	reparsed := mustParseMarkdownString(t, rendered)
	reparsedTable := findTable(t, findHeaderByUID(t, reparsed, "24681357").Children())
	assertEqual(t, "table uid survives markdown round-trip", reparsedTable.Uid().String(), firstTable.Uid().String())

	plain := "# Plain report\n\n| Name | Value |\n| --- | --- |\n| a | 1 |\n"
	plainFirst := mustParseMarkdownString(t, plain)
	plainSecond := mustParseMarkdownString(t, plain)
	plainFirstTable := findTable(t, plainFirst.Children()[0].Children())
	plainSecondTable := findTable(t, plainSecond.Children()[0].Children())
	assertEqual(t, "plain markdown header uid is stable", plainFirst.Children()[0].Uid().String(), plainSecond.Children()[0].Uid().String())
	assertEqual(t, "plain markdown table uid is stable", plainFirstTable.Uid().String(), plainSecondTable.Uid().String())
}

func plainTextPreviews(children []Render) []string {
	previews := []string{}
	for _, child := range children {
		if text, ok := child.(*orgmcp.PlainText); ok {
			previews = append(previews, strings.TrimSpace(text.Preview(200)))
		}
	}
	return previews
}

func TestMarkdownCommentsKeepTrailingTextAndMultilineContent(t *testing.T) {
	of := mustParseMarkdownFixture(t, "comments.md")
	header := findHeaderByUID(t, of, "13572468")

	assertEqual(t, "OWNER property", header.GetProperty("OWNER").UnwrapOrDefault(), "alice")
	assertEqual(t, "NOTE property", header.GetProperty("NOTE").UnwrapOrDefault(), "first line")
	assertEqual(t, "SECOND property", header.GetProperty("SECOND").UnwrapOrDefault(), "second line")

	plain := plainTextPreviews(header.Children())
	assertEqual(t, "content lines after comment extraction", plain, []string{
		"<!-- just a note --> trailing note text",
		"trailing owner text",
		"<!--\nfreeform\nmultiline note\n-->",
		"Body paragraph.",
	})

	rendered := renderMarkdownForTest(t, of)
	for _, literal := range []string{
		"<!-- just a note --> trailing note text",
		"trailing owner text",
		"freeform\nmultiline note",
		"Body paragraph.",
	} {
		if !strings.Contains(rendered, literal) {
			t.Errorf("markdown write-back lost %q:\n%s", literal, rendered)
		}
	}
	reparsed := mustParseMarkdownString(t, rendered)
	reparsedHeader := findHeaderByUID(t, reparsed, "13572468")
	assertEqual(t, "reparsed OWNER", reparsedHeader.GetProperty("OWNER").UnwrapOrDefault(), "alice")
	assertEqual(t, "reparsed NOTE", reparsedHeader.GetProperty("NOTE").UnwrapOrDefault(), "first line")
	assertEqual(t, "reparsed SECOND", reparsedHeader.GetProperty("SECOND").UnwrapOrDefault(), "second line")
	assertEqual(t, "reparsed content lines", plainTextPreviews(reparsedHeader.Children()), plain)
	assertEqual(t, "comment write-back is idempotent", renderMarkdownForTest(t, reparsed), rendered)
}

type headerTokenTest struct {
	name     string
	markdown string
	uid      string
	level    int
	content  string
	progress string
	tags     string
}

func TestMarkdownHeaderTokenEdgeCases(t *testing.T) {
	tests := []headerTokenTest{
		{
			name:     "extra progress separator is not progress",
			markdown: "# Task [1/2/3] <!-- ID: 10000001 -->",
			uid:      "10000001", level: 1, content: "Task [1/2/3]",
		},
		{
			name:     "empty progress is not progress",
			markdown: "# Task [/] <!-- ID: 10000002 -->",
			uid:      "10000002", level: 1, content: "Task [/]",
		},
		{
			name:     "overflowing progress is not progress",
			markdown: "# Task [999999999999999999999999/2] <!-- ID: 10000003 -->",
			uid:      "10000003", level: 1, content: "Task [999999999999999999999999/2]",
		},
		{
			name:     "empty tags token is content",
			markdown: "# Task :: <!-- ID: 10000004 -->",
			uid:      "10000004", level: 1, content: "Task ::",
		},
		{
			name:     "lone colon is content",
			markdown: "# Task : <!-- ID: 10000005 -->",
			uid:      "10000005", level: 1, content: "Task :",
		},
		{
			name:     "valid progress",
			markdown: "# Task [1/2] <!-- ID: 10000006 -->",
			uid:      "10000006", level: 1, content: "Task", progress: "1/2",
		},
		{
			name:     "valid tags",
			markdown: "# Task :a:b: <!-- ID: 10000007 -->",
			uid:      "10000007", level: 1, content: "Task", tags: "a,b",
		},
		{
			name:     "ATX closing hashes are stripped",
			markdown: "## Title ### <!-- ID: 10000008 -->",
			uid:      "10000008", level: 2, content: "Title",
		},
		{
			name:     "hash without preceding space stays in title",
			markdown: "# Title# <!-- ID: 10000009 -->",
			uid:      "10000009", level: 1, content: "Title#",
		},
		{
			name:     "UTF-8 BOM does not hide first heading",
			markdown: "\ufeff# BOM Title <!-- ID: 10000010 -->",
			uid:      "10000010", level: 1, content: "BOM Title",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			of := mustParseMarkdownString(t, tt.markdown)
			header := findHeaderByUID(t, of, tt.uid)
			assertEqual(t, "header view", headerViewOf(header), headerView{
				Level:    tt.level,
				Status:   RenderStatus(orgmcp.None),
				Content:  tt.content,
				Progress: tt.progress,
				Tags:     tt.tags,
			})
		})
	}
}

func TestProgressAndTagsRejectMalformedTokens(t *testing.T) {
	for _, token := range []string{"[1/2/3]", "[/]", "[:/2]", "[1/]", "[999999999999999999999999/2]"} {
		if progress, ok := ProgressFromString(token).Split(); ok {
			t.Errorf("ProgressFromString(%q) = %d/%d, want None", token, progress.Complete, progress.Total)
		}
	}
	tags := TagListFromString(":a:b:")
	assertEqual(t, "tags string", fmt.Sprint(tags.UnwrapOrDefault()), "[a b]")
	for _, token := range []string{":", "::", ":a::b:", ":a:", ": a:"} {
		want := token == ":a:"
		_, ok := TagListFromString(token).Split()
		if ok != want {
			t.Errorf("TagListFromString(%q) ok = %v, want %v", token, ok, want)
		}
	}
}
