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

func Generate(text []string) ([]Embedding, error) {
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
