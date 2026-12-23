package test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/tools"
	"github.com/p3rtang/org-mcp/utils/option"
)

// coldCase is the interface the cold-test regression cases run
// against: each case builds its own fixture and asserts on the
// tool response / resulting file. Cases are data (the array in
// TestColdFixes), not sequential code inside the test body.
type coldCase interface {
	caseName() string
	run(t *testing.T)
}

func runColdCases(t *testing.T, cases []coldCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.caseName(), func(t *testing.T) { tc.run(t) })
	}
}

func unmarshalInput[T any](t *testing.T, v map[string]any) T {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var input T
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	return input
}

type coldQueryCase struct {
	name            string
	files           map[string]string
	mainFile        string
	input           func(path string) tools.ViewInput
	wantContains    []string
	wantNotContains []string
	wantErr         string
}

func (c coldQueryCase) caseName() string { return c.name }
func (c coldQueryCase) run(t *testing.T) {
	dir := writeOrgTree(t, c.files)
	path := filepath.Join(dir, c.mainFile)
	resp, err := tools.ViewTool.Callback(context.Background(), c.input(path), mcp.FuncOptions{})
	if c.wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), c.wantErr) {
			t.Fatalf("expected error containing %q, got resp=%q err=%v", c.wantErr, joinResp(resp), err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	out := joinResp(resp)
	for _, want := range c.wantContains {
		if !strings.Contains(out, want) {
			t.Errorf("expected output to contain %q, got:\n%s", want, out)
		}
	}
	for _, unwanted := range c.wantNotContains {
		if strings.Contains(out, unwanted) {
			t.Errorf("expected output NOT to contain %q, got:\n%s", unwanted, out)
		}
	}
}

type coldMutationCase struct {
	name            string
	fixture         string
	call            func(path string) ([]any, error)
	wantContains    []string
	wantNotContains []string
	fileContains    []string
	fileNotContains []string
}

func (c coldMutationCase) caseName() string { return c.name }
func (c coldMutationCase) run(t *testing.T) {
	dir := writeOrgTree(t, map[string]string{"tasks.org": c.fixture})
	path := filepath.Join(dir, "tasks.org")
	resp, err := c.call(path)
	if err != nil {
		t.Fatal(err)
	}
	out := joinResp(resp)
	for _, want := range c.wantContains {
		if !strings.Contains(out, want) {
			t.Errorf("expected response to contain %q, got:\n%s", want, out)
		}
	}
	content, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	for _, want := range c.fileContains {
		if !strings.Contains(string(content), want) {
			t.Errorf("expected file to contain %q, got:\n%s", want, content)
		}
	}
	for _, unwanted := range c.fileNotContains {
		if strings.Contains(string(content), unwanted) {
			t.Errorf("expected file NOT to contain %q, got:\n%s", unwanted, content)
		}
	}
}

const coldFixture = "* TODO Alpha :work:project:\n  :PROPERTIES:\n  :ID: 111\n  :END:\n  - [ ] first bullet\n  body text\n* Beta\n  :PROPERTIES:\n  :ID: 222\n  :END:\n"

func TestColdFixes(t *testing.T) {
	day := "2026-01-15"
	zero := 0

	cases := []coldCase{
		coldQueryCase{
			name:     "explicit PROJECT column accepted and TAGS single-quoted",
			files:    map[string]string{"tasks.org": coldFixture},
			mainFile: "tasks.org",
			input: func(path string) tools.ViewInput {
				return tools.ViewInput{
					Path:    path,
					Items:   []tools.ViewItem{{Uid: "111", Depth: option.Some(0)}},
					Columns: tools.ColumnList{&orgmcp.ColUidValue, &orgmcp.ColTagsValue, &orgmcp.ColProjectValue},
				}
			},
			wantContains:    []string{`"work,project"`},
			wantNotContains: []string{`""work`},
		},
		coldQueryCase{
			name:     "range 0 matches exactly that day",
			files:    map[string]string{"d.org": "* TODO Dated\n  SCHEDULED: <2026-01-15 Thu>\n  :PROPERTIES:\n  :ID: 333\n  :END:\n"},
			mainFile: "d.org",
			input: func(path string) tools.ViewInput {
				return tools.ViewInput{
					Path:    path,
					Items:   []tools.ViewItem{{Date: option.Some(tools.DateFilter{Match: "SCHEDULED", Date: option.Some(day), Range: option.Some(zero)}), Depth: option.Some(0)}},
					Columns: tools.ColumnList{&orgmcp.ColUidValue},
				}
			},
			wantContains: []string{"333"},
		},
		coldQueryCase{
			name:     "bogus date match keyword errors via catalogue",
			files:    map[string]string{"d.org": "* TODO Dated\n  SCHEDULED: <2026-01-15 Thu>\n  :PROPERTIES:\n  :ID: 333\n  :END:\n"},
			mainFile: "d.org",
			input: func(path string) tools.ViewInput {
				return tools.ViewInput{
					Path:  path,
					Items: []tools.ViewItem{{Date: option.Some(tools.DateFilter{Match: "BOGUS", Date: option.Some(day)}), Depth: option.Some(0)}},
				}
			},
			wantErr: fmt.Sprintf(INVALID_SCHEDULE_KEYWORD, "BOGUS"),
		},
		coldQueryCase{
			name:     "flush-left bullet lines are parsed as bullets",
			files:    map[string]string{"f.org": "* TODO H\n  :PROPERTIES:\n  :ID: 444\n  :END:\n- [ ] flush task\n"},
			mainFile: "f.org",
			input: func(path string) tools.ViewInput {
				return tools.ViewInput{
					Path:    path,
					Items:   []tools.ViewItem{{Content: "flush task", Depth: option.Some(2)}},
					Columns: tools.ColumnList{&orgmcp.ColUidValue, &orgmcp.ColTypeValue},
				}
			},
			wantContains: []string{"bullet"},
		},
		coldMutationCase{
			name:    "invalid checkbox does not insert",
			fixture: coldFixture,
			call: func(path string) ([]any, error) {
				input := unmarshalInput[tools.BulletInput](t, map[string]any{
					"path":    path,
					"bullets": []any{map[string]any{"method": "add", "parent": "111", "content": "maybeone", "checkbox": "Maybe"}},
				})
				return tools.BulletTool.Callback(context.Background(), input, mcp.FuncOptions{})
			},
			wantContains:    []string{fmt.Sprintf(INVALID_CHECKBOX, "Maybe")},
			fileNotContains: []string{"maybeone"},
		},
		coldMutationCase{
			name:    "header remove by bullet uid errors via catalogue and keeps bullet",
			fixture: coldFixture,
			call: func(path string) ([]any, error) {
				input := unmarshalInput[tools.HeaderInput](t, map[string]any{
					"path":    path,
					"headers": []any{map[string]any{"method": "remove", "uid": "111.b0"}},
				})
				return tools.HeaderTool.Callback(context.Background(), input, mcp.FuncOptions{})
			},
			wantContains: []string{fmt.Sprintf(ITEM_NOT_OF_TYPE, "111.b0", "header")},
			fileContains: []string{"first bullet"},
		},
		coldMutationCase{
			name:    "bogus header status rejected via catalogue",
			fixture: coldFixture,
			call: func(path string) ([]any, error) {
				input := unmarshalInput[tools.HeaderInput](t, map[string]any{
					"path":    path,
					"headers": []any{map[string]any{"method": "add", "parent": "111", "content": "BogusStatus", "status": "BOGUS"}},
				})
				return tools.HeaderTool.Callback(context.Background(), input, mcp.FuncOptions{})
			},
			wantContains:    []string{fmt.Sprintf(INVALID_HEADER_STATUS, "BOGUS")},
			fileNotContains: []string{"BogusStatus"},
		},
	}

	runColdCases(t, cases)
}
