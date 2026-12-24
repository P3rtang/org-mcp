package rerank

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/mcp"
)

// rerankSubject is the interface under test: Score with a stub Ollama or
// HTTP reranker endpoint.
type rerankSubject interface {
	score(query string, docs []string, cfg Config) ([]float64, error)
}

type liveRerank struct{}

func (liveRerank) score(query string, docs []string, cfg Config) ([]float64, error) {
	return Score(context.Background(), query, docs, cfg)
}

type rerankCase struct {
	caseName string
	handler  func(t *testing.T, w http.ResponseWriter, r *http.Request)
	useHTTP  bool
	docs     []string
	want     []float64
	wantErr  bool
}

func (c rerankCase) name() string { return c.caseName }

func (c rerankCase) run(t *testing.T) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.handler(t, w, r)
	}))
	t.Cleanup(server.Close)
	cfg := Config{Endpoint: server.URL}
	if c.useHTTP {
		cfg = Config{URL: server.URL}
	}
	got, err := rerankSubject(liveRerank{}).score("parsing headers", c.docs, cfg)
	if c.wantErr {
		if err == nil {
			t.Fatal("expected rerank error")
		}
		return
	}
	if err != nil {
		t.Fatalf("rerank: %v", err)
	}
	if !reflect.DeepEqual(got, c.want) {
		t.Errorf("scores = %v, want %v", got, c.want)
	}
}

func TestRerankScore(t *testing.T) {
	ollamaResponse := func(content string) func(*testing.T, http.ResponseWriter, *http.Request) {
		return func(t *testing.T, w http.ResponseWriter, r *http.Request) {
			t.Helper()
			if r.URL.Path != "/api/chat" {
				t.Errorf("path = %q, want /api/chat", r.URL.Path)
			}
			var request struct {
				Model    string `json:"model"`
				Stream   bool   `json:"stream"`
				Options  map[string]any
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatal(err)
			}
			if request.Model != defaultOllamaModel || request.Stream || request.Options["num_ctx"] != float64(8192) {
				t.Errorf("unexpected request: %+v", request)
			}
			if len(request.Messages) != 2 || !strings.Contains(request.Messages[1].Content, "[id=1]") {
				t.Errorf("candidate prompt missing: %+v", request.Messages)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"message": map[string]string{"content": content},
			})
		}
	}
	fixed := func(body string) func(*testing.T, http.ResponseWriter, *http.Request) {
		return func(_ *testing.T, w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(body))
		}
	}

	cases := []rerankCase{
		{
			caseName: "ollama JSON scores map by id and normalize 0-100",
			handler:  ollamaResponse(`{"scores":[{"id":0,"score":20},{"id":1,"score":90},{"id":2,"score":50}]}`),
			docs:     []string{"doc a", "doc b", "doc c"},
			want:     []float64{0.2, 0.9, 0.5},
		},
		{
			caseName: "ollama fenced JSON scores parse",
			handler:  ollamaResponse("```json\n{\"scores\":[{\"id\":\"0\",\"score\":10},{\"id\":\"1\",\"score\":100}]}\n```"),
			docs:     []string{"doc a", "doc b"},
			want:     []float64{0.1, 1},
		},
		{
			caseName: "ollama nested scores map parse",
			handler:  ollamaResponse(`{"scores":{"0":20,"1":90}}`),
			docs:     []string{"doc a", "doc b"},
			want:     []float64{0.2, 0.9},
		},
		{
			// Local LLMs routinely omit candidates they judge
			// irrelevant; omitted ids score 0 instead of
			// failing the whole rerank.
			caseName: "ollama omitted candidate id scores zero",
			handler:  ollamaResponse(`{"scores":[{"id":0,"score":100}]}`),
			docs:     []string{"doc a", "doc b"},
			want:     []float64{1, 0},
		},
		{
			caseName: "ollama duplicate and out-of-range ids tolerated",
			handler:  ollamaResponse(`{"scores":[{"id":0,"score":80},{"id":0,"score":60},{"id":7,"score":99},{"id":2,"score":40}]}`),
			docs:     []string{"doc a", "doc b", "doc c"},
			want:     []float64{0.6, 0, 0.4},
		},
		{
			caseName: "HTTP sparse results score omitted indexes zero",
			useHTTP:  true,
			handler:  fixed(`{"results":[{"index":2,"relevance_score":0.9},{"index":9,"relevance_score":0.5}]}`),
			docs:     []string{"doc a", "doc b", "doc c"},
			want:     []float64{0, 0, 0.9},
		},
		{
			caseName: "HTTP endpoint results map indices",
			useHTTP:  true,
			handler:  fixed(`{"results":[{"index":2,"relevance_score":0.9},{"index":0,"relevance_score":0.1},{"index":1,"relevance_score":0.5}]}`),
			docs:     []string{"doc a", "doc b", "doc c"},
			want:     []float64{0.1, 0.5, 0.9},
		},
		{
			caseName: "HTTP endpoint scores array normalizes out-of-range logits",
			useHTTP:  true,
			handler:  fixed(`{"scores":[10,20,30]}`),
			docs:     []string{"doc a", "doc b", "doc c"},
			want:     []float64{0, 0.5, 1},
		},
		{
			caseName: "HTTP endpoint failure reports error",
			useHTTP:  true,
			handler: func(_ *testing.T, w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "backend unavailable", http.StatusBadGateway)
			},
			docs:    []string{"doc a"},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}

type rerankConfigCase struct {
	caseName    string
	env         map[string]string
	dotEnv      string
	requested   bool
	limit       int
	override    int
	wantEnabled bool
	wantCount   int
	wantConfig  Config
}

func (c rerankConfigCase) name() string { return c.caseName }

func (c rerankConfigCase) run(t *testing.T) {
	t.Helper()
	keys := []string{"ORG_MCP_RERANK", "ORG_MCP_RERANK_MODEL", "ORG_MCP_RERANK_URL", "ORG_MCP_RERANK_API_KEY", "ORG_MCP_RERANK_CANDIDATES"}
	for _, key := range keys {
		old, ok := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if ok {
				_ = os.Setenv(key, old)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
	if c.dotEnv != "" {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(c.dotEnv), 0o644); err != nil {
			t.Fatal(err)
		}
		mcp.LoadDotEnvFile(dir)
	}
	for key, value := range c.env {
		t.Setenv(key, value)
	}
	if got := Enabled(c.requested); got != c.wantEnabled {
		t.Errorf("Enabled(%v) = %v, want %v", c.requested, got, c.wantEnabled)
	}
	if got := CandidateCount(c.limit, c.override); got != c.wantCount {
		t.Errorf("CandidateCount(%d, %d) = %d, want %d", c.limit, c.override, got, c.wantCount)
	}
	if got := ConfigFromEnv(); got != c.wantConfig {
		t.Errorf("ConfigFromEnv() = %+v, want %+v", got, c.wantConfig)
	}
}

func TestRerankConfigFromEnv(t *testing.T) {
	cases := []rerankConfigCase{
		{
			caseName:    "defaults rerank off and load from .env",
			dotEnv:      "ORG_MCP_RERANK=on\nORG_MCP_RERANK_MODEL=gemma3:12b\nORG_MCP_RERANK_URL=http://127.0.0.1:9000/rerank\nORG_MCP_RERANK_API_KEY=secret\nORG_MCP_RERANK_CANDIDATES=12\n",
			limit:       10,
			wantEnabled: true,
			wantCount:   12,
			wantConfig: Config{
				URL:    "http://127.0.0.1:9000/rerank",
				Model:  "gemma3:12b",
				APIKey: "secret",
			},
		},
		{
			caseName:    "explicit request enables and override wins",
			env:         map[string]string{"ORG_MCP_RERANK_CANDIDATES": "7"},
			requested:   true,
			limit:       3,
			override:    4,
			wantEnabled: true,
			wantCount:   4,
			wantConfig:  Config{},
		},
		{
			caseName:    "default candidate count has floor and cap",
			limit:       2,
			wantCount:   20,
			wantEnabled: false,
			wantConfig:  Config{},
		},
		{
			caseName:    "large limit candidate count is capped",
			limit:       80,
			wantCount:   50,
			wantEnabled: false,
			wantConfig:  Config{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}
