package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
	types "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/rerank"
)

// SearchResponseVersion is the schema version emitted by the CLI search
// command and returned in SearchResponse.
const SearchResponseVersion = 1

// SearchResult is one CLI search hit. Paths are absolute in File (for
// opening in an editor) and workspace-relative in RelativePath (for display).
type SearchResult struct {
	File         string  `json:"file"`
	RelativePath string  `json:"relative_path"`
	Line         int     `json:"line"`
	UID          string  `json:"uid"`
	Kind         string  `json:"kind"`
	Score        float64 `json:"score"`
	Preview      string  `json:"preview"`
	Snippet      string  `json:"snippet"`
}

// SearchOptions controls optional post-retrieval ranking behavior.
type SearchOptions struct {
	Rerank           bool
	RerankCandidates int
}

// SearchResponse is the JSON document emitted by `org-mcp search --json`.
type SearchResponse struct {
	Version  int            `json:"version"`
	Query    string         `json:"query"`
	Results  []SearchResult `json:"results"`
	Warnings []string       `json:"warnings"`
	Reranked bool           `json:"reranked,omitempty"`
}

// FormatSkippedFileWarning formats a per-file failure as a clear, non-fatal
// warning so batch searches/embeds show that the remaining files still ran.
func FormatSkippedFileWarning(file, base string, err error) string {
	display := file
	if base != "" {
		abs := file
		if resolved, absErr := filepath.Abs(file); absErr == nil {
			abs = resolved
		}
		if relative, relErr := filepath.Rel(base, abs); relErr == nil {
			display = filepath.ToSlash(relative)
		}
	}
	reason := strings.TrimSpace(err.Error())
	reason = strings.TrimPrefix(reason, "ERROR | ")
	if strings.HasPrefix(reason, "[") {
		if end := strings.Index(reason, "]: "); end >= 0 {
			reason = reason[end+3:]
		}
	}
	reason = strings.ReplaceAll(reason, "*orgmcp.", "")
	return fmt.Sprintf("Skipped %s: %s (continuing with remaining files)", display, reason)
}

// ResolveSearchFiles resolves --paths/--paths-from entries relative to
// workspace (or the process cwd when workspace is empty), expanding
// directories recursively for supported Org/Markdown files.
func ResolveSearchFiles(entries []string, workspace string) (files []string, warnings []string, err error) {
	if len(entries) == 0 {
		return nil, nil, fmt.Errorf("at least one file or directory path is required")
	}
	resolved := searchEntries(entries, "", mcp.FuncOptions{Workspace: workspace})
	files, skipped := resolveOrgFiles(resolved)
	warnings = make([]string, 0, len(skipped))
	for _, s := range skipped {
		warnings = append(warnings, "skipped "+s)
	}
	if len(files) == 0 {
		return files, warnings, fmt.Errorf("no org or markdown files found (skipped: %s)", strings.Join(skipped, "; "))
	}
	return files, warnings, nil
}

func searchBasePath(workspace string) string {
	base := workspace
	if base == "" {
		if cwd, err := os.Getwd(); err == nil {
			base = cwd
		}
	}
	if base != "" {
		if abs, err := filepath.Abs(base); err == nil {
			base = abs
		}
	}
	return base
}

func relativeSearchPath(base, abs string) string {
	if base == "" {
		return filepath.ToSlash(abs)
	}
	rel, err := filepath.Rel(base, abs)
	if err != nil {
		return filepath.ToSlash(abs)
	}
	return filepath.ToSlash(rel)
}

func truncateRunes(s string, limit int) string {
	if limit < 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit]) + "…"
}

func searchPreview(item types.Render) string {
	preview := strings.Join(strings.Fields(item.Preview(200)), " ")
	return truncateRunes(preview, 160)
}

func searchSnippet(item types.Render) string {
	content := strings.TrimSpace(orgmcp.RenderedContent(item))
	lines := strings.Split(content, "\n")
	if len(lines) > 8 {
		lines = lines[:8]
	}
	snippet := strings.Join(lines, "\n")
	return truncateRunes(snippet, 500)
}

type searchableFile struct {
	of     *orgmcp.OrgFile
	file   string
	abs    string
	embeds map[string]embeddings.Embedding
}

// SearchPaths performs a stateless semantic search over the supplied
// files/directories using their sibling embeddings files. Files with missing
// embeddings or parse/load errors are skipped with warnings; stale embeddings
// are healed incrementally under the same sidecar-gated rules as the MCP
// vector_search tool.
func SearchPaths(ctx context.Context, query string, entries []string, limit int, workspace string, embeddingMethod string) (SearchResponse, error) {
	return SearchPathsWithOptions(ctx, query, entries, limit, workspace, embeddingMethod, SearchOptions{})
}

// SearchPathsWithOptions is SearchPaths with optional reranking. Reranking
// retrieves a wider embedding shortlist and then asks the configured
// reranker to reorder it, returning the top limit.
func SearchPathsWithOptions(ctx context.Context, query string, entries []string, limit int, workspace string, embeddingMethod string, opts SearchOptions) (SearchResponse, error) {
	query = strings.TrimSpace(query)
	response := SearchResponse{
		Version:  SearchResponseVersion,
		Query:    query,
		Results:  make([]SearchResult, 0),
		Warnings: make([]string, 0),
	}
	if query == "" {
		return response, fmt.Errorf("query must not be empty")
	}
	if limit < 0 {
		return response, fmt.Errorf("limit must not be negative")
	}
	if limit == 0 {
		limit = 10
	}
	method, ok := embeddings.ParseSearchMethod(embeddingMethod)
	if !ok {
		return response, fmt.Errorf(types.INVALID_EMBEDDING_METHOD, embeddingMethod)
	}

	files, warnings, err := ResolveSearchFiles(entries, workspace)
	if err != nil {
		return response, err
	}
	response.Warnings = append(response.Warnings, warnings...)
	base := searchBasePath(workspace)

	ix, ixErr := sqlite.OpenIndex()
	if ixErr != nil {
		return response, ixErr
	}
	if ix != nil {
		defer ix.Close()
	}

	searchable := make([]searchableFile, 0, len(files))
	for _, file := range files {
		of, loadErr := mcp.LoadOrgFile(ctx, file)
		if loadErr != nil {
			response.Warnings = append(response.Warnings, FormatSkippedFileWarning(file, base, loadErr))
			continue
		}
		loaded, embErr := loadEmbeddingsForFile(ix, of)
		if embErr != nil {
			response.Warnings = append(response.Warnings, FormatSkippedFileWarning(file, base, embErr))
			continue
		}
		abs, absErr := filepath.Abs(file)
		if absErr != nil {
			abs = file
		}
		searchable = append(searchable, searchableFile{
			of:     of,
			file:   file,
			abs:    abs,
			embeds: loaded,
		})
	}

	for i := range searchable {
		sf := &searchable[i]
		generated, healErr := healStaleEmbeddingsWithStore(sf.of, sf.file, ix)
		if healErr != nil {
			response.Warnings = append(response.Warnings, fmt.Sprintf("%s: could not refresh stale embeddings: %v", sf.file, healErr))
			continue
		}
		if generated > 0 {
			if reloaded, reloadErr := loadEmbeddingsForFile(ix, sf.of); reloadErr == nil {
				sf.embeds = reloaded
			}
		}
	}

	if ix == nil {
		for _, sf := range searchable {
			embInfo, embErr := os.Stat(orgmcp.ExistingEmbeddingsFileName(sf.file))
			orgInfo, orgErr := os.Stat(sf.file)
			if embErr == nil && orgErr == nil && orgInfo.ModTime().After(embInfo.ModTime()) {
				response.Warnings = append(response.Warnings, fmt.Sprintf("%s: embeddings are older than the source file; run org-mcp embed to refresh", sf.file))
			}
		}
	}

	if len(searchable) == 0 {
		return response, nil
	}

	queryEmbed, embedErr := embeddings.Generate([]string{query})
	if embedErr != nil {
		return response, fmt.Errorf("failed to embed query: %w", embedErr)
	}

	type scoredHit struct {
		abs         string
		line        int
		uid         string
		score       float64
		rerankScore float64
		item        types.Render
		result      SearchResult
	}
	hits := []scoredHit{}
	for _, sf := range searchable {
		for _, score := range sf.of.ScoreEmbeddingsForMethod(queryEmbed[0], sf.embeds, method) {
			item := score.Item()
			line := sf.of.SourceLine(item)
			if line <= 0 {
				line = 1
			}
			uid := item.Uid().String()
			hits = append(hits, scoredHit{
				abs:   sf.abs,
				line:  line,
				uid:   uid,
				score: score.Score(),
				item:  item,
				result: SearchResult{
					File:         sf.abs,
					RelativePath: relativeSearchPath(base, sf.abs),
					Line:         line,
					UID:          uid,
					Kind:         item.TypeName(),
					Score:        score.Score(),
					Preview:      searchPreview(item),
					Snippet:      searchSnippet(item),
				},
			})
		}
	}

	byEmbedding := func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		if hits[i].abs != hits[j].abs {
			return hits[i].abs < hits[j].abs
		}
		if hits[i].line != hits[j].line {
			return hits[i].line < hits[j].line
		}
		return hits[i].uid < hits[j].uid
	}
	sort.SliceStable(hits, byEmbedding)

	rerankEnabled := rerank.Enabled(opts.Rerank)
	candidateLimit := limit
	if rerankEnabled {
		candidateLimit = rerank.CandidateCount(limit, opts.RerankCandidates)
	}
	if len(hits) > candidateLimit {
		hits = hits[:candidateLimit]
	}

	reranked := false
	if rerankEnabled && len(hits) > 1 {
		items := make([]types.Render, len(hits))
		for i := range hits {
			items[i] = hits[i].item
		}
		rerankScores, rerankErr := rerankScoresForItems(ctx, query, items)
		if rerankErr != nil {
			response.Warnings = append(response.Warnings, fmt.Sprintf("Rerank failed; using embedding order: %v", rerankErr))
		} else {
			for i := range hits {
				hits[i].rerankScore = rerankScores[i]
			}
			sort.SliceStable(hits, func(i, j int) bool {
				if hits[i].rerankScore != hits[j].rerankScore {
					return hits[i].rerankScore > hits[j].rerankScore
				}
				return byEmbedding(i, j)
			})
			reranked = true
		}
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	response.Reranked = reranked
	for _, hit := range hits {
		// Reranker scores are only used for ordering; the public score
		// stays the calibrated embedding similarity.
		response.Results = append(response.Results, hit.result)
	}
	return response, nil
}
