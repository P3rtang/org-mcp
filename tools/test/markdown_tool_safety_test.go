package test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/table"
	types "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/tools"
)

func TestMarkdownReadOnlyToolsPreserveFileBytes(t *testing.T) {
	source := "# Task <!-- ID: 12345678 -->\n\n" +
		"| Name | Expr |\n| :--- | ---: |\n| banana | `x|y` |\n\n" +
		"Body.\n"
	dir := writeOrgTree(t, map[string]string{"tasks.md": source})
	path := filepath.Join(dir, "tasks.md")

	if _, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
		Path:  path,
		Items: []tools.ViewItem{{Uid: "12345678"}},
	}, mcp.FuncOptions{}); err != nil {
		t.Fatalf("query_items: %v", err)
	}
	if _, err := tools.StatusTool.Callback(context.Background(), tools.StatusInputSchema{Path: path}, mcp.FuncOptions{}); err != nil {
		t.Fatalf("status_overview: %v", err)
	}

	of, err := mcp.LoadOrgFile(context.Background(), path)
	if err != nil {
		t.Fatalf("LoadOrgFile: %v", err)
	}
	var tableUID string
	for _, item := range of.ChildrenRec(-1) {
		if tbl, ok := item.(*table.Table); ok {
			tableUID = tbl.Uid().String()
			break
		}
	}
	if tableUID == "" {
		t.Fatal("table uid not found")
	}
	if _, err := tools.QueryTableTool.Callback(context.Background(), tools.QueryTableInput{
		Path: path,
		Queries: []mcp.GenericOneOf[*tools.QueryTableUnion, tools.TableApplicableTool]{
			{Value: tools.NewQueryTableUnion(tools.QueryTableSimple{
				Uid:    types.NewUid(tableUID),
				Method: "simple",
				Range:  table.NewTableRangeAll(),
			})},
		},
	}, mcp.FuncOptions{}); err != nil {
		t.Fatalf("query_table: %v", err)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != source {
		t.Errorf("read-only tools modified markdown file:\n got:\n%s\nwant:\n%s", content, source)
	}
}

func TestUnsupportedExtensionIsRejectedWithoutTruncation(t *testing.T) {
	dir := writeOrgTree(t, map[string]string{"notes.txt": "# Heading\n\n- item\n"})
	path := filepath.Join(dir, "notes.txt")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
		Path:  path,
		Items: []tools.ViewItem{todoItem()},
	}, mcp.FuncOptions{}); err == nil {
		t.Fatal("expected unsupported extension error")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(original) {
		t.Errorf("unsupported file was modified:\n got:\n%s\nwant:\n%s", after, original)
	}
}

func TestToolCreatedMarkdownContentStaysLiteralOnReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "literal.md")
	source := "# Root <!-- ID: 12345678 -->\n"
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := tools.TextTool.Callback(context.Background(), tools.TextInputSchema{
		Path: path,
		Texts: []mcp.OneOf[*tools.TextInputUnion]{
			mcp.NewOneOf(tools.NewTextInputUnion(tools.TextInputAdd{
				Parent:  "12345678",
				Content: "# Not a heading\n- not a bullet\n| A | B |\n```go\n<!-- ID: 99999999 -->",
			})),
		},
	}, mcp.FuncOptions{}); err != nil {
		t.Fatalf("manage_text add: %v", err)
	}
	if _, err := tools.BulletTool.Callback(context.Background(), tools.BulletInput{
		Path: path,
		Bullets: []mcp.OneOf[*tools.BulletInputUnion]{
			bulletAdd(t, "12345678", "[x] looks checked"),
		},
	}, mcp.FuncOptions{}); err != nil {
		t.Fatalf("manage_bullet add: %v", err)
	}
	if _, err := tools.HeaderTool.Callback(context.Background(), tools.HeaderInput{
		Path: path,
		Headers: []mcp.OneOf[*tools.HeaderInputUnion]{
			mcp.NewOneOf(tools.NewHeaderInputUnion(tools.HeaderInputAdd{
				Parent:  "12345678",
				Content: "Ends :tag:",
			})),
		},
	}, mcp.FuncOptions{}); err != nil {
		t.Fatalf("manage_header add: %v", err)
	}

	of, err := mcp.LoadOrgFile(context.Background(), path)
	if err != nil {
		t.Fatalf("reload literal markdown: %v", err)
	}
	root := findHeader(t, of, "12345678")
	wantTexts := []string{"# Not a heading", "- not a bullet", "| A | B |", "```go", "<!-- ID: 99999999 -->"}
	gotTexts := []string{}
	for _, child := range root.Children() {
		if text, ok := child.(*orgmcp.PlainText); ok {
			gotTexts = append(gotTexts, strings.TrimSpace(text.Preview(200)))
		}
	}
	if strings.Join(gotTexts, "\n") != strings.Join(wantTexts, "\n") {
		t.Errorf("tool text content changed on reload:\n got: %#v\nwant: %#v", gotTexts, wantTexts)
	}
	var bullet *orgmcp.Bullet
	var added *orgmcp.Header
	for _, item := range of.ChildrenRec(-1) {
		switch value := item.(type) {
		case *orgmcp.Bullet:
			bullet = value
		case *orgmcp.Header:
			if strings.Contains(value.Preview(100), "Ends ") {
				added = value
			}
		}
	}
	if bullet == nil || bullet.HasCheckbox() || strings.TrimSpace(bullet.Preview(100)) != "[x] looks checked" {
		t.Errorf("bullet content/checkbox changed on reload: %+v", bullet)
	}
	if added == nil || strings.TrimSpace(added.Preview(100)) != "Ends :tag:" {
		t.Errorf("header content changed on reload: %+v", added)
	}
	if added != nil && added.Tags.IsSome() {
		t.Errorf("literal header tag token became metadata: %+v", added.Tags)
	}
}

func bulletAdd(t *testing.T, parent, content string) mcp.OneOf[*tools.BulletInputUnion] {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"method":  "add",
		"parent":  parent,
		"content": content,
	})
	if err != nil {
		t.Fatal(err)
	}
	union := &tools.BulletInputUnion{}
	if err := union.FromJSON(data); err != nil {
		t.Fatal(err)
	}
	return mcp.NewOneOf(union)
}

func findHeader(t *testing.T, of *orgmcp.OrgFile, uid string) *orgmcp.Header {
	t.Helper()
	item, ok := of.GetUid(types.NewUid(uid)).Split()
	if !ok {
		t.Fatalf("header %s not found", uid)
	}
	header, ok := item.(*orgmcp.Header)
	if !ok {
		t.Fatalf("%s is %T, want header", uid, item)
	}
	return header
}

func TestManageHeaderDeepChildRoundTripsInMarkdown(t *testing.T) {
	path := filepath.Join(t.TempDir(), "deep.md")
	source := "###### Deep six <!-- ID: deep6666 -->\n"
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := tools.HeaderTool.Callback(context.Background(), tools.HeaderInput{
		Path: path,
		Headers: []mcp.OneOf[*tools.HeaderInputUnion]{
			mcp.NewOneOf(tools.NewHeaderInputUnion(tools.HeaderInputAdd{
				Method:  "add",
				Parent:  "deep6666",
				Content: "Child of six",
			})),
		},
	}, mcp.FuncOptions{}); err != nil {
		t.Fatalf("manage_header add: %v", err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "####### Child of six") {
		t.Errorf("deep child heading not rendered:\n%s", content)
	}
	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), path, strings.NewReader(string(content))).Split()
	if err != nil {
		t.Fatalf("reparse deep markdown: %v\n%s", err, content)
	}
	var parent, child *orgmcp.Header
	for _, item := range of.ChildrenRec(-1) {
		if header, ok := item.(*orgmcp.Header); ok {
			switch header.Preview(100) {
			case "Deep six":
				parent = header
			case "Child of six":
				child = header
			}
		}
	}
	if parent == nil || child == nil {
		t.Fatalf("deep header pair not found:\n%s", content)
	}
	if parent.Uid().String() != "deep6666" {
		t.Errorf("parent uid = %q, want deep6666", parent.Uid())
	}
	if child.Level() != 7 || child.ParentUid().String() != "deep6666" {
		t.Errorf("child level/parent = %d/%s, want 7/deep6666", child.Level(), child.ParentUid())
	}
}
