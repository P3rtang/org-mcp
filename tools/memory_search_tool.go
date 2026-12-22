package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
)

type SearchMemoryInput struct {
	Query    string           `json:"query,omitempty" jsonschema:"description=Optional semantic search query. When given, candidates are ranked by vector similarity (embeddings must exist from regenerate_embeddings) and a SCORE column is added."`
	Tags     []string         `json:"tags,omitempty" jsonschema:"description=Only return items carrying all of these tags (e.g. memory, ai). Filtered in the index before any semantic scoring."`
	Status   string           `json:"status,omitempty" jsonschema:"description=Only return items with this status (e.g. TODO, DONE)."`
	Contains string           `json:"contains,omitempty" jsonschema:"description=Only return items whose preview or content contains this text (case-insensitive substring)."`
	TopN     int              `json:"top_n,omitempty" jsonschema:"description=Maximum number of results to return. Defaults to 10."`
	Scope    string           `json:"scope,omitempty" jsonschema:"description=How to limit which registered files are searched: all (every file in the index, the default), path (only the files given by path/paths), or project (only files registered under one project label — see project)."`
	Path     string           `json:"path,omitempty" jsonschema:"description=Scope=path only: an org file or directory (searched recursively for *.org files) to restrict the search to."`
	Paths    []string         `json:"paths,omitempty" jsonschema:"description=Scope=path only: org files and/or directories to restrict the search to. Takes precedence over path."`
	Project  string           `json:"project,omitempty" jsonschema:"description=Scope=project only: the project label to restrict to (basename of the working directory of the server that registered the file, e.g. org-mcp). Defaults to this server's own project label."`
	Columns  []*orgmcp.Column `json:"columns,omitempty" jsonschema:"description=List of columns to include in the output. Defaults to [FILE | PROJECT | UID | PREVIEW | TAGS | STATUS | PATH]. FILE and PROJECT are always present so rows stay unambiguous across files."`
}

var SearchMemory = mcp.GenericTool[SearchMemoryInput]{
	Name: "search_memory",
	Description: "Search across every org file registered in the central SQLite index (all files this server has ever loaded or written), without naming paths. " +
		"Before searching, the index is refreshed against disk: files edited by hand since they were indexed are reparsed, and missing files are excluded with a warning. " +
		"Filter by tags (all must match), status, and/or contained text in the index; optionally add a semantic query to rank the filtered candidates by vector similarity. " +
		"Embeddings are only created by regenerate_embeddings (explicit), and are mirrored into the index there; items changed since their last regeneration have no current embedding and are excluded from semantic ranking with a warning. " +
		"Returns CSV rows with a leading FILE column; pass that file as path to the manage_* tools to act on a row. " +
		"Note: files are registered when this server loads or writes them (any tool call touching the file); a brand-new file that was never touched by org-mcp is unknown to the index until e.g. query_items has read it.",
	Callback: func(ctx context.Context, input SearchMemoryInput, options mcp.FuncOptions) (resp []any, err error) {
		// Validate before touching the index, so bad input is diagnosed
		// as such even when the index is disabled/empty.
		if input.TopN < 0 {
			return nil, fmt.Errorf("top_n must not be negative (got %d); omit it for the default of 10", input.TopN)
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
		scopePaths, scopeProjects, scopeWarnings, err := resolveScope(input)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, scopeWarnings...)

		result, err := ix.Search(sqlite.Query{
			Tags:     input.Tags,
			Status:   input.Status,
			Contains: input.Contains,
			Query:    input.Query,
			TopN:     topN,
			Paths:    scopePaths,
			Projects: scopeProjects,
		})
		if err != nil {
			return nil, err
		}

		// Materialize hits as the real items from their source files,
		// so every column (PATH, SCHEDULED, CONTENT, ...) reflects the
		// current file content, not the indexed snapshot.
		loaded := map[string]*orgmcp.OrgFile{}
		failed := map[string]bool{}
		var rows []orgmcp.Row
		for _, hit := range result.Hits {
			of, ok := loaded[hit.File]
			if !ok && !failed[hit.File] {
				of, err = mcp.LoadOrgFile(ctx, hit.File)
				if err != nil {
					failed[hit.File] = true
					warnings = append(warnings, fmt.Sprintf("Warning: could not load %s for results: %v", hit.File, err))
					continue
				}
				loaded[hit.File] = of
			}
			if of == nil {
				continue
			}
			item, ok := of.GetUid(NewUid(hit.Uid)).Split()
			if !ok || item == nil {
				continue
			}
			row := orgmcp.Row{Item: item, Score: option.None[float64](), Project: hit.Project}
			if hit.HasScore {
				row.Score = option.Some(hit.Score)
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
		for _, warning := range warnings {
			resp = append(resp, warning)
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
