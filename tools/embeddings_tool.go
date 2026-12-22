package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
)

type RegenerateEmbeddingsInput struct {
	Path string `json:"path,omitempty" jsonschema:"description=An optional file path; will default to the configured org file. (./.tasks.org)"`
}

var RegenerateEmbeddings = mcp.GenericTool[RegenerateEmbeddingsInput]{
	Name: "regenerate_embeddings",
	Description: "Regenerate the vector embeddings for an org file: embeds every top-level item " +
		"via Ollama (ORG_MCP_EMBED_MODEL / ORG_MCP_OLLAMA_URL) and rewrites the sibling " +
		"<name>_embeddings.json file that vector_search reads. Run this after editing the org " +
		"file so vector_search sees new and changed items; the new embeddings are picked up " +
		"immediately, without restarting the server. The CLI equivalent is `org-mcp embed`. " +
		"Unchanged items reuse their previous vectors, so regenerating after small edits only " +
		"embeds what changed; a first generation (or after switching models) still embeds " +
		"everything. Warning: that first generation can take a long time on larger files, " +
		"and some harnesses impose timeouts on tool calls, so prefer the CLI `org-mcp embed` " +
		"for large org files. A timed-out call may still finish server-side — check the " +
		"embeddings file's timestamp before retrying. The vectors are also mirrored into the central SQLite index that search_memory reads.",
	Callback: func(ctx context.Context, input RegenerateEmbeddingsInput, options mcp.FuncOptions) (resp []any, err error) {
		filePath := options.DefaultPath
		if input.Path != "" {
			filePath = input.Path
		}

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

		embeddingsFile := strings.TrimSuffix(orgFile.Name(), ".org") + "_embeddings.json"
		if orgFile.Name() == "" {
			embeddingsFile = "embeddings.json"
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
