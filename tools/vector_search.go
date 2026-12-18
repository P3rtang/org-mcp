package tools

import (
	"context"
	"os"
	"slices"
	"strings"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
)

type VectorSearchInput struct {
	Query   string           `json:"query" jsonschema:"description=The search query string.,required=true"`
	TopN    int              `json:"top_n,omitempty" jsonschema:"description=The number of top relevant headers to return."`
	Path    string           `json:"path,omitempty" jsonschema:"description=An optional file path; will default to the configured org file. (./.tasks.org)"`
	Columns []*orgmcp.Column `json:"columns,omitempty" jsonschema:"description=List of columns to include in the output. If not specified defaults to [UID | PREVIEW]. A SCORE column is always appended (if not present) so relevance is visible."`
}

var VectorSearch = mcp.GenericTool[VectorSearchInput]{
	Name: "vector_search",
	Description: "Perform a vector search on all headers in the org file based on the provided query string. " +
		"Returns the top N most relevant headers, bullet, text or other element, sorted by relevance (highest score first), with the similarity SCORE in the output.\n" +
		"It is optimal to include as much information as possible in the query, overflowing the text limit is hard. " +
		"So include context like timeframes, people involved, locations, etc. to get the best results.",
	Callback: func(ctx context.Context, input VectorSearchInput, options mcp.FuncOptions) (resp []any, err error) {
		filePath := options.DefaultPath
		if input.Path != "" {
			filePath = input.Path
		}

		if input.TopN <= 0 {
			input.TopN = 3.0
		}

		of, err := mcp.LoadOrgFile(ctx, filePath)
		if err != nil {
			return
		}

		// Results come back relevance-sorted (highest score first) as
		// SearchScore Renders; keep that order rather than re-sorting by
		// document position, so row order reflects relevance.
		searchResults, err := of.VectorSearch(input.Query, input.TopN)
		if err != nil {
			return
		}

		cols := input.Columns
		if cols == nil {
			cols = []*orgmcp.Column{&orgmcp.ColUidValue, &orgmcp.ColPreviewValue}
		}
		hasScore := false
		for _, col := range cols {
			if *col == orgmcp.ColScore {
				hasScore = true
				break
			}
		}
		if !hasScore {
			cols = append(slices.Clone(cols), &orgmcp.ColScoreValue)
		}

		resp = append(resp, orgmcp.PrintCsv(searchResults, cols))

		// Staleness hint: embeddings are only refreshed by an explicit
		// regenerate_embeddings call, so say so when the org file has been
		// edited since the embeddings file was written.
		if orgInfo, statErr := os.Stat(filePath); statErr == nil {
			embeddingsPath := strings.TrimSuffix(filePath, ".org") + "_embeddings.json"
			if embInfo, statErr := os.Stat(embeddingsPath); statErr == nil && orgInfo.ModTime().After(embInfo.ModTime()) {
				resp = append(resp, "Warning: the embeddings file is older than the org file; call regenerate_embeddings to refresh search results.")
			}
		}

		return
	},
}
