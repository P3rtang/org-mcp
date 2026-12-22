package tools

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/utils/option"
)

type VectorSearchInput struct {
	Query   string           `json:"query" jsonschema:"description=The search query string.,required=true"`
	TopN    int              `json:"top_n,omitempty" jsonschema:"description=The number of top relevant headers to return. Defaults to 3 when omitted; negative values are an error."`
	Path    string           `json:"path,omitempty" jsonschema:"description=An optional org file or directory path; a directory is searched recursively for *.org files. Will default to the configured org file. (./.tasks.org)"`
	Paths   []string         `json:"paths,omitempty" jsonschema:"description=Optional list of org file and/or directory paths to search across (directories recursively, *.org only). Takes precedence over path. The query is embedded once and scores are merged across files; top_n applies to the merged ranking. Multi-file results carry a FILE column."`
	Columns []*orgmcp.Column `json:"columns,omitempty" jsonschema:"description=List of columns to include in the output. If not specified defaults to [UID | PREVIEW]. A SCORE column is always appended (if not present) so relevance is visible."`
}

var VectorSearch = mcp.GenericTool[VectorSearchInput]{
	Name: "vector_search",
	Description: "Perform a vector search on all headers in the org file based on the provided query string. " +
		"Returns the top N most relevant headers, bullet, text or other element, sorted by relevance (highest score first), with the similarity SCORE in the output.\n" +
		"With paths (or a directory as path) the search spans multiple org files: the query is embedded once, scores are merged and ranked globally, and a leading FILE column identifies each hit's source file. Files without embeddings are skipped with a warning naming the file.\n" +
		"SCORE is a cosine similarity (roughly -1..1; strong matches for the default model are typically above ~0.5). Every query returns up to top_n rows even when nothing matches well, so treat low scores as 'no match'.\n" +
		"It is optimal to include as much information as possible in the query, overflowing the text limit is hard. " +
		"So include context like timeframes, people involved, locations, etc. to get the best results.",
	Callback: func(ctx context.Context, input VectorSearchInput, options mcp.FuncOptions) (resp []any, err error) {
		// Validate before touching files/embeddings, so a bad call is
		// diagnosed as bad input rather than masked by e.g. a missing
		// embeddings file.
		if strings.TrimSpace(input.Query) == "" {
			return nil, fmt.Errorf("query must not be empty; provide a non-empty search string")
		}
		if input.TopN < 0 {
			return nil, fmt.Errorf("top_n must not be negative (got %d); omit it for the default of 3", input.TopN)
		}
		if input.TopN == 0 {
			input.TopN = 3
		}

		// Load every candidate file's embeddings first, so a search
		// where nothing is searchable fails before the query is
		// embedded. eachOrgFile owns the resolution and the
		// single-vs-multi failure policy.
		type searchableFile struct {
			of         *orgmcp.OrgFile
			embeddings map[string]embeddings.Embedding
		}
		var searchable []searchableFile
		files, warnings, err := eachOrgFile(ctx, searchEntries(input.Paths, input.Path, options.DefaultPath), func(of *orgmcp.OrgFile, file string) error {
			loaded, err := of.LoadEmbeddings()
			if err != nil {
				return err
			}
			searchable = append(searchable, searchableFile{of: of, embeddings: loaded})
			return nil
		})
		if err != nil {
			return nil, err
		}

		queryEmbed, err := embeddings.Generate([]string{input.Query})
		if err != nil {
			return nil, err
		}

		var scores []orgmcp.SearchScore
		for _, sf := range searchable {
			scores = append(scores, sf.of.ScoreEmbeddings(queryEmbed[0], sf.embeddings)...)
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

		// Staleness hints: embeddings are only refreshed by an explicit
		// regenerate_embeddings call, so say so per stale file.
		for _, file := range files {
			orgInfo, statErr := os.Stat(file)
			if statErr != nil {
				continue
			}
			embeddingsPath := strings.TrimSuffix(file, ".org") + "_embeddings.json"
			if embInfo, statErr := os.Stat(embeddingsPath); statErr == nil && orgInfo.ModTime().After(embInfo.ModTime()) {
				resp = append(resp, fmt.Sprintf("Warning: %s: the embeddings file is older than the org file; call regenerate_embeddings with that path to refresh search results.", file))
			}
		}

		return resp, nil
	},
}
