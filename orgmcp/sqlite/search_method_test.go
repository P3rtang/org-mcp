package sqlite

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/orgmcp"
)

// indexSearchMethodSubject is the interface under test: Index.Search
// candidate selection and scoring under the depth1 (default, parents
// only) and node (all items, item rows only) embedding methods.
type indexSearchMethodSubject interface {
	search(t *testing.T, method string) Result
}

type liveIndexSearchMethod struct{}

func (liveIndexSearchMethod) search(t *testing.T, method string) Result {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		vectors := make([][]float64, len(request.Input))
		for i := range vectors {
			vectors[i] = []float64{1, 0}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":      request.Model,
			"embeddings": vectors,
		})
	}))
	t.Cleanup(server.Close)
	t.Setenv("ORG_MCP_OLLAMA_URL", server.URL)

	ix := openTestIndex(t)
	dir := t.TempDir()
	path := writeTestOrg(t, filepath.Join(dir, "tree.org"), "* Parent\n  :PROPERTIES:\n  :ID: 111\n  :END:\n  - child alpha\n* Leaf\n  :PROPERTIES:\n  :ID: 222\n  :END:\n")
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	of, err := orgmcp.OrgFileFromReader(context.Background(), file).Split()
	if err != nil {
		t.Fatal(err)
	}
	of.SetName(path)
	if err := ix.IndexFile(of); err != nil {
		t.Fatal(err)
	}
	vectors := map[string]embeddings.Embedding{
		"111": {0, 1},
		embeddings.MethodKey("111", embeddings.Depth1Method): {1, 0},
		"111.b0": {1, 0},
		"222":    {1, 0},
	}
	if err := ix.SaveEmbeddings(path, vectors, map[string]string{}); err != nil {
		t.Fatal(err)
	}
	result, err := ix.Search(Query{Query: "alpha", EmbeddingMethod: method})
	if err != nil {
		t.Fatalf("search method %q: %v", method, err)
	}
	return result
}

type indexSearchMethodCase struct {
	caseName        string
	method          string
	wantUIDs        []string
	wantParentScore float64
	wantCandidates  int
}

func (c indexSearchMethodCase) name() string { return c.caseName }

func (c indexSearchMethodCase) run(t *testing.T) {
	t.Helper()
	result := indexSearchMethodSubject(liveIndexSearchMethod{}).search(t, c.method)
	gotUIDs := make([]string, len(result.Hits))
	for i, hit := range result.Hits {
		gotUIDs[i] = hit.Uid
		if hit.Uid == "111" && math.Abs(hit.Score-c.wantParentScore) > 1e-9 {
			t.Errorf("parent score = %v, want %v", hit.Score, c.wantParentScore)
		}
	}
	slices.Sort(gotUIDs)
	wantUIDs := slices.Clone(c.wantUIDs)
	slices.Sort(wantUIDs)
	if !slices.Equal(gotUIDs, wantUIDs) {
		t.Errorf("hits = %v, want %v", gotUIDs, wantUIDs)
	}
	if result.Candidates != c.wantCandidates {
		t.Errorf("candidates = %d, want %d", result.Candidates, c.wantCandidates)
	}
	if result.WithEmbeddings != len(c.wantUIDs) {
		t.Errorf("with embeddings = %d, want %d", result.WithEmbeddings, len(c.wantUIDs))
	}
}

func TestIndexSearchEmbeddingMethods(t *testing.T) {
	cases := []indexSearchMethodCase{
		{
			caseName:        "default depth1 returns only actual items with children",
			method:          "",
			wantUIDs:        []string{"111"},
			wantParentScore: 1,
			wantCandidates:  1,
		},
		{
			caseName:        "explicit depth1 returns only actual items with children",
			method:          embeddings.SearchMethodDepth1,
			wantUIDs:        []string{"111"},
			wantParentScore: 1,
			wantCandidates:  1,
		},
		{
			caseName:        "node includes leaves and scores their own item rows",
			method:          embeddings.SearchMethodNode,
			wantUIDs:        []string{"111", "111.b0", "222"},
			wantParentScore: 0,
			wantCandidates:  3,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}
