package tools

import (
	"fmt"
	"os"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
)

// loadEmbeddingsForFile reads vectors from the central index when enabled,
// falling back to legacy sibling sidecar files when ORG_MCP_INDEX_DB=off.
func loadEmbeddingsForFile(ix *sqlite.Index, of *orgmcp.OrgFile) (map[string]embeddings.Embedding, error) {
	if ix != nil {
		vectors, _, err := ix.LoadEmbeddings(of.Name())
		if err != nil {
			return nil, err
		}
		if len(vectors) == 0 {
			return nil, fmt.Errorf("no embeddings stored for %s; call regenerate_embeddings (or run `org-mcp embed`) to create them", of.Name())
		}
		return vectors, nil
	}
	return of.LoadEmbeddings()
}

func healStaleEmbeddingsWithStore(of *orgmcp.OrgFile, file string, ix *sqlite.Index) (int, error) {
	if os.Getenv("ORG_MCP_AUTO_EMBED") == "off" {
		return 0, nil
	}
	if ix == nil {
		return healStaleEmbeddingsSidecar(of, file)
	}
	vectors, _, err := ix.LoadEmbeddings(file)
	if err != nil {
		return 0, err
	}
	if len(vectors) == 0 {
		// Do not turn a search into a cold full embedding pass. Allow a
		// legacy sibling sidecar to migrate lazily, otherwise skip.
		if _, statErr := os.Stat(orgmcp.ExistingEmbeddingsFileName(file)); statErr != nil {
			return 0, nil
		}
	}
	stats, err := of.GenerateEmbeddingsWithStore(ix)
	if err != nil {
		return 0, fmt.Errorf("refreshing stale embeddings for %s: %w", file, err)
	}
	return stats.Generated, nil
}

func healStaleEmbeddings(of *orgmcp.OrgFile, file string) (int, error) {
	ix, err := sqlite.OpenIndex()
	if err != nil {
		return 0, err
	}
	if ix != nil {
		defer ix.Close()
		return healStaleEmbeddingsWithStore(of, file, ix)
	}
	return healStaleEmbeddingsSidecar(of, file)
}
