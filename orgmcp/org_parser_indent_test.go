package orgmcp_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/internal/testutil"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/table"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

// TestOrgParserRelativeIndent pins the org front-end's indentation
// contract (battle-test refinements 14284325): nesting is RELATIVE
// (org-mode semantics), so flush-left lists nest exactly like the
// canonical formatter output (header children at level+1 spaces).
// The old directional counter anchored at indent 0 == "unset",
// flattening the first nesting step of flush-left lists, and its
// single-step dedent mis-parented multi-level dedents.
func TestOrgParserRelativeIndent(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "flush-left sub-bullet nests (relative indent)",
			content: "* BH\n- aa\n  - bb\n- cc\n",
			want: `header BH lvl=1
  bullet aa
    bullet bb
  bullet cc
`,
		},
		{
			name:    "flush-left sub-bullet nests under a level-2 header",
			content: "** BH\n- aa\n  - bb\n- cc\n",
			want: `header BH lvl=2
  bullet aa
    bullet bb
  bullet cc
`,
		},
		{
			name:    "canonical indent nests identically",
			content: "* BH\n  - aa\n    - bb\n  - cc\n",
			want: `header BH lvl=1
  bullet aa
    bullet bb
  bullet cc
`,
		},
		{
			name:    "multi-level dedent returns to the header",
			content: "* BH\n- a\n  - b\n    - c\n      - d\n- e\n",
			want: `header BH lvl=1
  bullet a
    bullet b
      bullet c
        bullet d
  bullet e
`,
		},
		{
			name:    "partial dedent nests under the surviving ancestor",
			content: "* BH\n- aa\n    - bb\n  - cc\n",
			want: `header BH lvl=1
  bullet aa
    bullet bb
    bullet cc
`,
		},
		{
			name:    "continuation text belongs to its bullet",
			content: "* BH\n- item\n  continuation\n- second\n",
			want: `header BH lvl=1
  bullet item
    text continuation
  bullet second
`,
		},
		{
			name:    "deep continuation text belongs to its bullet",
			content: "* BH\n- item\n    continuation4\n- second\n",
			want: `header BH lvl=1
  bullet item
    text continuation4
  bullet second
`,
		},
		{
			name:    "sibling sub-bullets share the parent bullet",
			content: "* BH\n- aa\n  - bb\n  - cc\n- dd\n",
			want: `header BH lvl=1
  bullet aa
    bullet bb
    bullet cc
  bullet dd
`,
		},
		{
			// Leaves are never parents: an indented bullet after a
			// flush-left paragraph is a header-level list item, not a
			// child of the paragraph text.
			name:    "indented bullet after flush-left text stays at header level",
			content: "* BH\n  Indented paragraph stays.\nFlush-left paragraph here.\n  - a bullet\n",
			want: `header BH lvl=1
  text Indented paragraph stays.
  text Flush-left paragraph here.
  bullet a bullet
`,
		},
		{
			name:    "first body line indented, then flush-left sibling",
			content: "* BH\n  - aa\n- bb\n",
			want: `header BH lvl=1
  bullet aa
  bullet bb
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.org", strings.NewReader(tc.content)).Split()
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			testutil.CheckAll(t, testutil.StringEqual(testutil.OutlineOf(of), tc.want))
		})
	}
}

// TestPositionalUIDStableAcrossRender pins the root/header append
// contract (battle-test refinements 14284325): positional indexes
// follow render order (body before headers; headers consume no
// positional index), so a bullet appended under the root or under a
// header with subheaders keeps the same UID after the file is
// rendered and reparsed. Root content renders as preamble — org
// syntax has no root-level content after a header — but its UID
// must resolve identically on both sides of the round trip.
func TestPositionalUIDStableAcrossRender(t *testing.T) {
	// Created bullets take their marker from the env config (default
	// `*`, which reparses as a header); dash matches the fixtures.
	t.Setenv("ORG_MCP_PLAIN_BULLET_MARKER", "dash")

	cases := []struct {
		name    string
		content string
		parent  func(of *orgmcp.OrgFile) Render
	}{
		{
			name:    "bullet appended under the root",
			content: "* Alpha\n- one\n* Beta\n- two\n",
			parent:  func(of *orgmcp.OrgFile) Render { return of },
		},
		{
			name:    "bullet appended under a header with a subheader",
			content: "* Alpha\n- one\n** Sub\n- sub\n",
			parent: func(of *orgmcp.OrgFile) Render {
				return of.Children()[0]
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.org", strings.NewReader(tc.content)).Split()
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			bullet := orgmcp.NewBullet(tc.parent(of), orgmcp.NoCheck)
			bullet.SetContent("rootbit")
			wantUID := bullet.Uid()

			var builder strings.Builder
			of.Render(&builder, -1)
			reparsed, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.org", strings.NewReader(builder.String())).Split()
			if err != nil {
				t.Fatalf("reparse: %v", err)
			}
			found, ok := reparsed.GetUid(wantUID).Split()
			if !ok {
				t.Fatalf("UID %s does not resolve after render+reparse; rendered:\n%s", wantUID, builder.String())
			}
			if got := found.Preview(60); got != "rootbit" {
				t.Errorf("UID %s resolves to %q after reparse, want %q", wantUID, got, "rootbit")
			}
		})
	}
}

// TestMarkdownRaggedTableKeepsExtraCells pins the md-parser side of
// the ragged-table contract: over-wide rows keep their extra cells
// (no silent truncation to header width); short rows still pad.
func TestMarkdownRaggedTableKeepsExtraCells(t *testing.T) {
	content := "# H\n\n| A | B |\n|---|---|\n| only |\n| 1 | 2 | EXTRA |\n"
	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.md", strings.NewReader(content)).Split()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var tbl *table.Table
	for _, item := range of.ChildrenRec(-1) {
		if t, ok := item.(*table.Table); ok {
			tbl = t
			break
		}
	}
	if tbl == nil {
		t.Fatal("no table parsed")
	}
	rows := tbl.ContentRows(true)
	want := [][]string{{"A", "B"}, {"only", ""}, {"1", "2", "EXTRA"}}
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d", len(rows), len(want))
	}
	for i, w := range want {
		if got := rows[i].Items(); !slices.Equal(got, w) {
			t.Errorf("row %d = %v, want %v", i, got, w)
		}
	}
}

// TestStatusColumnReflectsDerivedStatus pins the progress-cookie
// semantics decision: the cookie is 100% derived from checkbox
// children and the DONE/PROG status flip that follows is correct
// behavior — but the STATUS column must reflect the derived status
// instead of lagging one recompute behind CONTENT (columns evaluate
// in order; STATUS previously read the stored word before
// CheckProgress ran).
func TestStatusColumnReflectsDerivedStatus(t *testing.T) {
	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.md", strings.NewReader("# TODO Foo [1/2] :tag:\n\nbody foo\n")).Split()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	header := of.Children()[0]
	cols := []*orgmcp.Column{&orgmcp.ColStatusValue, &orgmcp.ColProgressValue, &orgmcp.ColContentValue}
	out := orgmcp.PrintCsv(orgmcp.RowsOf([]Render{header}), cols)
	if !strings.Contains(out, "\nDONE,") {
		t.Errorf("STATUS column does not reflect derived DONE:\n%s", out)
	}
	if strings.Contains(out, "TODO") {
		t.Errorf("response still carries the stale TODO word:\n%s", out)
	}
	if !strings.Contains(out, "DONE Foo [0/0]") {
		t.Errorf("derived cookie/status missing from CONTENT:\n%s", out)
	}
}

// TestWartsSweep pins the battle-test wart fixes: no empty #+TYPE:
// line on untyped org tables, lowercase :id: recognized and rendered
// back as canonical :ID:, and the progress cookie refreshed from
// checkbox children at render time (never stale on save).
func TestWartsSweep(t *testing.T) {
	t.Run("untyped org table omits the TYPE line", func(t *testing.T) {
		of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.org", strings.NewReader("* H\n| A | B |\n|---+---|\n| 1 | 2 |\n")).Split()
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		var builder strings.Builder
		of.Render(&builder, -1)
		if strings.Contains(builder.String(), "#+TYPE:") {
			t.Errorf("empty #+TYPE: line rendered for untyped table:\n%s", builder.String())
		}
		if !strings.Contains(builder.String(), "#+NAME:") {
			t.Errorf("table NAME binding lost:\n%s", builder.String())
		}
	})

	t.Run("lowercase :id: is the header ID and renders canonical", func(t *testing.T) {
		of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.org", strings.NewReader("* H\n:PROPERTIES:\n:id: abc123\n:END:\n- x\n")).Split()
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		header := of.Children()[0]
		if uid := header.Uid().String(); uid != "abc123" {
			t.Fatalf("header UID = %q, want abc123 (lowercase :id: not recognized)", uid)
		}
		var builder strings.Builder
		of.Render(&builder, -1)
		if !strings.Contains(builder.String(), ":ID: abc123") || strings.Contains(builder.String(), ":id:") {
			t.Errorf("rendered drawer not canonical :ID::\n%s", builder.String())
		}
	})

	t.Run("render refreshes the cookie from checkbox children", func(t *testing.T) {
		of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.org", strings.NewReader("* H [0/2]\n- [x] a\n- [ ] b\n")).Split()
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		var builder strings.Builder
		of.Render(&builder, -1)
		if !strings.Contains(builder.String(), "* H [1/2]") {
			t.Errorf("stale cookie rendered, want [1/2]:\n%s", builder.String())
		}
	})

	t.Run("render flips status when children complete the cookie", func(t *testing.T) {
		of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.org", strings.NewReader("* TODO H [1/2]\n- [x] a\n- [x] b\n")).Split()
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		var builder strings.Builder
		of.Render(&builder, -1)
		if !strings.Contains(builder.String(), "* DONE H [2/2]") {
			t.Errorf("derived DONE [2/2] not rendered:\n%s", builder.String())
		}
	})
}

// TestDividerAndSetextParsing pins the thematic-break/setext split:
// blank-separated --- is a Divider item; a text line directly
// underlined by ===/--- becomes a Header carrying the Setext
// property (level encodes === vs ---); org ----- is a Divider.
// Both forms must round-trip: md HR grafted to org renders ----- and
// reparses as a divider (previously text -> bullet corruption).
func TestDividerAndSetextParsing(t *testing.T) {
	t.Run("md HR is a divider, setext underline is a header", func(t *testing.T) {
		content := "# H\n\npara one\n\n---\n\npara two\n\nSetext Two\n---\n\nunder two\n"
		of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.md", strings.NewReader(content)).Split()
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		want := `header H lvl=1
  text para one
  divider -----
  text para two
  header Setext Two lvl=2
    text under two
`
		testutil.CheckAll(t, testutil.StringEqual(testutil.OutlineOf(of), want))
	})

	t.Run("md setext renders back as setext, org render drops the underline", func(t *testing.T) {
		of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.md", strings.NewReader("Title One\n===\n\nbody\n")).Split()
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		header, ok := of.Children()[0].(*orgmcp.Header)
		if !ok || !header.Setext || header.Level() != 1 {
			t.Fatalf("expected level-1 setext header, got %+v", of.Children()[0])
		}
		var md strings.Builder
		of.Render(&md, -1)
		if !strings.Contains(md.String(), "Title One") || !strings.Contains(md.String(), "\n===\n") {
			t.Errorf("markdown render lost setext form:\n%s", md.String())
		}
		var org strings.Builder
		header.Render(&org, -1)
		if !strings.Contains(org.String(), "* Title One") || strings.Contains(org.String(), "===") {
			t.Errorf("org render should be a plain starred header:\n%s", org.String())
		}
	})

	t.Run("org ----- is a divider", func(t *testing.T) {
		of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.org", strings.NewReader("* H\n- a\n-----\n- b\n")).Split()
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		want := `header H lvl=1
  bullet a
  divider -----
  bullet b
`
		testutil.CheckAll(t, testutil.StringEqual(testutil.OutlineOf(of), want))
	})
}

// TestRound2DividerSetextFixes pins the round-2 divider/setext fixes
// (23942026 b0/b1/b3): md divider rendering blank-separates from a
// preceding text line (else it reparses as a setext underline), a
// setext underline cannot steal a bullet's lazy-continuation line,
// and an indented --- under a bullet is a Divider child of the bullet.
func TestRound2DividerSetextFixes(t *testing.T) {
	t.Run("divider after text blank-separates and reparses as divider", func(t *testing.T) {
		content := "# H\n\npara text\n***\n\n- x\n"
		of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.md", strings.NewReader(content)).Split()
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		var builder strings.Builder
		of.Render(&builder, -1)
		if !strings.Contains(builder.String(), "para text\n\n---") {
			t.Fatalf("divider not blank-separated from text:\n%s", builder.String())
		}
		reparsed, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.md", strings.NewReader(builder.String())).Split()
		if err != nil {
			t.Fatalf("reparse: %v", err)
		}
		want := "header H lvl=1\n  text para text\n  divider -----\n  bullet x\n"
		testutil.CheckAll(t, testutil.StringEqual(testutil.OutlineOf(reparsed), want))
	})

	t.Run("setext underline does not steal a lazy continuation line", func(t *testing.T) {
		of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.md", strings.NewReader("- bullet para\nstill para\n---\n\n- next item\n")).Split()
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		want := "bullet bullet para\n  text still para\ndivider -----\nbullet next item\n"
		testutil.CheckAll(t, testutil.StringEqual(testutil.OutlineOf(of), want))
	})

	t.Run("indented divider under a bullet is a divider child", func(t *testing.T) {
		of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.md", strings.NewReader("# H\n\n- item\n\n  ---\n\n- next\n")).Split()
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		want := "header H lvl=1\n  bullet item\n    divider -----\n  bullet next\n"
		testutil.CheckAll(t, testutil.StringEqual(testutil.OutlineOf(of), want))
	})
}

// TestOrgFrontEndHonesty pins the round-2 org front-end fixes
// (23942026 b2/b5): tab indentation nests (tab == 2 spaces),
// lowercase #+ items are recognized, an unterminated #+BEGIN_SRC at
// EOF preserves its block, and multi-line planning entries
// (SCHEDULED + DEADLINE on separate lines) all parse.
func TestOrgFrontEndHonesty(t *testing.T) {
	parseOrg := func(t *testing.T, content string) *orgmcp.OrgFile {
		t.Helper()
		of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.org", strings.NewReader(content)).Split()
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		return of
	}

	t.Run("tab-indented bullets nest", func(t *testing.T) {
		of := parseOrg(t, "* H\n- ta\n\t- tb\n\t\t- tc\n\t- td\n- te\n")
		want := "header H lvl=1\n  bullet ta\n    bullet tb\n      bullet tc\n    bullet td\n  bullet te\n"
		testutil.CheckAll(t, testutil.StringEqual(testutil.OutlineOf(of), want))
	})

	t.Run("lowercase begin_src with name parses as codeblock", func(t *testing.T) {
		of := parseOrg(t, "* H\n#+name: mysrc\n#+begin_src go\nx\n#+end_src\n")
		var found bool
		for _, item := range of.ChildrenRec(-1) {
			if item.TypeName() == "codeblock" {
				found = true
				if uid := item.Uid().String(); !strings.HasSuffix(uid, ".mysrc") {
					t.Errorf("codeblock UID = %q, want suffix .mysrc (NAME dropped)", uid)
				}
			}
		}
		if !found {
			t.Fatalf("no codeblock parsed from lowercase #+begin_src; outline:\n%s", testutil.OutlineOf(of))
		}
	})

	t.Run("unterminated BEGIN_SRC at EOF preserves the block", func(t *testing.T) {
		of := parseOrg(t, "* H\n- cb\n#+BEGIN_SRC go\ncode-no-close")
		var builder strings.Builder
		of.Render(&builder, -1)
		if !strings.Contains(builder.String(), "code-no-close") {
			t.Errorf("unterminated block content lost:\n%s", builder.String())
		}
	})

	t.Run("separate SCHEDULED and DEADLINE lines both parse", func(t *testing.T) {
		of := parseOrg(t, "* H\nSCHEDULED: <2026-01-05 Mon>\nDEADLINE: <2026-01-10 Sat>\n- b\n")
		header, ok := of.Children()[0].(*orgmcp.Header)
		if !ok {
			t.Fatalf("first child is %T, want header", of.Children()[0])
		}
		schedule, ok := header.Schedule().Split()
		if !ok {
			t.Fatal("no schedule parsed")
		}
		if schedule.Values[orgmcp.Scheduled].T.IsZero() {
			t.Error("SCHEDULED value missing")
		}
		if schedule.Values[orgmcp.Deadline].T.IsZero() {
			t.Error("DEADLINE value missing (second planning line orphaned)")
		}
		// And the DEADLINE text line must not leak into the body.
		if strings.Contains(testutil.OutlineOf(of), "DEADLINE") {
			t.Errorf("DEADLINE leaked as body text:\n%s", testutil.OutlineOf(of))
		}
	})
}

// TestMdBulletChildTextRendersIndentedInOrg pins the lazy-continuation
// render fix: a Markdown bullet-child text (md lazy continuation,
// stored indent 0) rendered as org must derive its indent from the
// parent chain so it stays under the bullet on reparse, instead of
// rendering flush-left as header-level text.
func TestMdBulletChildTextRendersIndentedInOrg(t *testing.T) {
	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.md", strings.NewReader("- item b\noutro para\n")).Split()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(of.Children()) != 1 {
		t.Fatalf("expected one root bullet, got %d children", len(of.Children()))
	}
	var builder strings.Builder
	of.Children()[0].Render(&builder, -1)
	if want := "- item b\n  outro para\n"; builder.String() != want {
		t.Errorf("org render of md bullet subtree = %q, want %q", builder.String(), want)
	}
}

// TestRootBulletMarkerGuard pins the companion root-append defect:
// with the default star plain-bullet marker, a bullet created under
// the root renders `* text` at column 0 and reparses as a headline.
// Root parentage must demote the marker to Dash so created bullets
// round-trip as bullets.
func TestRootBulletMarkerGuard(t *testing.T) {
	t.Setenv("ORG_MCP_PLAIN_BULLET_MARKER", "star")

	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.org", strings.NewReader("* Alpha\n- one\n")).Split()
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	bullet := orgmcp.NewBullet(of, orgmcp.NoCheck)
	bullet.SetContent("rootbit")

	var builder strings.Builder
	of.Render(&builder, -1)
	if !strings.HasPrefix(builder.String(), "- rootbit\n") {
		t.Fatalf("root bullet did not render with dash marker:\n%s", builder.String())
	}
	reparsed, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.org", strings.NewReader(builder.String())).Split()
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	found, ok := reparsed.GetUid(bullet.Uid()).Split()
	if !ok || found.TypeName() != "bullet" {
		t.Fatalf("root bullet UID %s did not reparse as a bullet (ok=%v, item=%v)", bullet.Uid(), ok, found)
	}
}

// TestOrgParserUnterminatedFinalLine pins EOF handling: a file whose
// last line has no trailing newline must parse that line instead of
// dropping it (single-line inputs used to vanish entirely; multi-line
// inputs silently lost their last item).
func TestOrgParserUnterminatedFinalLine(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "last bullet without newline",
			content: "* BH\n- one\n- dangling",
			want: `header BH lvl=1
  bullet one
  bullet dangling
`,
		},
		{
			name:    "only a bullet, no newline",
			content: "- dangling",
			want: `bullet dangling
`,
		},
		{
			name:    "last header without newline",
			content: "* BH\n- one\n** Sub",
			want: `header BH lvl=1
  bullet one
  header Sub lvl=2
`,
		},
		{
			name:    "last text line without newline",
			content: "* BH\nsome text",
			want: `header BH lvl=1
  text some text
`,
		},
		{
			name:    "last table row without newline",
			content: "* BH\n| A | B |\n|---+---|\n| 1 | 2 |",
			want: `header BH lvl=1
  table | A | B |
`,
		},
		{
			name:    "only a header, no newline",
			content: "* BH",
			want: `header BH lvl=1
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), "x.org", strings.NewReader(tc.content)).Split()
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			testutil.CheckAll(t, testutil.StringEqual(testutil.OutlineOf(of), tc.want))
		})
	}
}
