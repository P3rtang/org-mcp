// Package rerank scores search candidates for a query with either a
// host-local Ollama chat model (default) or an HTTP reranker endpoint.
// Reranking is opt-in via ORG_MCP_RERANK=on or per-search flags/tools.
package rerank

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/p3rtang/org-mcp/embeddings"
)

const (
	defaultOllamaModel = "gemma3:4b"
	minCandidates      = 20
	maxCandidates      = 50
	defaultTimeout     = 120 * time.Second
)

// Enabled reports whether reranking should run: either the caller
// requested it or ORG_MCP_RERANK enables it by default.
func Enabled(requested bool) bool {
	if requested {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ORG_MCP_RERANK"))) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

// CandidateCount chooses how many embedding candidates to rerank: an
// explicit override wins, then ORG_MCP_RERANK_CANDIDATES, then
// max(20, 3*limit) capped at 50.
func CandidateCount(limit, override int) int {
	if override > 0 {
		return override
	}
	if raw := strings.TrimSpace(os.Getenv("ORG_MCP_RERANK_CANDIDATES")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	if limit < 1 {
		limit = 1
	}
	n := limit * 3
	if n < minCandidates {
		n = minCandidates
	}
	if n > maxCandidates {
		n = maxCandidates
	}
	return n
}

// Config controls the reranker backend. URL selects an HTTP rerank
// endpoint; when empty, Ollama's /api/chat is used with Model.
type Config struct {
	URL     string
	Model   string
	APIKey  string
	Timeout time.Duration
	// Endpoint overrides the Ollama base URL (tests).
	Endpoint string
}

// ConfigFromEnv reads ORG_MCP_RERANK_URL, ORG_MCP_RERANK_MODEL, and
// ORG_MCP_RERANK_API_KEY. Model defaults to gemma3:4b.
func ConfigFromEnv() Config {
	return Config{
		URL:    strings.TrimSpace(os.Getenv("ORG_MCP_RERANK_URL")),
		Model:  strings.TrimSpace(os.Getenv("ORG_MCP_RERANK_MODEL")),
		APIKey: strings.TrimSpace(os.Getenv("ORG_MCP_RERANK_API_KEY")),
	}
}

func (c Config) ollamaModel() string {
	if strings.TrimSpace(c.Model) != "" {
		return strings.TrimSpace(c.Model)
	}
	return defaultOllamaModel
}

func (c Config) ollamaBaseURL() string {
	if strings.TrimSpace(c.Endpoint) != "" {
		return strings.TrimRight(strings.TrimSpace(c.Endpoint), "/")
	}
	return embeddings.BaseURL()
}

// Score returns one relevance score per document, normalized to 0..1
// when the backend produces values outside that range. Higher is better.
func Score(ctx context.Context, query string, docs []string, cfg Config) ([]float64, error) {
	if len(docs) == 0 {
		return nil, nil
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var (
		scores []float64
		err    error
	)
	if strings.TrimSpace(cfg.URL) != "" {
		scores, err = scoreHTTP(ctx, cfg, query, docs)
	} else {
		scores, err = scoreOllama(ctx, cfg, query, docs)
	}
	if err != nil {
		return nil, err
	}
	if len(scores) != len(docs) {
		return nil, fmt.Errorf("reranker returned %d scores for %d candidates", len(scores), len(docs))
	}
	for _, score := range scores {
		if math.IsNaN(score) || math.IsInf(score, 0) {
			return nil, fmt.Errorf("reranker returned a non-finite score")
		}
	}
	return normalizeScores(scores), nil
}

func normalizeScores(scores []float64) []float64 {
	out := append([]float64(nil), scores...)
	minScore, maxScore := out[0], out[0]
	for _, score := range out[1:] {
		if score < minScore {
			minScore = score
		}
		if score > maxScore {
			maxScore = score
		}
	}
	if minScore >= 0 && maxScore <= 1 {
		return out
	}
	if maxScore == minScore {
		for i := range out {
			out[i] = 0
		}
		return out
	}
	for i := range out {
		out[i] = (out[i] - minScore) / (maxScore - minScore)
	}
	return out
}

func scoreOllama(ctx context.Context, cfg Config, query string, docs []string) ([]float64, error) {
	var prompt strings.Builder
	fmt.Fprintf(&prompt, "Query: %s\n\nCandidates:\n", query)
	for i, doc := range docs {
		fmt.Fprintf(&prompt, "[id=%d]\n%s\n\n", i, strings.TrimSpace(doc))
	}
	body := map[string]any{
		"model":  cfg.ollamaModel(),
		"stream": false,
		"format": "json",
		"options": map[string]any{
			"temperature": 0,
			"num_ctx":     8192,
		},
		"messages": []map[string]string{
			{
				"role":    "system",
				"content": "You are a relevance reranker for semantic search over Org/Markdown documents. Score each candidate from 0 to 100 based on how well it matches the query. Prefer candidates that directly answer or closely match the query, including exact terms and section context. Return ONLY valid JSON with this exact shape: {\"scores\":[{\"id\":0,\"score\":0}]}. Include every candidate id exactly once.",
			},
			{"role": "user", "content": prompt.String()},
		},
	}
	raw, err := postJSON(ctx, cfg.ollamaBaseURL()+"/api/chat", "", body)
	if err != nil {
		return nil, fmt.Errorf("Ollama reranker: %w", err)
	}
	var response struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, fmt.Errorf("decoding Ollama reranker response: %w", err)
	}
	if response.Error != "" {
		return nil, fmt.Errorf("Ollama reranker: %s", response.Error)
	}
	scores, err := parseLLMScores(response.Message.Content, len(docs))
	if err != nil {
		return nil, fmt.Errorf("decoding Ollama reranker scores: %w", err)
	}
	for i := range scores {
		scores[i] /= 100
	}
	return scores, nil
}

// parseLLMScores accepts the prompt's {"scores":[{"id":N,"score":X}]}
// shape plus a few common variants (numeric scores array or id-keyed
// object) so smaller local models are less brittle.
func parseLLMScores(content string, count int) ([]float64, error) {
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	type scoreEntry struct {
		ID    json.RawMessage `json:"id"`
		Score float64         `json:"score"`
	}
	var payload struct {
		Scores []scoreEntry `json:"scores"`
	}
	if err := json.Unmarshal([]byte(content), &payload); err == nil && len(payload.Scores) > 0 {
		scores := make([]float64, count)
		seen := make([]bool, count)
		for _, entry := range payload.Scores {
			id, err := parseScoreID(entry.ID)
			if err != nil {
				return nil, err
			}
			if id < 0 || id >= count {
				return nil, fmt.Errorf("reranker score id %d out of range", id)
			}
			scores[id] = entry.Score
			seen[id] = true
		}
		for id, ok := range seen {
			if !ok {
				return nil, fmt.Errorf("reranker omitted candidate id %d", id)
			}
		}
		return scores, nil
	}

	var numeric []float64
	if err := json.Unmarshal([]byte(content), &numeric); err == nil && len(numeric) == count {
		return numeric, nil
	}
	var withoutIDs struct {
		Scores []float64 `json:"scores"`
	}
	if err := json.Unmarshal([]byte(content), &withoutIDs); err == nil && len(withoutIDs.Scores) == count {
		return withoutIDs.Scores, nil
	}
	var wrappedByID struct {
		Scores map[string]float64 `json:"scores"`
	}
	if err := json.Unmarshal([]byte(content), &wrappedByID); err == nil && len(wrappedByID.Scores) == count {
		scores := make([]float64, count)
		for key, score := range wrappedByID.Scores {
			id, err := strconv.Atoi(strings.TrimSpace(key))
			if err != nil || id < 0 || id >= count {
				return nil, fmt.Errorf("invalid reranker score id %q", key)
			}
			scores[id] = score
		}
		return scores, nil
	}
	var byID map[string]float64
	if err := json.Unmarshal([]byte(content), &byID); err == nil && len(byID) == count {
		scores := make([]float64, count)
		for key, score := range byID {
			id, err := strconv.Atoi(strings.TrimSpace(key))
			if err != nil || id < 0 || id >= count {
				return nil, fmt.Errorf("invalid reranker score id %q", key)
			}
			scores[id] = score
		}
		return scores, nil
	}
	return nil, fmt.Errorf("could not parse scores from reranker response: %s", truncateForError(content))
}

func parseScoreID(raw json.RawMessage) (int, error) {
	var id int
	if err := json.Unmarshal(raw, &id); err == nil {
		return id, nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		parsed, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil {
			return 0, fmt.Errorf("invalid reranker score id %q", text)
		}
		return parsed, nil
	}
	return 0, fmt.Errorf("invalid reranker score id %s", string(raw))
}

func scoreHTTP(ctx context.Context, cfg Config, query string, docs []string) ([]float64, error) {
	body := map[string]any{
		"query":     query,
		"documents": docs,
	}
	if strings.TrimSpace(cfg.Model) != "" {
		body["model"] = strings.TrimSpace(cfg.Model)
	}
	raw, err := postJSON(ctx, cfg.URL, cfg.APIKey, body)
	if err != nil {
		return nil, fmt.Errorf("HTTP reranker: %w", err)
	}

	var results struct {
		Results []struct {
			Index          int      `json:"index"`
			RelevanceScore *float64 `json:"relevance_score"`
			Score          *float64 `json:"score"`
		} `json:"results"`
		Scores []float64 `json:"scores"`
	}
	if err := json.Unmarshal(raw, &results); err == nil {
		if len(results.Scores) == len(docs) {
			return results.Scores, nil
		}
		if len(results.Results) == len(docs) {
			scores := make([]float64, len(docs))
			seen := make([]bool, len(docs))
			for _, result := range results.Results {
				if result.Index < 0 || result.Index >= len(docs) {
					return nil, fmt.Errorf("HTTP reranker index %d out of range", result.Index)
				}
				score := 0.0
				switch {
				case result.RelevanceScore != nil:
					score = *result.RelevanceScore
				case result.Score != nil:
					score = *result.Score
				default:
					return nil, fmt.Errorf("HTTP reranker result %d missing score", result.Index)
				}
				scores[result.Index] = score
				seen[result.Index] = true
			}
			for i, ok := range seen {
				if !ok {
					return nil, fmt.Errorf("HTTP reranker omitted candidate index %d", i)
				}
			}
			return scores, nil
		}
	}
	var scores []float64
	if err := json.Unmarshal(raw, &scores); err == nil && len(scores) == len(docs) {
		return scores, nil
	}
	return nil, fmt.Errorf("could not parse HTTP reranker response")
}

func truncateForError(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	const limit = 300
	if len(text) <= limit {
		return text
	}
	return text[:limit] + "…"
}

func postJSON(ctx context.Context, url, apiKey string, payload any) ([]byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := strings.TrimSpace(string(raw))
		if len(detail) > 500 {
			detail = detail[:500] + "…"
		}
		if detail == "" {
			return nil, fmt.Errorf("endpoint returned %s", resp.Status)
		}
		return nil, fmt.Errorf("endpoint returned %s: %s", resp.Status, detail)
	}
	return raw, nil
}
