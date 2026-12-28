package test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/internal/testutil"
	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

// toolCase is one data-only test case for an MCP manage/move tool. The
// harness owns the loop every tool suite shares: materialize the
// fixture in a temp tree, invoke the tool with raw ops JSON, read the
// file back, reparse it, and run the checks. Suites differ only in
// their invoke func (which tool/builder) and their expectations.
type toolCase struct {
	caseName string

	// fixtureName is the base name (no extension) of a fixture pair
	// under the harness fixtureDir; the case runs once per format.
	// fixtureContent is inline fixture text (takes precedence) written
	// to fixtureFile (default "tasks.org") and run once.
	fixtureName    string
	fixtureContent string
	fixtureFile    string
	formats        []string // default {".org", ".md"} for named fixtures

	ops string // raw JSON array of ops

	// invoke overrides the harness default invoker for this case
	// (e.g. a show_diff variant, or per-tool dispatch in batch suites
	// via the tool field).
	invoke func(t *testing.T, path, ops string) string
	tool   string // suite bookkeeping (batch dispatch); harness ignores it

	wantResp        []string
	wantOutline     string
	wantFile        []string
	wantFileNot     []string
	wantPresentUIDs []string // UIDs that must resolve after save + reparse

	// wantFileUnchanged asserts the rejected op left the fixture
	// byte-identical on disk (stronger than an unchanged outline:
	// no canonicalizing rewrite slipped through either).
	wantFileUnchanged bool
}

func (c toolCase) name() string { return c.caseName }

// toolHarness runs toolCases against one tool (or a dispatch table via
// per-case invoke/tool). fixtureDir holds named fixture pairs; empty
// when all cases use inline fixtureContent.
type toolHarness struct {
	fixtureDir string
	invoke     func(t *testing.T, path, ops string) string
}

func (h toolHarness) RunCases(t *testing.T, cases []toolCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			h.runCase(t, tc)
		})
	}
}

type toolCaseVariant struct {
	label   string
	file    string
	content string
}

func (h toolHarness) variants(tc toolCase) []toolCaseVariant {
	if tc.fixtureContent != "" {
		file := tc.fixtureFile
		if file == "" {
			file = "tasks.org"
		}
		return []toolCaseVariant{{label: file, file: file, content: tc.fixtureContent}}
	}

	formats := tc.formats
	if len(formats) == 0 {
		formats = []string{".org", ".md"}
	}
	variants := make([]toolCaseVariant, 0, len(formats))
	for _, ext := range formats {
		variants = append(variants, toolCaseVariant{
			label: ext,
			file:  "tasks" + ext,
			// content filled in runCase (file IO needs *testing.T)
		})
	}
	return variants
}

func (h toolHarness) runCase(t *testing.T, tc toolCase) {
	invoke := tc.invoke
	if invoke == nil {
		invoke = h.invoke
	}
	if invoke == nil {
		t.Fatal("toolCase has no invoke func (case or harness)")
	}

	for _, variant := range h.variants(tc) {
		variant := variant
		t.Run(variant.label, func(t *testing.T) {
			content := variant.content
			if tc.fixtureContent == "" {
				fixturePath := filepath.Join(h.fixtureDir, tc.fixtureName+variant.label)
				data, err := os.ReadFile(fixturePath)
				if err != nil {
					t.Fatalf("read fixture %s: %v", fixturePath, err)
				}
				content = string(data)
			}

			dir := writeOrgTree(t, map[string]string{variant.file: content})
			path := filepath.Join(dir, variant.file)

			resp := invoke(t, path, tc.ops)

			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			reparsed, parseErr := orgmcp.OrgFileFromReaderForPath(context.Background(), path, strings.NewReader(string(after))).Split()
			if parseErr != nil {
				t.Fatalf("reparse written file: %v", parseErr)
			}

			checks := []testutil.Check{}
			if tc.wantFileUnchanged && string(after) != content {
				t.Errorf("rejected op modified the file:\n--- before ---\n%s\n--- after ---\n%s", content, after)
			}
			if len(tc.wantResp) > 0 {
				checks = append(checks, testutil.Contains("response", resp, tc.wantResp))
			}
			if tc.wantOutline != "" {
				checks = append(checks, testutil.StringEqual(testutil.OutlineOf(reparsed), tc.wantOutline))
			}
			if len(tc.wantFile) > 0 {
				checks = append(checks, testutil.Contains("file", string(after), tc.wantFile))
			}
			if len(tc.wantFileNot) > 0 {
				checks = append(checks, testutil.NotContains("file", string(after), tc.wantFileNot))
			}
			if len(tc.wantPresentUIDs) > 0 {
				uids := tc.wantPresentUIDs
				checks = append(checks, testutil.Custom(func(t *testing.T) {
					for _, uid := range uids {
						if _, ok := reparsed.GetUid(NewUid(uid)).Split(); !ok {
							t.Errorf("UID %s does not resolve after save + reparse", uid)
						}
					}
				}))
			}
			testutil.CheckAll(t, checks...)
		})
	}
}
