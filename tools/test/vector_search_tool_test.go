package test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/tools"
)

// Without an embeddings file, vector_search must say how to create one
// instead of surfacing a bare file-not-found error. This path fails before
// any embedding request, so no Ollama (or mock of one) is involved.
func TestVectorSearchMissingEmbeddingsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.org")
	if err := os.WriteFile(path, []byte("* Only header\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := tools.VectorSearch.Callback(
		context.Background(),
		tools.VectorSearchInput{Query: "anything"},
		mcp.FuncOptions{DefaultPath: path},
	)
	if err == nil {
		t.Fatal("expected an error when the embeddings file is missing, got nil")
	}
	if !strings.Contains(err.Error(), "regenerate_embeddings") {
		t.Errorf("error should point at regenerate_embeddings, got: %v", err)
	}
}
