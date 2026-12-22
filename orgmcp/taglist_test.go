package orgmcp_test

import (
	"context"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

// Tags inherit down the tree (org-mode default), but the inherited
// union must not repeat tags: a child carrying :bug: under a parent
// carrying :bug:frontend: has bug,frontend — not bug,frontend,bug.
func TestHeaderTagListDedupesInheritedTags(t *testing.T) {
	src := "* TODO Parent :bug:frontend:\n" +
		"  :PROPERTIES:\n  :ID: 11111111\n  :END:\n" +
		"** TODO Child :bug:auth:\n" +
		"   :PROPERTIES:\n   :ID: 22222222\n   :END:\n" +
		"   - a bullet\n"

	of, err := orgmcp.OrgFileFromReader(context.Background(), strings.NewReader(src)).Split()
	if err != nil {
		t.Fatal(err)
	}

	cases := map[string]string{
		"11111111":    "bug,frontend",
		"22222222":    "bug,frontend,auth",
		"22222222.b0": "bug,frontend,auth",
	}
	for uid, want := range cases {
		item, ok := of.GetUid(NewUid(uid)).Split()
		if !ok {
			t.Fatalf("uid %s not found", uid)
		}
		if got := strings.Join(item.TagList(), ","); got != want {
			t.Errorf("uid %s: TagList = %q, want %q", uid, got, want)
		}
	}
}
