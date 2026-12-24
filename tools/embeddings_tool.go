package tools

import (
	"context"
	"fmt"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
)

type RegenerateEmbeddingsInput struct {
	Path string `json:"path,omitempty" jsonschema:"description=Org or Markdown file to embed (default ./.tasks.org)."`
}

var RegenerateEmbeddings = mcp.GenericTool[RegenerateEmbeddingsInput]{
	Name:        "regenerate_embeddings",
	Description: "Regenerate an org or markdown file's embeddings (Ollama via ORG_MCP_EMBED_MODEL / ORG_MCP_OLLAMA_URL) in the central SQLite store shared by vector_search and search_memory (legacy sibling *_embeddings.json sidecars are read as migration cache, or fallback when ORG_MCP_INDEX_DB=off); CLI equivalent: org-mcp embed. Run after edits so searches see new/changed items; takes effect immediately (semantic searches also heal stale items incrementally on their own when stored vectors exist for the current model). Unchanged items reuse vectors (only new/changed embedded); first generation or a model switch embeds everything. WARNING: that full pass can exceed harness tool-call timeouts on large files — prefer the CLI for large first generations; a timed-out call may still finish server-side, so check the stored vectors/embeddings status before retrying.",
	Callback: func(ctx context.Context, input RegenerateEmbeddingsInput, options mcp.FuncOptions) (resp []any, err error) {
		filePath := options.ResolvePath(input.Path)

		orgFile, err := mcp.LoadOrgFile(ctx, filePath)
		if err != nil {
			return
		}

		// Persist any freshly assigned header :ID:s before embedding:
		// vectors are keyed by UID, and an unpersisted ID is re-randomised
		// on the next load, which would make its vector unfindable.
		if _, err := mcp.WriteOrgFileToDisk(ctx, orgFile, filePath); err != nil {
			return nil, fmt.Errorf("could not persist header IDs before embedding %s: %w", filePath, err)
		}

		ix, ixErr := sqlite.OpenIndex()
		if ixErr != nil {
			return nil, ixErr
		}
		if ix != nil {
			defer ix.Close()
		}
		var stats orgmcp.EmbeddingStats
		if ix != nil {
			stats, err = orgFile.GenerateEmbeddingsWithStore(ix)
		} else {
			stats, err = orgFile.GenerateEmbeddings()
		}
		if err != nil {
			return
		}
		embeddingsFile := orgFile.EmbeddingsFileName()
		if ix != nil {
			embeddingsFile = sqlite.IndexPath()
		}

		resp = []any{map[string]any{
			"embeddings_file": embeddingsFile,
			"items":           stats.Total,
			"generated":       stats.Generated,
			"reused":          stats.Reused,
			"model":           embeddings.Model(),
			"ollama_url":      embeddings.BaseURL(),
		}}

		return
	},
}
