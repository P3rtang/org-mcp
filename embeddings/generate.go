package embeddings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

// Embedding methods: how an item's text was rendered for
// embedding. ItemMethod ("item") is the item's own content;
// Depth1Method ("depth1") is an item-with-children's depth-1
// content (own line plus direct children), stored as a separate
// row keyed by uid + method so both granularities can be scored
// and max-combined at search time.
const (
	ItemMethod   = "item"
	Depth1Method = "depth1"
)

// MethodKey returns the map/storage key for a uid under a method:
// the bare uid for item embeddings, uid+method otherwise.
func MethodKey(uid, method string) string {
	if method == "" || method == ItemMethod {
		return uid
	}
	return uid + "\x00" + method
}

// SplitMethodKey splits a MethodKey back into uid and method
// (method defaults to ItemMethod for bare uids).
func SplitMethodKey(key string) (string, string) {
	if uid, method, ok := strings.Cut(key, "\x00"); ok {
		return uid, method
	}
	return key, ItemMethod
}

// SearchMethodDepth1 searches only items with children, scoring each
// by the max over its item and depth1 rows; SearchMethodNode scores
// every item's own content (item rows only). Callers choose per
// search; depth1 is the default.
const (
	SearchMethodDepth1 = "depth1"
	SearchMethodNode   = "node"
)

// ParseSearchMethod normalizes a caller-supplied embedding
// method choice; "" means the depth1 default.
func ParseSearchMethod(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", SearchMethodDepth1:
		return SearchMethodDepth1, true
	case SearchMethodNode:
		return SearchMethodNode, true
	default:
		return "", false
	}
}

// FilterBySearchMethod restricts a loaded embeddings map to the
// rows a search method scores with: node keeps item rows only,
// depth1 keeps both rows for items with children (items that have a
// depth1 row), dropping leaf item rows. Unknown modes keep everything.
func FilterBySearchMethod(loaded map[string]Embedding, method string) map[string]Embedding {
	switch method {
	case SearchMethodNode:
		filtered := make(map[string]Embedding, len(loaded))
		for key, vec := range loaded {
			if _, m := SplitMethodKey(key); m == ItemMethod {
				filtered[key] = vec
			}
		}
		return filtered
	case "", SearchMethodDepth1:
		parents := make(map[string]bool)
		for key := range loaded {
			if uid, m := SplitMethodKey(key); m == Depth1Method {
				parents[uid] = true
			}
		}
		filtered := make(map[string]Embedding, len(loaded))
		for key, vec := range loaded {
			uid, _ := SplitMethodKey(key)
			if parents[uid] {
				filtered[key] = vec
			}
		}
		return filtered
	default:
		return loaded
	}
}

// Embedding is one embedded text. It is a slice, not a fixed-size array, so
// any embedding model's dimension works (embeddinggemma is 768, bge-m3 and
// qwen3-embedding:0.6b are 1024, qwen3-embedding:4b is 2560). Vectors from
// different models are never comparable: regenerating (.tasks_embeddings.json)
// is required after switching models. Similarity guards against mismatched
// dimensions instead of panicking.
type Embedding []float64

type Response struct {
	Model             string      `json:"model"`
	Embeddings        []Embedding `json:"embeddings"`
	Total_duration    float64     `json:"total_duration"`
	Load_duration     float64     `json:"load_duration"`
	Prompt_eval_count int         `json:"prompt_eval_count"`
}

// Model is the Ollama embedding model to use, from ORG_MCP_EMBED_MODEL.
func Model() string {
	if model := os.Getenv("ORG_MCP_EMBED_MODEL"); model != "" {
		return model
	}
	return "qwen3-embedding:0.6b"
}

// BaseURL is the Ollama base URL, from ORG_MCP_OLLAMA_URL.
func BaseURL() string {
	if url := strings.TrimRight(os.Getenv("ORG_MCP_OLLAMA_URL"), "/"); url != "" {
		return url
	}
	return "http://localhost:11434"
}

// maxEmbedBatch bounds items per Ollama request: very large
// single batches (observed >~220 items) can crash the local
// runner (tokenize: connection refused). Chunking keeps large
// regenerations reliable; small inputs still make one request.
const maxEmbedBatch = 32

func Generate(text []string) ([]Embedding, error) {
	all := make([]Embedding, 0, len(text))
	for start := 0; start < len(text); start += maxEmbedBatch {
		end := min(start+maxEmbedBatch, len(text))
		batch, err := generateBatch(text[start:end])
		if err != nil {
			return nil, err
		}
		all = append(all, batch...)
	}
	return all, nil
}

func generateBatch(text []string) ([]Embedding, error) {
	body := map[string]any{
		"model": Model(),
		"input": text,
	}

	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}

	url := BaseURL() + "/api/embed"
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("embedding request to %s failed: %w", url, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("embedding request to %s failed: %s: %s", url, resp.Status, strings.TrimSpace(string(raw)))
	}

	content := Response{}
	if err := json.Unmarshal(raw, &content); err != nil {
		return nil, fmt.Errorf("decoding embedding response from %s: %w", url, err)
	}
	if len(content.Embeddings) != len(text) {
		return nil, fmt.Errorf("embedding model %q returned %d vectors for %d inputs", Model(), len(content.Embeddings), len(text))
	}

	return content.Embeddings, nil
}

func dotProduct(vec1 []float64, vec2 []float64) (product float64) {
	for i := 0; i < len(vec1) && i < len(vec2); i++ {
		product += vec1[i] * vec2[i]
	}

	return
}

func magnitude(vec []float64) (mag float64) {
	for _, val := range vec {
		mag += val * val
	}

	return
}

func Similarity(embed1 []float64, embed2 []float64) float64 {
	mag1 := magnitude(embed1)
	mag2 := magnitude(embed2)
	if mag1 == 0 || mag2 == 0 {
		return 0
	}

	return dotProduct(embed1, embed2) / (mag1 * mag2)
}
