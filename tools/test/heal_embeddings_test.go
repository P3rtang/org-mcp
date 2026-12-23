package test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/tools"
)

// healGateSubject drives vector_search; heal gating happens
// before the query is embedded, so these cases need no Ollama:
// every case asserts the embeddings file stayed byte-identical
// because healing was skipped. (The positive heal path is
// verified live against a real Ollama outside the unit suite.)
type healGateSubject interface {
	search(t *testing.T, path string)
}

type liveHealGate struct{}

func (liveHealGate) search(t *testing.T, path string) {
	t.Helper()
	// Result/error depend on whether a local Ollama happens to
	// be reachable (query embedding); the gate assertions are
	// on the embeddings file, not the search outcome.
	_, _ = tools.VectorSearch.Callback(context.Background(), tools.VectorSearchInput{
		Query: "anything",
		Path:  path,
	}, mcp.FuncOptions{})
}

type healGateCase struct {
	caseName string
	// sidecarModel/sidecarURL "" means: write a sidecar matching
	// the current model/endpoint. sidecar=false writes none.
	sidecar      bool
	sidecarModel string
	orgNewer     bool
	autoEmbed    string
}

func (c healGateCase) name() string { return c.caseName }

func TestHealEmbeddingsGatesSkip(t *testing.T) {
	cases := []healGateCase{
		{caseName: "auto embed opt out skips healing", sidecar: true, orgNewer: true, autoEmbed: "off"},
		{caseName: "missing sidecar skips healing", sidecar: false, orgNewer: true},
		{caseName: "model mismatch sidecar skips healing", sidecar: true, sidecarModel: "some-other-model", orgNewer: true},
		{caseName: "org older than embeddings skips healing", sidecar: true, orgNewer: false},
	}
	subject := healGateSubject(liveHealGate{})
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			t.Setenv("ORG_MCP_AUTO_EMBED", tc.autoEmbed)
			dir := t.TempDir()
			path := filepath.Join(dir, "tasks.org")
			org := "* TODO Old header\n  :PROPERTIES:\n  :ID: 11111111\n  :END:\n  - [ ] alpha\n"
			if err := os.WriteFile(path, []byte(org), 0o644); err != nil {
				t.Fatal(err)
			}
			embPath := path + "_embeddings.json"
			embJSON := []byte(`{"11111111":[0.1,0.2]}`)
			if err := os.WriteFile(embPath, embJSON, 0o644); err != nil {
				t.Fatal(err)
			}
			hashPath := path + "_embeddings.hashes.json"
			var hashJSON []byte
			if tc.sidecar {
				model := tc.sidecarModel
				if model == "" {
					model = embeddings.Model()
				}
				hashJSON, _ = json.Marshal(map[string]any{
					"model":      model,
					"ollama_url": embeddings.BaseURL(),
					"hashes":     map[string]string{"11111111": "stale-hash"},
				})
				if err := os.WriteFile(hashPath, hashJSON, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			now := time.Now()
			orgTime, embTime := now.Add(-time.Hour), now.Add(-2*time.Hour)
			if !tc.orgNewer {
				orgTime, embTime = embTime, orgTime
			}
			if err := os.Chtimes(path, orgTime, orgTime); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(embPath, embTime, embTime); err != nil {
				t.Fatal(err)
			}
			if tc.sidecar {
				if err := os.Chtimes(hashPath, embTime, embTime); err != nil {
					t.Fatal(err)
				}
			}

			subject.search(t, path)

			after, err := os.ReadFile(embPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(embJSON) {
				t.Errorf("embeddings file rewritten despite gated heal:\n got: %s\nwant: %s", after, embJSON)
			}
			if tc.sidecar {
				afterHash, err := os.ReadFile(hashPath)
				if err != nil {
					t.Fatal(err)
				}
				if string(afterHash) != string(hashJSON) {
					t.Errorf("hashes sidecar rewritten despite gated heal:\n got: %s\nwant: %s", afterHash, hashJSON)
				}
			}
		})
	}
}
