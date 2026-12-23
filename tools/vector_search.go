package tools

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
)

type VectorSearchInput struct {
	Query           string           `json:"query" jsonschema:"description=Search query.,required=true"`
	TopN            int              `json:"top_n,omitempty" jsonschema:"description=Max results (default 3; negative is an error)."`
	Path            string           `json:"path,omitempty" jsonschema:"description=Org/Markdown file, or directory (recursive *.org, *.md, *.markdown); default ./.tasks.org."`
	Paths           []string         `json:"paths,omitempty" jsonschema:"description=Files/directories to search across (wins over path); results merged; top_n global."`
	Columns         []*orgmcp.Column `json:"columns,omitempty" jsonschema:"description=Output columns; default [UID; PREVIEW]. SCORE is always appended."`
	EmbeddingMethod string           `json:"embedding_method,omitempty" jsonschema:"description=depth1 (default; only items with children, max over own + direct-child context rows) or node (all items, item rows only; exact own-content matches)."`
}

var VectorSearch = mcp.GenericTool[VectorSearchInput]{
	Name:        "vector_search",
	Description: "Semantic search over org items (headers, bullets, text, …) by embedding similarity; returns top_n merged across files, best SCORE first (SCORE always appended). embedding_method=depth1 (default) returns only items with children (headers/bullets that have children), scored by the max of their own row and their depth1 row (own content plus direct children); embedding_method=node scores every item by its own item row only (including leaf items). path may be a file or directory; paths spans several files/dirs (wins over path) and adds a leading FILE column — pass it as path to manage_* tools. With multiple files, files without stored embeddings are skipped with a warning (a single explicitly named file without embeddings is a hard error instead); stale embeddings are healed in-call before scoring (changed items re-embedded incrementally when stored vectors exist for the current model; ORG_MCP_AUTO_EMBED=off disables healing, then legacy sidecar files warn instead). SCORE is cosine similarity (-1..1; strong default-model matches typically >~0.5) and low scores still return rows, so treat them as 'no match'. Include context (people, places, timeframes) in the query.",
	Callback: func(ctx context.Context, input VectorSearchInput, options mcp.FuncOptions) (resp []any, err error) {
		// Validate before touching files/embeddings, so a bad call is
		// diagnosed as bad input rather than masked by e.g. a missing
		// embeddings file.
		if strings.TrimSpace(input.Query) == "" {
			return nil, fmt.Errorf("query must not be empty; provide a non-empty search string")
		}
		if input.TopN < 0 {
			return nil, fmt.Errorf(TOP_N_NEGATIVE, input.TopN, 3)
		}
		embeddingMethod, ok := embeddings.ParseSearchMethod(input.EmbeddingMethod)
		if !ok {
			return nil, fmt.Errorf(INVALID_EMBEDDING_METHOD, input.EmbeddingMethod)
		}
		if input.TopN == 0 {
			input.TopN = 3
		}

		ix, ixErr := sqlite.OpenIndex()
		if ixErr != nil {
			return nil, ixErr
		}
		if ix != nil {
			defer ix.Close()
		}

		// Load every candidate file's embeddings first, so a search
		// where nothing is searchable fails before the query is
		// embedded. eachOrgFile owns the resolution and the
		// single-vs-multi failure policy.
		type searchableFile struct {
			of         *orgmcp.OrgFile
			file       string
			embeddings map[string]embeddings.Embedding
		}
		var searchable []searchableFile
		files, warnings, err := eachOrgFile(ctx, searchEntries(input.Paths, input.Path, options), func(of *orgmcp.OrgFile, file string) error {
			loaded, err := loadEmbeddingsForFile(ix, of)
			if err != nil {
				return err
			}
			searchable = append(searchable, searchableFile{of: of, file: file, embeddings: loaded})
			return nil
		})
		if err != nil {
			return nil, err
		}

		// Heal stale embeddings in-call: items changed since
		// the last generation are re-embedded incrementally
		// (sidecar-gated; see healStaleEmbeddings) and reloaded,
		// so they rank in this search instead of being excluded.
		// Failures warn and fall back to the loaded embeddings.
		for i, sf := range searchable {
			generated, healErr := healStaleEmbeddingsWithStore(sf.of, sf.file, ix)
			if healErr != nil {
				warnings = append(warnings, fmt.Sprintf("Warning: could not refresh stale embeddings for %s: %v (using existing embeddings).", sf.file, healErr))
				continue
			}
			if generated > 0 {
				if loaded, loadErr := loadEmbeddingsForFile(ix, sf.of); loadErr == nil {
					searchable[i].embeddings = loaded
				}
			}
		}

		queryEmbed, err := embeddings.Generate([]string{input.Query})
		if err != nil {
			return nil, fmt.Errorf(QUERY_EMBED_FAILED, err)
		}

		var scores []orgmcp.SearchScore
		for _, sf := range searchable {
			scores = append(scores, sf.of.ScoreEmbeddingsForMethod(queryEmbed[0], sf.embeddings, embeddingMethod)...)
		}
		orgmcp.SortSearchScores(scores)
		if input.TopN < len(scores) {
			scores = scores[:input.TopN]
		}

		rows := make([]orgmcp.Row, len(scores))
		for i, score := range scores {
			rows[i] = orgmcp.Row{Item: score.Item(), Score: option.Some(score.Score())}
		}

		cols := input.Columns
		if cols == nil {
			cols = []*orgmcp.Column{&orgmcp.ColUidValue, &orgmcp.ColPreviewValue}
		}
		if len(files) > 1 {
			cols = ensureColumn(cols, &orgmcp.ColFileValue, true)
		}
		cols = ensureColumn(cols, &orgmcp.ColScoreValue, false)

		resp = append(resp, orgmcp.PrintCsv(rows, cols))
		for _, warning := range warnings {
			resp = append(resp, warning)
		}

		// Staleness hints for legacy sidecar-backed files the in-call heal
		// skipped or could not refresh (no sidecar, model switch, opt-out).
		if ix == nil {
			for _, file := range files {
				orgInfo, statErr := os.Stat(file)
				if statErr != nil {
					continue
				}
				embeddingsPath := orgmcp.ExistingEmbeddingsFileName(file)
				if embInfo, statErr := os.Stat(embeddingsPath); statErr == nil && orgInfo.ModTime().After(embInfo.ModTime()) {
					resp = append(resp, fmt.Sprintf("Warning: %s: the embeddings file is older than the org file; call regenerate_embeddings with that path to refresh search results.", file))
				}
			}
		}

		return resp, nil
	},
}
