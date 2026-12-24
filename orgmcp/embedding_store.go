package orgmcp

import "github.com/p3rtang/org-mcp/embeddings"

// EmbeddingStore is the central vector cache implementation used by
// GenerateEmbeddingsWithStore. The SQLite index implements it so source
// directories do not need sibling *_embeddings.json sidecars. Implementations
// should return only rows for the current model/endpoint and may return empty
// maps when the file has never been embedded.
type EmbeddingStore interface {
	LoadEmbeddings(filePath string) (vectors map[string]embeddings.Embedding, hashes map[string]string, err error)
	SaveEmbeddings(filePath string, vectors map[string]embeddings.Embedding, hashes map[string]string) error
}
