package tools

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
)

// searchScope decides which registered files a search_memory call
// includes. Implementations are registered by name in searchScopes;
// adding a scope means adding one implementation + one map entry, no
// callback changes. resolve returns the absolute paths and/or project
// labels to restrict the index query to (both empty = whole index),
// plus non-fatal warnings.
type searchScope interface {
	resolve(input SearchMemoryInput, workspace string) (paths []string, projects []string, warnings []string, err error)
}

type allScope struct{}

func (allScope) resolve(SearchMemoryInput, string) ([]string, []string, []string, error) {
	return nil, nil, nil, nil
}

type pathScope struct{}

func (pathScope) resolve(input SearchMemoryInput, workspace string) ([]string, []string, []string, error) {
	entries := input.Paths
	if len(entries) == 0 && input.Path != "" {
		entries = []string{input.Path}
	}
	if len(entries) == 0 {
		return nil, nil, nil, fmt.Errorf("scope=path requires path or paths to restrict the search to")
	}
	resolvedEntries := make([]string, len(entries))
	for i, entry := range entries {
		if entry == "" || workspace == "" || filepath.IsAbs(entry) {
			resolvedEntries[i] = entry
			continue
		}
		resolvedEntries[i] = filepath.Join(workspace, entry)
	}
	resolved, skipped := resolveOrgFiles(resolvedEntries)
	var warnings []string
	for _, s := range skipped {
		warnings = append(warnings, fmt.Sprintf("Warning: skipped %s", s))
	}
	if len(resolved) == 0 {
		return nil, nil, warnings, fmt.Errorf("no org or markdown files found for scope=path (skipped: %s)", strings.Join(skipped, "; "))
	}
	paths := make([]string, 0, len(resolved))
	for _, f := range resolved {
		abs, absErr := filepath.Abs(f)
		if absErr != nil {
			abs = f
		}
		paths = append(paths, abs)
	}
	return paths, nil, warnings, nil
}

type projectScope struct{}

func (projectScope) resolve(input SearchMemoryInput, _ string) ([]string, []string, []string, error) {
	project := input.Project
	if project == "" {
		project = sqlite.ProjectName()
	}
	if project == "" {
		return nil, nil, nil, fmt.Errorf("scope=project but no project given and this server's project label is empty (could not determine working directory)")
	}
	return nil, []string{project}, nil, nil
}

var searchScopes = map[string]searchScope{
	"all":     allScope{},
	"path":    pathScope{},
	"project": projectScope{},
}

// resolveScope picks the scope by name (inferring from the inputs
// when omitted: paths given -> path, project given -> project,
// otherwise all) and dispatches to its implementation.
func resolveScope(input SearchMemoryInput, workspace string) (paths []string, projects []string, warnings []string, err error) {
	kind := strings.ToLower(strings.TrimSpace(input.Scope))
	if kind == "" {
		switch {
		case len(input.Paths) > 0 || input.Path != "":
			kind = "path"
		case input.Project != "":
			kind = "project"
		default:
			kind = "all"
		}
	}
	scope, ok := searchScopes[kind]
	if !ok {
		return nil, nil, nil, fmt.Errorf("invalid scope %q; expected all, path or project", input.Scope)
	}
	return scope.resolve(input, workspace)
}
