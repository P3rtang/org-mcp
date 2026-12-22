package mcp

import (
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
)

// workspaceSubject is the interface under test: extracting the
// client workspace from initialize params.
type workspaceSubject interface {
	workspaceFromInitializeParams(params []byte) string
}

type resolverFunc func([]byte) string

func (f resolverFunc) workspaceFromInitializeParams(params []byte) string { return f(params) }

// VS Code launches MCP servers with cwd = install dir; the
// workspace reported in initialize is the only reliable root for
// the default .tasks.org path and the index project label.
func TestWorkspaceFromInitialize(t *testing.T) {
	subject := workspaceSubject(resolverFunc(workspaceFromInitializeParams))

	cases := []struct {
		name   string
		params string
		want   string
	}{
		{"vscode workspaceFolders percent-encoded drive", `{"workspaceFolders":[{"uri":"file:///c%3A/Users/x/repos/atlas","name":"atlas"}]}`, "c:/Users/x/repos/atlas"},
		{"first folder wins", `{"workspaceFolders":[{"uri":"file:///home/x/one"},{"uri":"file:///home/x/two"}]}`, "/home/x/one"},
		{"rootUri fallback", `{"rootUri":"file:///home/x/proj"}`, "/home/x/proj"},
		{"folders preferred over rootUri", `{"rootUri":"file:///home/x/root","workspaceFolders":[{"uri":"file:///home/x/folder"}]}`, "/home/x/folder"},
		{"no workspace fields", `{"clientInfo":{"name":"opencode"}}`, ""},
		{"non-file uri ignored", `{"workspaceFolders":[{"uri":"https://example.com/x"}]}`, ""},
		{"malformed params", `{not json`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := subject.workspaceFromInitializeParams([]byte(tc.params)); got != tc.want {
				t.Errorf("workspaceFromInitializeParams(%s) = %q, want %q", tc.params, got, tc.want)
			}
		})
	}
}

func TestProjectNameOverride(t *testing.T) {
	defer sqlite.SetProjectNameOverride("")
	sqlite.SetProjectNameOverride("atlas")
	if got := sqlite.ProjectName(); got != "atlas" {
		t.Errorf("ProjectName with override = %q, want atlas", got)
	}
	sqlite.SetProjectNameOverride("")
	if got := sqlite.ProjectName(); got == "" || got == "atlas" {
		t.Errorf("ProjectName after clearing override = %q, want cwd basename", got)
	}
}
