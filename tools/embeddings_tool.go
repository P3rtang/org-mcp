package tools

import (
	"context"
	"strings"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/mcp"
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
		"embeddings file's timestamp before retrying.",
	Callback: func(ctx context.Context, input RegenerateEmbeddingsInput, options mcp.FuncOptions) (resp []any, err error) {
		filePath := options.DefaultPath
		if input.Path != "" {
			filePath = input.Path
		}

		orgFile, err := mcp.LoadOrgFile(ctx, filePath)
		if err != nil {
			return
		}

		stats, err := orgFile.GenerateEmbeddings()
		if err != nil {
			return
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
