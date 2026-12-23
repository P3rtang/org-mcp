package tools

import (
	"context"
	"fmt"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
)

type RegenerateEmbeddingsInput struct {
	Path string `json:"path,omitempty" jsonschema:"description=Org or Markdown file to embed (default ./.tasks.org)."`
}

var RegenerateEmbeddings = mcp.GenericTool[RegenerateEmbeddingsInput]{
	Name:        "regenerate_embeddings",
	Description: "Regenerate an org or markdown file's embeddings (Ollama via ORG_MCP_EMBED_MODEL / ORG_MCP_OLLAMA_URL) into the sibling <source>_embeddings.json vector_search reads (e.g. tasks.org_embeddings.json / tasks.md_embeddings.json; legacy tasks_embeddings.json is still read for Org), mirrored into the central index search_memory reads; CLI equivalent: org-mcp embed. Run after edits so searches see new/changed items; takes effect immediately (semantic searches also heal stale items incrementally on their own when a hashes sidecar for the current model exists). Unchanged items reuse vectors (only new/changed embedded); first generation or a model switch embeds everything. WARNING: that full pass can exceed harness tool-call timeouts on large files — prefer the CLI for large first generations; a timed-out call may still finish server-side, so check the embeddings file timestamp before retrying.",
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

		stats, err := orgFile.GenerateEmbeddings()
		if err != nil {
			return
		}

		// Mirror the fresh vectors into the central index so
		// search_memory can rank across all known files. Best
		// effort: the sibling JSON above remains authoritative
		// for vector_search.
		if ix, ixErr := sqlite.OpenIndex(); ixErr == nil && ix != nil {
			_ = ix.IndexEmbeddings(orgFile)
			ix.Close()
		}

		resp = []any{map[string]any{
			"embeddings_file": orgFile.EmbeddingsFileName(),
			"items":           stats.Total,
			"generated":       stats.Generated,
			"reused":          stats.Reused,
			"model":           embeddings.Model(),
			"ollama_url":      embeddings.BaseURL(),
		}}

		return
	},
}
