package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
)

// healStaleEmbeddings re-embeds only the items of file that
// changed since the last generation, in place, and returns how
// many vectors were freshly generated. It is the search-time
// counterpart of the session-start auto-refresh: with
// sidecar-based incremental reuse the stale subset is normally
// small, so healing during a search call (rather than warning
// and excluding those items from ranking) is affordable.
//
// Healing is deliberately gated so a search can never turn
// into a cold full generation:
//   - ORG_MCP_AUTO_EMBED=off disables it (same opt-out as the
//     session-start refresh);
//   - both the embeddings file and its hashes sidecar must
//     already exist;
//   - the sidecar must belong to the current model/endpoint
//     (a model switch invalidates every vector — that full
//     pass stays with regenerate_embeddings / the CLI);
//   - the org file must be newer than the embeddings file
//     (cheap fast path; hash comparison inside
//     GenerateEmbeddings remains authoritative when it runs).
//
// Skipped heals return (0, nil); generation failures return
// the error so callers can warn and fall back to the existing
// embeddings.
func healStaleEmbeddings(of *orgmcp.OrgFile, file string) (int, error) {
	if os.Getenv("ORG_MCP_AUTO_EMBED") == "off" {
		return 0, nil
	}
	embeddingsFile := orgmcp.ExistingEmbeddingsFileName(file)
	hashesFile := orgmcp.ExistingEmbeddingsHashesFileName(file)
	embInfo, err := os.Stat(embeddingsFile)
	if err != nil {
		return 0, nil
	}
	raw, err := os.ReadFile(hashesFile)
	if err != nil {
		return 0, nil
	}
	var sidecar struct {
		Model     string `json:"model"`
		OllamaURL string `json:"ollama_url"`
	}
	if err := json.Unmarshal(raw, &sidecar); err != nil {
		return 0, nil
	}
	if sidecar.Model != embeddings.Model() || sidecar.OllamaURL != embeddings.BaseURL() {
		return 0, nil
	}
	if orgInfo, err := os.Stat(file); err != nil || !orgInfo.ModTime().After(embInfo.ModTime()) {
		return 0, nil
	}

	stats, err := of.GenerateEmbeddings()
	if err != nil {
		return 0, fmt.Errorf("refreshing stale embeddings for %s: %w", file, err)
	}

	return stats.Generated, nil
}

// healIndexStaleEmbeddings heals stale embeddings for every
// registered file in the search scope and returns warning
// chunks (including a summary of what was healed). Best-effort
// per file: failures warn and never fail the search.
func healIndexStaleEmbeddings(ctx context.Context, ix *sqlite.Index, scopePaths, scopeProjects []string) []string {
	candidates, warnings := healCandidates(ix, scopePaths, scopeProjects)
	healed, healedFiles := 0, 0

	for _, file := range candidates {
		of, err := mcp.LoadOrgFile(ctx, file)
		if err != nil {
			continue
		}
		generated, healErr := healStaleEmbeddings(of, file)
		if healErr != nil {
			warnings = append(warnings, fmt.Sprintf("Warning: could not refresh stale embeddings for %s: %v (changed items may be excluded from ranking).", file, healErr))
			continue
		}
		if generated == 0 {
			continue
		}
		healed += generated
		healedFiles++
		if err := ix.IndexEmbeddings(of); err != nil {
			warnings = append(warnings, fmt.Sprintf("Warning: could not mirror healed embeddings for %s into the index: %v", file, err))
		}
	}

	if healed > 0 {
		warnings = append(warnings, fmt.Sprintf("Healed %d stale embeddings in %d file(s) before searching.", healed, healedFiles))
	}

	return warnings
}

// healCandidates selects the registered files in scope: by
// project label when projects are given, else by path prefix,
// else every registered file.
func healCandidates(ix *sqlite.Index, scopePaths, scopeProjects []string) ([]string, []string) {
	if len(scopeProjects) > 0 {
		return healCandidatesByProject(ix, scopeProjects)
	}

	registered, err := ix.RegisteredFiles()
	if err != nil {
		return nil, []string{fmt.Sprintf("Warning: could not list registered files for embeddings refresh: %v", err)}
	}
	if len(scopePaths) == 0 {
		return registered, nil
	}

	candidates := []string{}
	for _, file := range registered {
		if matchesAnyPath(file, scopePaths) {
			candidates = append(candidates, file)
		}
	}

	return candidates, nil
}

func healCandidatesByProject(ix *sqlite.Index, scopeProjects []string) ([]string, []string) {
	candidates := []string{}
	warnings := []string{}
	for _, project := range scopeProjects {
		projectFiles, err := ix.FilesByProject(project)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Warning: could not list registered files for embeddings refresh: %v", err))
			continue
		}
		candidates = append(candidates, projectFiles...)
	}

	return candidates, warnings
}

func matchesAnyPath(file string, scopePaths []string) bool {
	for _, p := range scopePaths {
		abs, err := filepath.Abs(p)
		if err == nil && (file == abs || strings.HasPrefix(file, abs+string(filepath.Separator))) {
			return true
		}
	}
	return false
}
