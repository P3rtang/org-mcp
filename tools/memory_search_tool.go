package tools

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/rerank"
	"github.com/p3rtang/org-mcp/utils/option"
)

type SearchMemoryInput struct {
	Query             string           `json:"query,omitempty" jsonschema:"description=Optional semantic query; ranks candidates by similarity (needs embeddings) and adds SCORE."`
	Tags              []string         `json:"tags,omitempty" jsonschema:"description=All must match (inherited tags count); filtered before scoring."`
	Status            string           `json:"status,omitempty" jsonschema:"description=Status filter (case-insensitive); e.g. TODO or DONE."`
	Contains          string           `json:"contains,omitempty" jsonschema:"description=Case-insensitive substring in preview/content."`
	TopN              int              `json:"top_n,omitempty" jsonschema:"description=Max results (default 10)."`
	Scope             string           `json:"scope,omitempty" jsonschema:"description=all (default: every indexed file); path (path/paths only); or project (one project label)."`
	HeaderAggregation string           `json:"header_aggregation,omitempty" jsonschema:"description=Semantic trial option: none (default; plain per-item ranking), max (parent items ranked by best direct-child score), or topk (parents ranked by mean of header_topk best direct-child scores); aggregation modes return only items with children. Only affects queries with a semantic query."`
	HeaderTopK        int              `json:"header_topk,omitempty" jsonschema:"description=Descendant count for header_aggregation=topk (default 3)."`
	EmbeddingMethod   string           `json:"embedding_method,omitempty" jsonschema:"description=depth1 (default; only items with children, max over own + direct-child context rows) or node (all items, item rows only; exact own-content matches)."`
	Rerank            bool             `json:"rerank,omitempty" jsonschema:"description=Opt-in semantic rerank: retrieve a wider shortlist and rerank its order with ORG_MCP_RERANK_URL or ORG_MCP_RERANK_MODEL (default gemma3:4b); SCORE stays embedding similarity. Also enabled by ORG_MCP_RERANK=on."`
	RerankCandidates  int              `json:"rerank_candidates,omitempty" jsonschema:"description=Candidate shortlist size for reranking (default max(20, 3*top_n), capped at 50)."`
	Path              string           `json:"path,omitempty" jsonschema:"description=scope=path only: Org/Markdown file, or directory (recursive *.org, *.md, *.markdown); relative paths resolve against the server workspace."`
	Paths             []string         `json:"paths,omitempty" jsonschema:"description=scope=path only: files/directories (wins over path)."`
	Project           string           `json:"project,omitempty" jsonschema:"description=scope=project only: project label (server cwd basename when registered; default this server's)."`
	Columns           []*orgmcp.Column `json:"columns,omitempty" jsonschema:"description=Output columns; default [FILE; PROJECT; UID; PREVIEW; TAGS; STATUS; PATH]. FILE and PROJECT always present."`
}

var SearchMemory = mcp.GenericTool[SearchMemoryInput]{
	Name:        "search_memory",
	Description: "Search every org file in the central SQLite index (all files this server has ever loaded/written) without naming paths; FILE+PROJECT columns always present — pass FILE as path to manage_* tools. The index is refreshed against disk first (hand edits reparsed, missing files excluded with warning). Filter by tags (all match), status, contained text; optional query ranks by vector similarity (SCORE added). rerank=true retrieves a wider shortlist and reranks its order with ORG_MCP_RERANK_URL or ORG_MCP_RERANK_MODEL (default gemma3:4b), while SCORE stays the embedding cosine similarity; failure falls back to embedding order with a warning. header_aggregation (none default|max|topk with header_topk) optionally ranks parent items (any item with children) by aggregated direct-child scores and returns only parents, for semantic queries. Changed items are re-embedded incrementally at search time when a hashes sidecar for the current model exists (ORG_MCP_AUTO_EMBED=off disables this healing); otherwise items changed since regeneration have no current embedding and are excluded from ranking with a warning (parents can still surface via direct children when aggregation is on). A file never touched by org-mcp is unknown until e.g. query_items reads it.",
	Callback: func(ctx context.Context, input SearchMemoryInput, options mcp.FuncOptions) (resp []any, err error) {
		// Validate before touching the index, so bad input is diagnosed
		// as such even when the index is disabled/empty.
		if input.TopN < 0 {
			return nil, fmt.Errorf(TOP_N_NEGATIVE, input.TopN, 10)
		}
		headerAggregation := strings.ToLower(strings.TrimSpace(input.HeaderAggregation))
		switch headerAggregation {
		case "", "none", "max", "topk":
		default:
			return nil, fmt.Errorf(INVALID_HEADER_AGGREGATION, input.HeaderAggregation)
		}
		if input.HeaderTopK < 0 {
			return nil, fmt.Errorf(HEADER_TOPK_NEGATIVE, input.HeaderTopK)
		}
		embeddingMethod, ok := embeddings.ParseSearchMethod(input.EmbeddingMethod)
		if !ok {
			return nil, fmt.Errorf(INVALID_EMBEDDING_METHOD, input.EmbeddingMethod)
		}
		if strings.TrimSpace(input.Query) == "" && input.Query != "" {
			return nil, fmt.Errorf("query must not be blank; omit it entirely for an unranked search")
		}
		input.Query = strings.TrimSpace(input.Query)
		// Statuses are stored uppercase; accept any casing like query_items.
		input.Status = strings.ToUpper(strings.TrimSpace(input.Status))

		ix, err := sqlite.OpenIndex()
		if err != nil {
			return nil, err
		}
		if ix == nil {
			return nil, fmt.Errorf("the org index is disabled (ORG_MCP_INDEX_DB=off); unset it to use search_memory")
		}
		defer ix.Close()

		warnings, err := ix.Refresh()
		if err != nil {
			return nil, err
		}

		topN := input.TopN
		if topN == 0 {
			topN = 10
		}

		// Scope: how to limit which registered files participate
		// (see memory_search_scope.go for the dispatch).
		scopePaths, scopeProjects, scopeWarnings, err := resolveScope(input, options.Workspace)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, scopeWarnings...)

		// scope=path (explicit or inferred): register the named
		// files first. Previously a never-loaded file silently
		// returned nothing even though it was explicitly named.
		for _, p := range scopePaths {
			if _, loadErr := mcp.LoadOrgFile(ctx, p); loadErr != nil {
				warnings = append(warnings, fmt.Sprintf("Warning: could not register %s for scope=path search: %v", p, loadErr))
			}
		}

		// Heal stale embeddings in-call for semantic queries
		// (changed items re-embedded incrementally and mirrored
		// into the index, so they rank in this search).
		if input.Query != "" {
			warnings = append(warnings, healIndexStaleEmbeddings(ctx, ix, scopePaths, scopeProjects)...)
		}

		rerankEnabled := rerank.Enabled(input.Rerank) && input.Query != ""
		searchTopN := topN
		if rerankEnabled {
			searchTopN = rerank.CandidateCount(topN, input.RerankCandidates)
		}
		result, err := ix.Search(sqlite.Query{
			Tags:            input.Tags,
			Status:          input.Status,
			Contains:        input.Contains,
			Query:           input.Query,
			TopN:            searchTopN,
			Paths:           scopePaths,
			Projects:        scopeProjects,
			Aggregate:       headerAggregation,
			AggregateK:      input.HeaderTopK,
			EmbeddingMethod: embeddingMethod,
		})
		if err != nil {
			return nil, err
		}

		// Materialize hits as the real items from their source files,
		// so every column (PATH, SCHEDULED, CONTENT, ...) reflects the
		// current file content, not the indexed snapshot.
		loaded := map[string]*orgmcp.OrgFile{}
		failed := map[string]bool{}
		type materializedHit struct {
			hit         sqlite.Hit
			item        Render
			rerankScore float64
		}
		materialized := make([]materializedHit, 0, len(result.Hits))
		for _, hit := range result.Hits {
			of, ok := loaded[hit.File]
			if !ok && !failed[hit.File] {
				of, err = mcp.LoadOrgFile(ctx, hit.File)
				if err != nil {
					failed[hit.File] = true
					warnings = append(warnings, fmt.Sprintf("Warning: could not load %s for results: %v", hit.File, err))
					continue
				}
				of.SetProject(hit.Project)
				loaded[hit.File] = of
			}
			if of == nil {
				continue
			}
			item, ok := of.GetUid(NewUid(hit.Uid)).Split()
			if !ok || item == nil {
				continue
			}
			materialized = append(materialized, materializedHit{hit: hit, item: item})
		}
		if rerankEnabled && len(materialized) > 1 {
			items := make([]Render, len(materialized))
			for i := range materialized {
				items[i] = materialized[i].item
			}
			rerankScores, rerankErr := rerankScoresForItems(ctx, input.Query, items)
			if rerankErr != nil {
				warnings = append(warnings, fmt.Sprintf("Warning: rerank failed; using embedding order: %v", rerankErr))
			} else {
				for i := range materialized {
					materialized[i].rerankScore = rerankScores[i]
				}
				sort.SliceStable(materialized, func(i, j int) bool {
					if materialized[i].rerankScore != materialized[j].rerankScore {
						return materialized[i].rerankScore > materialized[j].rerankScore
					}
					return materialized[i].hit.Score > materialized[j].hit.Score
				})
			}
		}
		if len(materialized) > topN {
			materialized = materialized[:topN]
		}
		result.Hits = make([]sqlite.Hit, len(materialized))
		var rows []orgmcp.Row
		for i, materializedHit := range materialized {
			result.Hits[i] = materializedHit.hit
			row := orgmcp.Row{Item: materializedHit.item, Score: option.None[float64]()}
			if materializedHit.hit.HasScore {
				row.Score = option.Some(materializedHit.hit.Score)
			}
			rows = append(rows, row)
		}

		cols := input.Columns
		if len(cols) == 0 {
			cols = []*orgmcp.Column{
				&orgmcp.ColFileValue, &orgmcp.ColProjectValue, &orgmcp.ColUidValue, &orgmcp.ColPreviewValue,
				&orgmcp.ColTagsValue, &orgmcp.ColStatusValue, &orgmcp.ColPathValue,
			}
		}
		cols = ensureColumn(cols, &orgmcp.ColFileValue, true)
		// PROJECT always present, directly after FILE.
		cols = insertColumnAfter(cols, orgmcp.ColFile, &orgmcp.ColProjectValue)
		if input.Query != "" {
			cols = ensureColumn(cols, &orgmcp.ColScoreValue, false)
		}

		resp = append(resp, orgmcp.PrintCsv(rows, cols))
		for _, hit := range result.Hits {
			if hit.BoostedBy != "" {
				resp = append(resp, fmt.Sprintf("Note: %s aggregated from direct child %s (score %.4f).", hit.Uid, hit.BoostedBy, hit.BoostedByScore))
			}
		}
		for _, warning := range warnings {
			resp = append(resp, warning)
		}
		if result.Candidates > len(result.Hits) {
			resp = append(resp, fmt.Sprintf("Warning: showing %d of %d matching candidates (top_n %d); narrow the filters or raise top_n.", len(result.Hits), result.Candidates, topN))
		}
		if len(rows) == 0 {
			if count, countErr := ix.FileCount(); countErr == nil && count == 0 {
				resp = append(resp, "Warning: the index has no registered files yet, so nothing can match. Files register when org-mcp loads or writes them (e.g. run query_items on a file first).")
			}
		}
		if input.Query != "" && result.WithEmbeddings == 0 {
			resp = append(resp, fmt.Sprintf("Warning: no indexed candidates have embeddings for model %s; call regenerate_embeddings for the relevant files to enable semantic search.", embeddings.Model()))
		} else if input.Query != "" && result.WithEmbeddings < result.Candidates {
			resp = append(resp, fmt.Sprintf("Warning: %d of %d candidates have no current embedding (changed since regeneration, or never embedded) and were excluded from semantic ranking; call regenerate_embeddings to refresh.", result.Candidates-result.WithEmbeddings, result.Candidates))
		}

		return resp, nil
	},
}
