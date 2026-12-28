package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/p3rtang/org-mcp/internal/testutil"
)

// itemLookupSubject is the interface under test: resolving one UID in
// one file (the `org-mcp item` core behind the CLI).
type itemLookupSubject interface {
	lookup(t *testing.T, path, uid string) (itemInfo, error)
}

type liveItemLookup struct{}

func (liveItemLookup) lookup(t *testing.T, path, uid string) (itemInfo, error) {
	t.Helper()
	return lookupItem(context.Background(), path, uid)
}

type itemLookupCase struct {
	caseName string
	fixture  string
	uid      string
	want     itemInfo
	wantErr  string
}

func (c itemLookupCase) Name() string { return c.caseName }

func (c itemLookupCase) Run(t *testing.T) {
	subject := itemLookupSubject(liveItemLookup{})
	path := filepath.Join("test_fixtures", "move", c.fixture)
	got, err := subject.lookup(t, path, c.uid)

	checks := []testutil.Check{}
	if c.wantErr != "" {
		checks = append(checks, testutil.ErrExact(err, c.wantErr))
	} else {
		checks = append(checks, testutil.NoErr(err))
		want := c.want
		want.Path = path
		checks = append(checks, testutil.Custom(func(t *testing.T) {
			if got != want {
				t.Errorf("lookupItem = %+v, want %+v", got, want)
			}
		}))
	}
	testutil.CheckAll(t, checks...)
}

func TestItemLookup(t *testing.T) {
	cases := []itemLookupCase{
		{
			caseName: "org header by stable ID",
			fixture:  "bullets.org",
			uid:      "aaaa1111",
			want: itemInfo{
				UID: "aaaa1111", Type: "header", Preview: "Alpha",
				Level: 1, Line: 1, ParentUID: "0",
			},
		},
		{
			caseName: "org bullet by positional UID",
			fixture:  "bullets.org",
			uid:      "aaaa1111.b1",
			want: itemInfo{
				UID: "aaaa1111.b1", Type: "bullet", Preview: "two",
				Level: 1, Line: 6, ParentUID: "aaaa1111",
			},
		},
		{
			caseName: "markdown header by ID comment",
			fixture:  "bullets.md",
			uid:      "bbbb2222",
			want: itemInfo{
				UID: "bbbb2222", Type: "header", Preview: "Beta",
				Level: 1, Line: 5, ParentUID: "0",
			},
		},
		{
			caseName: "unknown UID errors with path",
			fixture:  "bullets.org",
			uid:      "zzzz9999",
			wantErr:  "ERROR | org-mcp item: UID `zzzz9999` not found in " + filepath.Join("test_fixtures", "move", "bullets.org"),
		},
	}

	testutil.RunCases(t, cases)
}
