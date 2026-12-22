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
	"github.com/p3rtang/org-mcp/tools"
)

// mutationFixture copies the on-disk fixture (mutation_errors.org,
// next to this test) into a fresh temp dir per subtest, since the
// mutation tools rewrite the files they touch.
func mutationFixture(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile("mutation_errors.org")
	if err != nil {
		t.Fatal(err)
	}
	return writeOrgTree(t, map[string]string{"tasks.org": string(content)}) + string(filepath.Separator) + "tasks.org"
}

func bulletUIDOf(t *testing.T, path string) string {
	t.Helper()
	resp, err := tools.ViewTool.Callback(context.Background(), tools.ViewInput{
		Path:    path,
		Items:   []tools.ViewItem{{Uid: "11111111"}},
		Columns: tools.ColumnList{&orgmcp.ColUidValue, &orgmcp.ColTypeValue},
	}, mcp.FuncOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(joinResp(resp)), "\n")[1:] {
		uid, typ, found := strings.Cut(line, ",")
		if found && strings.Contains(typ, "Bullet") {
			return uid
		}
	}
	t.Fatalf("no bullet found under parent in %q", joinResp(resp))
	return ""
}

// Per-op failures must come back as readable strings (a raw error value
// marshals to {} over JSON), and adds that the parent cannot accept
// must error instead of reporting a phantom success.
func TestMutationErrorsAreReadableAndHonest(t *testing.T) {
	ctx := context.Background()
	opts := mcp.FuncOptions{}

	t.Run("bullet under a table errors", func(t *testing.T) {
		path := mutationFixture(t)
		var input tools.BulletInput
		raw, _ := json.Marshal(map[string]any{
			"path":    path,
			"bullets": []any{map[string]any{"method": "add", "parent": "11111111.my_table", "content": "nope"}},
		})
		if err := json.Unmarshal(raw, &input); err != nil {
			t.Fatal(err)
		}
		resp, err := tools.BulletTool.Callback(ctx, input, opts)
		if err != nil {
			t.Fatal(err)
		}
		out := joinResp(resp)
		if !strings.Contains(out, "cannot contain bullets") {
			t.Errorf("expected cannot-contain-bullets error, got:\n%s", out)
		}
		after, _ := os.ReadFile(path)
		if strings.Contains(string(after), "nope") {
			t.Errorf("phantom bullet was persisted:\n%s", after)
		}
	})

	t.Run("codeblock with duplicate name errors", func(t *testing.T) {
		path := mutationFixture(t)
		var input tools.ManageCodeBlockInput
		raw, _ := json.Marshal(map[string]any{
			"path":  path,
			"items": []any{map[string]any{"method": "add", "parent": "11111111", "name": "existing", "content": "dup"}},
		})
		if err := json.Unmarshal(raw, &input); err != nil {
			t.Fatal(err)
		}
		resp, err := tools.ManageCodeBlockTool.Callback(ctx, input, opts)
		if err != nil {
			t.Fatal(err)
		}
		out := joinResp(resp)
		if !strings.Contains(out, "already contains a child with UID") {
			t.Errorf("expected duplicate-uid error, got:\n%s", out)
		}
		after, _ := os.ReadFile(path)
		if strings.Contains(string(after), "dup") {
			t.Errorf("phantom codeblock was persisted:\n%s", after)
		}
	})

	t.Run("header under a bullet errors", func(t *testing.T) {
		path := mutationFixture(t)
		bullet := bulletUIDOf(t, path)
		var input tools.HeaderInput
		raw, _ := json.Marshal(map[string]any{
			"path":    path,
			"headers": []any{map[string]any{"method": "add", "parent": bullet, "content": "Nope"}},
		})
		if err := json.Unmarshal(raw, &input); err != nil {
			t.Fatal(err)
		}
		resp, err := tools.HeaderTool.Callback(ctx, input, opts)
		if err != nil {
			t.Fatal(err)
		}
		out := joinResp(resp)
		if !strings.Contains(out, "only bullets and plain text can be added as children to a bullet") {
			t.Errorf("expected bullet-children error, got:\n%s", out)
		}
		after, _ := os.ReadFile(path)
		if strings.Contains(string(after), "Nope") {
			t.Errorf("phantom header was persisted:\n%s", after)
		}
	})
}
