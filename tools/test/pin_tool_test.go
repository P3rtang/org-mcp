package test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/internal/testutil"
	"github.com/p3rtang/org-mcp/mcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/tools"
)

// pinSubject is the interface under test: pin_item actions driven
// through the tool Callback with a temp pins file (ORG_MCP_PINS_FILE).
type pinSubject interface {
	act(t *testing.T, input tools.PinInputSchema) string
}

type livePin struct{}

func (livePin) act(t *testing.T, input tools.PinInputSchema) string {
	resp, err := tools.PinTool.Callback(context.Background(), input, mcp.FuncOptions{})
	return callBatch(t, resp, err)
}

type pinStep struct {
	uid   string
	unpin bool
	list  bool
	want  []string // substrings; {PATH} expands to the fixture abs path
}

type pinCase struct {
	caseName string
	fixture  string
	steps    []pinStep
	wantUIDs []string // UIDs expected in the pins file afterwards, for this fixture
}

func (c pinCase) Name() string { return c.caseName }

func (c pinCase) Run(t *testing.T) {
	subject := pinSubject(livePin{})

	fixtureAbs, err := filepath.Abs(filepath.Join("..", "..", "test_fixtures", "move", c.fixture))
	if err != nil {
		t.Fatal(err)
	}
	pinsFile := filepath.Join(t.TempDir(), "pins.json")
	t.Setenv("ORG_MCP_PINS_FILE", pinsFile)

	for i, step := range c.steps {
		resp := subject.act(t, tools.PinInputSchema{UID: step.uid, Path: fixtureAbs, Unpin: step.unpin, List: step.list})
		wants := make([]string, len(step.want))
		for j, want := range step.want {
			wants[j] = strings.ReplaceAll(want, "{PATH}", fixtureAbs)
		}
		testutil.CheckAll(t, testutil.Custom(func(t *testing.T) {
			testutil.ContainsAll(t, fmt.Sprintf("step %d response", i), resp, wants)
		}))
	}

	gotUIDs := []string{}
	if raw, readErr := os.ReadFile(pinsFile); readErr == nil {
		var decoded struct {
			Pins []tools.Pin `json:"pins"`
		}
		if jsonErr := json.Unmarshal(raw, &decoded); jsonErr != nil {
			t.Fatalf("pins file corrupt: %v", jsonErr)
		}
		for _, pin := range decoded.Pins {
			if pin.Path != fixtureAbs {
				t.Errorf("pin path = %q, want %q", pin.Path, fixtureAbs)
			}
			gotUIDs = append(gotUIDs, pin.UID)
		}
	} else if !os.IsNotExist(readErr) {
		t.Fatal(readErr)
	}
	sort.Strings(gotUIDs)
	wantSorted := append([]string(nil), c.wantUIDs...)
	sort.Strings(wantSorted)
	testutil.CheckAll(t, testutil.Custom(func(t *testing.T) {
		if strings.Join(gotUIDs, ",") != strings.Join(wantSorted, ",") {
			t.Errorf("pins file UIDs = %v, want %v", gotUIDs, wantSorted)
		}
	}))
}

func TestPinToolEnabled(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{"", false},
		{"0", false},
		{"false", false},
		{"no", false},
		{"1", true},
		{"true", true},
		{"TRUE", true},
		{"yes", true},
		{" on ", true},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("value=%q", c.value), func(t *testing.T) {
			t.Setenv("ORG_MCP_INCLUDE_PIN_TOOL", c.value)
			testutil.CheckAll(t, testutil.Custom(func(t *testing.T) {
				if got := tools.PinToolEnabled(); got != c.want {
					t.Errorf("PinToolEnabled() with ORG_MCP_INCLUDE_PIN_TOOL=%q = %v, want %v", c.value, got, c.want)
				}
			}))
		})
	}
}

func TestPinTool(t *testing.T) {
	cases := []pinCase{
		{
			caseName: "pin org header",
			fixture:  "bullets.org",
			steps: []pinStep{
				{uid: "aaaa1111", want: []string{"PINNED aaaa1111 {PATH}", "pin_count:1"}},
			},
			wantUIDs: []string{"aaaa1111"},
		},
		{
			caseName: "pin org bullet positional UID dedupes",
			fixture:  "bullets.org",
			steps: []pinStep{
				{uid: "aaaa1111.b1", want: []string{"PINNED aaaa1111.b1", "pin_count:1"}},
				{uid: "aaaa1111.b1", want: []string{"PINNED aaaa1111.b1", "pin_count:1"}},
			},
			wantUIDs: []string{"aaaa1111.b1"},
		},
		{
			caseName: "pin markdown header",
			fixture:  "bullets.md",
			steps: []pinStep{
				{uid: "bbbb2222", want: []string{"PINNED bbbb2222 {PATH}", "pin_count:1"}},
			},
			wantUIDs: []string{"bbbb2222"},
		},
		{
			caseName: "pin then unpin",
			fixture:  "bullets.org",
			steps: []pinStep{
				{uid: "aaaa1111", want: []string{"PINNED aaaa1111"}},
				{uid: "aaaa1111", unpin: true, want: []string{"UNPINNED aaaa1111", "pin_count:0"}},
			},
			wantUIDs: []string{},
		},
		{
			caseName: "unpin not pinned UID reports it",
			fixture:  "bullets.org",
			steps: []pinStep{
				{uid: "zzzz9999", unpin: true, want: []string{"UID `zzzz9999` was not pinned"}},
			},
			wantUIDs: []string{},
		},
		{
			caseName: "list after pin",
			fixture:  "bullets.org",
			steps: []pinStep{
				{uid: "bbbb2222.b0", want: []string{"PINNED bbbb2222.b0"}},
				{list: true, want: []string{"PIN {PATH} bbbb2222.b0", "pin_count:1"}},
			},
			wantUIDs: []string{"bbbb2222.b0"},
		},
		{
			caseName: "pin unknown UID errors and stores nothing",
			fixture:  "bullets.org",
			steps: []pinStep{
				{uid: "zzzz9999", want: []string{fmt.Sprintf(PIN_UID_NOT_FOUND, "zzzz9999", "{PATH}")}},
			},
			wantUIDs: []string{},
		},
		{
			caseName: "no action is an error",
			fixture:  "bullets.org",
			steps: []pinStep{
				{want: []string{PIN_ACTION_REQUIRED}},
			},
			wantUIDs: []string{},
		},
	}

	testutil.RunCases(t, cases)
}
