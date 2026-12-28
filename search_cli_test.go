package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
	"github.com/p3rtang/org-mcp/tools"
)

// searchCLISubject is the interface under test: the stateless
// CLI search/embed entry points, driven with explicit path lists
// and captured stdout/stderr.
type searchCLISubject interface {
	search(t *testing.T, workspace string, opts searchCLIOptions) (stdout, stderr string, err error)
	embed(t *testing.T, workspace string, entries []string, asJSON bool) (stdout, stderr string, err error)
}

type liveSearchCLI struct{}

type searchCLIOptions struct {
	query            string
	paths            []string
	pathsFrom        string
	stdin            string
	limit            int
	format           string
	embeddingMethod  string
	rerank           bool
	rerankCandidates int
}

func (liveSearchCLI) search(t *testing.T, workspace string, opts searchCLIOptions) (string, string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	err := runSearchCLIWithOptions(
		context.Background(),
		opts.query,
		opts.paths,
		opts.pathsFrom,
		opts.limit,
		workspace,
		opts.format,
		opts.embeddingMethod,
		tools.SearchOptions{Rerank: opts.rerank, RerankCandidates: opts.rerankCandidates},
		strings.NewReader(opts.stdin),
		&stdout,
		&stderr,
	)
	return stdout.String(), stderr.String(), err
}

func (liveSearchCLI) embed(t *testing.T, workspace string, entries []string, asJSON bool) (string, string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	err := runEmbedCLI(context.Background(), entries, workspace, asJSON, &stdout, &stderr)
	return stdout.String(), stderr.String(), err
}

func stubEmbeddingServer(t *testing.T) *httptest.Server {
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
		for i, input := range request.Input {
			if strings.Contains(strings.ToLower(input), "alpha") {
				vectors[i] = []float64{1, 0}
			} else {
				vectors[i] = []float64{0, 1}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":      request.Model,
			"embeddings": vectors,
		})
	}))
	t.Cleanup(server.Close)
	t.Setenv("ORG_MCP_OLLAMA_URL", server.URL)
	return server
}

func writeEmbeddingsForFile(t *testing.T, path string, vector func(string) []float64) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), path, bytes.NewReader(content)).Split()
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	loaded := map[string][]float64{}
	for _, item := range of.ChildrenRec(-1) {
		loaded[item.Uid().String()] = vector(item.TypeName() + ":" + item.Preview(-1))
	}
	raw, err := json.Marshal(loaded)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orgmcp.EmbeddingsFileNameFor(path), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func prepareRankingWorkspace(t *testing.T, workspace string) {
	t.Helper()
	markdownPath := filepath.Join(workspace, "alpha.md")
	orgPath := filepath.Join(workspace, "beta.org")
	markdownSource := "# Alpha header <!-- ID: alpha1 -->\n\nIntro alpha.\n\n| Name | Value |\n| --- | --- |\n| a | 1 |\n"
	orgSource := "* Beta\n  :PROPERTIES:\n  :ID: beta1\n  :END:\n  Beta body\n"
	if err := os.WriteFile(markdownPath, []byte(markdownSource), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orgPath, []byte(orgSource), 0o644); err != nil {
		t.Fatal(err)
	}
	writeEmbeddingsForFile(t, markdownPath, func(_ string) []float64 { return []float64{1, 0} })
	writeEmbeddingsForFile(t, orgPath, func(_ string) []float64 { return []float64{0, 1} })
}

func prepareSingleMarkdownWorkspace(t *testing.T, workspace, source string) string {
	t.Helper()
	path := filepath.Join(workspace, "alpha.md")
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	writeEmbeddingsForFile(t, path, func(_ string) []float64 { return []float64{1, 0} })
	return path
}

func prepareEmbeddingMethodWorkspace(t *testing.T, workspace string) string {
	t.Helper()
	path := filepath.Join(workspace, "parent.md")
	source := "# Parent <!-- ID: p1 -->\n\nChild alpha.\n"
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), path, strings.NewReader(source)).Split()
	if err != nil {
		t.Fatal(err)
	}
	loaded := map[string][]float64{}
	for _, item := range of.ChildrenRec(-1) {
		if _, isHeader := item.(*orgmcp.Header); isHeader {
			loaded["p1"] = []float64{0, 1}
			loaded[embeddings.MethodKey("p1", embeddings.Depth1Method)] = []float64{1, 0}
		} else {
			loaded[item.Uid().String()] = []float64{0, 1}
		}
	}
	raw, err := json.Marshal(loaded)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orgmcp.EmbeddingsFileNameFor(path), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func decodeSearchResponse(t *testing.T, stdout string) tools.SearchResponse {
	t.Helper()
	var response tools.SearchResponse
	if err := json.Unmarshal([]byte(stdout), &response); err != nil {
		t.Fatalf("decode JSON output: %v\n%s", err, stdout)
	}
	return response
}

type searchCLIOutputCase struct {
	caseName        string
	format          string
	embeddingMethod string
	setup           func(t *testing.T, workspace string) searchCLIOptions
	verify          func(t *testing.T, workspace, stdout, stderr string, err error)
}

func (c searchCLIOutputCase) name() string { return c.caseName }

func (c searchCLIOutputCase) run(t *testing.T) {
	t.Helper()
	stubEmbeddingServer(t)
	t.Setenv("ORG_MCP_INDEX_DB", "off")
	workspace := t.TempDir()
	opts := c.setup(t, workspace)
	opts.format = c.format
	opts.embeddingMethod = c.embeddingMethod
	stdout, stderr, err := searchCLISubject(liveSearchCLI{}).search(t, workspace, opts)
	c.verify(t, workspace, stdout, stderr, err)
}

func verifySearchJSONContract(t *testing.T, workspace, stdout, stderr string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("runSearchCLI: %v", err)
	}
	if stderr != "" {
		t.Errorf("JSON mode wrote to stderr: %s", stderr)
	}
	response := decodeSearchResponse(t, stdout)
	if response.Version != tools.SearchResponseVersion {
		t.Errorf("version = %d, want %d", response.Version, tools.SearchResponseVersion)
	}
	if response.Query != "alpha question" {
		t.Errorf("query = %q", response.Query)
	}
	if len(response.Results) == 0 {
		t.Fatal("expected results")
	}
	markdownPath := filepath.Join(workspace, "alpha.md")
	orgPath := filepath.Join(workspace, "beta.org")
	first := response.Results[0]
	if first.File != markdownPath || first.RelativePath != "alpha.md" {
		t.Errorf("first file/relative path = %q/%q, want %q/alpha.md", first.File, first.RelativePath, markdownPath)
	}
	if first.Line != 1 || first.UID != "alpha1" || first.Kind != "header" {
		t.Errorf("first line/uid/kind = %d/%q/%q, want 1/alpha1/header", first.Line, first.UID, first.Kind)
	}
	if first.Score <= 0 {
		t.Errorf("header score = %v, want > 0", first.Score)
	}
	if first.Preview != "Alpha header" {
		t.Errorf("preview = %q", first.Preview)
	}
	if !strings.Contains(first.Snippet, "alpha1") {
		t.Errorf("snippet missing content: %q", first.Snippet)
	}
	if len(response.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", response.Warnings)
	}
	last := response.Results[len(response.Results)-1]
	if last.File != orgPath || last.RelativePath != "beta.org" {
		t.Errorf("last result = %+v, want beta.org", last)
	}
	linesByKind := map[string]int{}
	for _, result := range response.Results {
		if result.File == markdownPath {
			linesByKind[result.Kind] = result.Line
		}
	}
	if linesByKind["text"] != 3 || linesByKind["table"] != 5 {
		t.Errorf("markdown source lines by kind = %v, want text=3 table=5", linesByKind)
	}
}

func verifySearchQuickfix(t *testing.T, workspace, stdout, stderr string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("runSearchCLI quickfix: %v", err)
	}
	path := filepath.Join(workspace, "alpha.md")
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 2 {
		t.Fatalf("quickfix lines = %q, want 2", stdout)
	}
	expectedPrefix := filepath.ToSlash(path) + ":1:"
	if !strings.HasPrefix(lines[0], expectedPrefix) {
		t.Errorf("quickfix line = %q, want prefix %q", lines[0], expectedPrefix)
	}
	if !strings.Contains(lines[0], "1.0000 [header] Alpha header") {
		t.Errorf("quickfix message missing score/kind/preview: %q", lines[0])
	}
	if !strings.HasPrefix(lines[1], filepath.ToSlash(path)+":3:") {
		t.Errorf("quickfix body line = %q, want line 3", lines[1])
	}
	if stderr != "" {
		t.Errorf("unexpected quickfix stderr: %s", stderr)
	}
}

func verifySearchMissingEmbeddingsJSON(t *testing.T, _ string, stdout, _ string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("runSearchCLI missing embeddings: %v", err)
	}
	response := decodeSearchResponse(t, stdout)
	if response.Results == nil || len(response.Results) != 0 {
		t.Errorf("results = %#v, want empty non-nil slice", response.Results)
	}
	if len(response.Warnings) == 0 || !strings.Contains(strings.Join(response.Warnings, "\n"), "embed") {
		t.Errorf("missing-embeddings warning absent: %v", response.Warnings)
	}
}

func setupDirectoryWithInvalidFiles(t *testing.T, workspace string) searchCLIOptions {
	t.Helper()
	prepareSingleMarkdownWorkspace(t, workspace, "# Good header <!-- ID: good1 -->\n\nAlpha content.\n")
	for _, name := range []string{"duplicate_one.md", "duplicate_two.md"} {
		source := "# A <!-- ID: 55555555 -->\n\n# B <!-- ID: 55555555 -->\n"
		if err := os.WriteFile(filepath.Join(workspace, name), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return searchCLIOptions{query: "alpha", paths: []string{workspace}, limit: 10}
}

func verifyDirectoryWithInvalidFiles(t *testing.T, _ string, stdout, _ string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("directory search should continue past invalid files: %v", err)
	}
	response := decodeSearchResponse(t, stdout)
	if len(response.Results) == 0 {
		t.Fatal("valid file results missing after skipped invalid files")
	}
	foundGood := false
	for _, result := range response.Results {
		if result.RelativePath == "alpha.md" {
			foundGood = true
			break
		}
	}
	if !foundGood {
		t.Errorf("valid file missing from results: %+v", response.Results)
	}
	if len(response.Warnings) != 2 {
		t.Fatalf("warnings = %v, want 2 skipped-file warnings", response.Warnings)
	}
	for _, warning := range response.Warnings {
		if !strings.HasPrefix(warning, "Skipped ") ||
			!strings.Contains(warning, "(continuing with remaining files)") ||
			strings.Contains(warning, "ERROR |") ||
			strings.Contains(warning, "*orgmcp.") {
			t.Errorf("unfriendly skipped-file warning: %q", warning)
		}
	}
}

func verifySearchMissingEmbeddingsTable(t *testing.T, _ string, stdout, stderr string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("runSearchCLI table: %v", err)
	}
	if !strings.Contains(stdout, "SCORE") {
		t.Errorf("table output missing header:\n%s", stdout)
	}
	if !strings.Contains(stderr, "Warning:") {
		t.Errorf("table mode missing warning on stderr: %q", stderr)
	}
}

func TestSearchCLIOutputFormats(t *testing.T) {
	cases := []searchCLIOutputCase{
		{
			caseName:        "json returns ranked contract with source lines and relative paths",
			format:          searchFormatJSON,
			embeddingMethod: "node",
			setup: func(t *testing.T, workspace string) searchCLIOptions {
				prepareRankingWorkspace(t, workspace)
				return searchCLIOptions{
					query:     "alpha question",
					pathsFrom: "-",
					stdin:     "alpha.md\nbeta.org\n",
					limit:     10,
				}
			},
			verify: verifySearchJSONContract,
		},
		{
			caseName:        "quickfix emits absolute file line score kind and preview",
			format:          searchFormatQuickfix,
			embeddingMethod: "node",
			setup: func(t *testing.T, workspace string) searchCLIOptions {
				prepareSingleMarkdownWorkspace(t, workspace, "# Alpha header <!-- ID: alpha1 -->\n\nAlpha body.\n")
				return searchCLIOptions{query: "alpha", paths: []string{"alpha.md"}, limit: 10}
			},
			verify: verifySearchQuickfix,
		},
		{
			caseName: "json reports missing embeddings as warnings with empty results",
			format:   searchFormatJSON,
			setup: func(t *testing.T, workspace string) searchCLIOptions {
				if err := os.WriteFile(filepath.Join(workspace, "missing.md"), []byte("# Task <!-- ID: task1 -->\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				return searchCLIOptions{query: "anything", paths: []string{"missing.md"}, limit: 10}
			},
			verify: verifySearchMissingEmbeddingsJSON,
		},
		{
			caseName: "table prints score header and sends warnings to stderr",
			format:   searchFormatTable,
			setup: func(t *testing.T, workspace string) searchCLIOptions {
				if err := os.WriteFile(filepath.Join(workspace, "missing.md"), []byte("# Task <!-- ID: task1 -->\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				return searchCLIOptions{query: "anything", paths: []string{"missing.md"}, limit: 10}
			},
			verify: verifySearchMissingEmbeddingsTable,
		},
		{
			caseName: "directory search skips invalid duplicate-id files and continues",
			format:   searchFormatJSON,
			setup:    setupDirectoryWithInvalidFiles,
			verify:   verifyDirectoryWithInvalidFiles,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}

type searchCLIValidationCase struct {
	caseName        string
	paths           []string
	pathsFrom       string
	stdin           string
	format          string
	embeddingMethod string
	wantErr         bool
}

func (c searchCLIValidationCase) name() string { return c.caseName }

func (c searchCLIValidationCase) run(t *testing.T) {
	t.Helper()
	_, _, err := searchCLISubject(liveSearchCLI{}).search(t, t.TempDir(), searchCLIOptions{
		query:           "query",
		paths:           c.paths,
		pathsFrom:       c.pathsFrom,
		stdin:           c.stdin,
		limit:           10,
		format:          c.format,
		embeddingMethod: c.embeddingMethod,
	})
	if c.wantErr && err == nil {
		t.Fatal("expected search error")
	}
	if !c.wantErr && err != nil {
		t.Fatalf("unexpected search error: %v", err)
	}
}

func TestSearchCLIValidation(t *testing.T) {
	cases := []searchCLIValidationCase{
		{caseName: "no path flags errors", format: searchFormatTable, wantErr: true},
		{caseName: "empty stdin path list errors", pathsFrom: "-", stdin: "", format: searchFormatTable, wantErr: true},
		{caseName: "invalid output format errors", paths: []string{"a.md"}, format: "bogus", wantErr: true},
		{caseName: "invalid embedding method errors", paths: []string{"a.md"}, format: searchFormatTable, embeddingMethod: "bogus", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}

type searchCLIEmbeddingMethodCase struct {
	caseName        string
	embeddingMethod string
	minScore        float64
	maxScore        float64
	wantLeaves      bool
}

func (c searchCLIEmbeddingMethodCase) name() string { return c.caseName }

func (c searchCLIEmbeddingMethodCase) run(t *testing.T) {
	t.Helper()
	stubEmbeddingServer(t)
	t.Setenv("ORG_MCP_INDEX_DB", "off")
	workspace := t.TempDir()
	prepareEmbeddingMethodWorkspace(t, workspace)
	stdout, _, err := searchCLISubject(liveSearchCLI{}).search(t, workspace, searchCLIOptions{
		query:           "alpha",
		paths:           []string{"parent.md"},
		limit:           10,
		format:          searchFormatJSON,
		embeddingMethod: c.embeddingMethod,
	})
	if err != nil {
		t.Fatalf("search method %q: %v", c.embeddingMethod, err)
	}
	response := decodeSearchResponse(t, stdout)
	foundParent := false
	leafCount := 0
	for _, result := range response.Results {
		if result.UID == "p1" {
			foundParent = true
			if result.Score < c.minScore || result.Score > c.maxScore {
				t.Errorf("header score = %v, want in [%v, %v]", result.Score, c.minScore, c.maxScore)
			}
			continue
		}
		leafCount++
	}
	if !foundParent {
		t.Fatalf("header p1 missing from method %q results", c.embeddingMethod)
	}
	if c.wantLeaves && leafCount == 0 {
		t.Errorf("method %q should include leaf items, got only %+v", c.embeddingMethod, response.Results)
	}
	if !c.wantLeaves && leafCount != 0 {
		t.Errorf("method %q should return only items with children, got %d leaf results: %+v", c.embeddingMethod, leafCount, response.Results)
	}
}

func TestSearchCLIEmbeddingMethods(t *testing.T) {
	cases := []searchCLIEmbeddingMethodCase{
		{caseName: "depth1 returns only items with children and combines context row", embeddingMethod: "depth1", minScore: 0.99, maxScore: 1.01},
		{caseName: "node includes leaves and excludes depth1 context row", embeddingMethod: "node", minScore: -0.01, maxScore: 0.01, wantLeaves: true},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}

type searchCLIRerankCase struct {
	caseName      string
	handler       func(http.ResponseWriter, *http.Request)
	wantFirstUID  string
	wantSecondUID string
	wantWarning   string
	wantReranked  bool
}

func (c searchCLIRerankCase) name() string { return c.caseName }

func (c searchCLIRerankCase) run(t *testing.T) {
	t.Helper()
	stubEmbeddingServer(t)
	t.Setenv("ORG_MCP_INDEX_DB", "off")
	workspace := t.TempDir()
	opts := prepareRerankWorkspace(t, workspace)
	opts.format = searchFormatJSON
	opts.rerank = true
	rerankServer := httptest.NewServer(http.HandlerFunc(c.handler))
	t.Cleanup(rerankServer.Close)
	t.Setenv("ORG_MCP_RERANK_URL", rerankServer.URL)
	stdout, _, err := searchCLISubject(liveSearchCLI{}).search(t, workspace, opts)
	if err != nil {
		t.Fatalf("rerank search: %v", err)
	}
	response := decodeSearchResponse(t, stdout)
	if len(response.Results) < 2 {
		t.Fatalf("results = %+v, want at least 2", response.Results)
	}
	if response.Results[0].UID != c.wantFirstUID || response.Results[1].UID != c.wantSecondUID {
		t.Errorf("order = %q,%q, want %q,%q", response.Results[0].UID, response.Results[1].UID, c.wantFirstUID, c.wantSecondUID)
	}
	if c.wantWarning != "" {
		if !strings.Contains(strings.Join(response.Warnings, "\n"), c.wantWarning) {
			t.Errorf("warnings = %v, want %q", response.Warnings, c.wantWarning)
		}
	} else if len(response.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", response.Warnings)
	}
	if response.Reranked != c.wantReranked {
		t.Errorf("reranked = %v, want %v", response.Reranked, c.wantReranked)
	}
	if c.wantReranked && (response.Results[0].Score == 0.9 || response.Results[1].Score == 0.1) {
		t.Errorf("rerank scores leaked into displayed vector scores: %v, %v", response.Results[0].Score, response.Results[1].Score)
	}
}

func prepareRerankWorkspace(t *testing.T, workspace string) searchCLIOptions {
	t.Helper()
	path := filepath.Join(workspace, "rerank.md")
	source := "# Parent One <!-- ID: p1 -->\n\nAlpha child one.\n\n# Parent Two <!-- ID: p2 -->\n\nAlpha child two.\n"
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), path, strings.NewReader(source)).Split()
	if err != nil {
		t.Fatal(err)
	}
	loaded := map[string][]float64{}
	for _, item := range of.ChildrenRec(-1) {
		uid := item.Uid().String()
		switch item.TypeName() {
		case "header":
			if uid == "p1" {
				loaded[uid] = []float64{1, 0}
				loaded[embeddings.MethodKey(uid, embeddings.Depth1Method)] = []float64{1, 0}
			} else {
				loaded[uid] = []float64{0, 1}
				loaded[embeddings.MethodKey(uid, embeddings.Depth1Method)] = []float64{0.5, 0.5}
			}
		default:
			loaded[uid] = []float64{0, 1}
		}
	}
	raw, err := json.Marshal(loaded)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orgmcp.EmbeddingsFileNameFor(path), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return searchCLIOptions{query: "alpha", paths: []string{"rerank.md"}, limit: 2}
}

func TestSearchCLIRerank(t *testing.T) {
	cases := []searchCLIRerankCase{
		{
			caseName: "HTTP reranker reorders candidates and preserves vector score",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"results": []map[string]any{
						{"index": 0, "relevance_score": 0.1},
						{"index": 1, "relevance_score": 0.9},
					},
				})
			},
			wantFirstUID:  "p2",
			wantSecondUID: "p1",
			wantReranked:  true,
		},
		{
			caseName: "reranker failure warns and falls back to embedding order",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "unavailable", http.StatusBadGateway)
			},
			wantFirstUID:  "p1",
			wantSecondUID: "p2",
			wantWarning:   "Rerank failed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}

type parsePathListCase struct {
	caseName string
	input    string
	want     []string
	wantErr  bool
}

func (c parsePathListCase) name() string { return c.caseName }

func (c parsePathListCase) run(t *testing.T) {
	t.Helper()
	got, err := parsePathList([]byte(c.input))
	if c.wantErr {
		if err == nil {
			t.Fatal("expected parse error")
		}
		return
	}
	if err != nil {
		t.Fatalf("parsePathList: %v", err)
	}
	if !slices.Equal(got, c.want) {
		t.Errorf("parsePathList = %v, want %v", got, c.want)
	}
}

func TestParsePathList(t *testing.T) {
	cases := []parsePathListCase{
		{caseName: "newline and CRLF paths trimmed with blanks ignored", input: "\n a.md \r\n b.org \n", want: []string{"a.md", "b.org"}},
		{caseName: "JSON string array is accepted", input: `["c.md", "d.markdown"]`, want: []string{"c.md", "d.markdown"}},
		{caseName: "empty input returns no paths", input: " \n ", want: nil},
		{caseName: "invalid JSON array errors", input: `["unterminated"`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}

type embedCLICase struct {
	caseName string
	useIndex bool
	setup    func(t *testing.T, workspace string) []string
	wantErr  bool
	verify   func(t *testing.T, workspace, stdout, stderr string)
}

func (c embedCLICase) name() string { return c.caseName }

func (c embedCLICase) run(t *testing.T) {
	t.Helper()
	stubEmbeddingServer(t)
	workspace := t.TempDir()
	if c.useIndex {
		t.Setenv("ORG_MCP_INDEX_DB", filepath.Join(workspace, "index.sqlite"))
	} else {
		t.Setenv("ORG_MCP_INDEX_DB", "off")
	}
	entries := c.setup(t, workspace)
	stdout, stderr, err := searchCLISubject(liveSearchCLI{}).embed(t, workspace, entries, true)
	if c.wantErr {
		if err == nil {
			t.Fatal("expected embed error")
		}
		return
	}
	if err != nil {
		t.Fatalf("runEmbedCLI: %v", err)
	}
	if c.verify != nil {
		c.verify(t, workspace, stdout, stderr)
	}
}

func verifyEmbedCLIJSON(t *testing.T, workspace, stdout, stderr string) {
	t.Helper()
	var response EmbedResponse
	if err := json.Unmarshal([]byte(stdout), &response); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, stdout)
	}
	if response.Version != EmbedResponseVersion || len(response.Files) != 2 {
		t.Fatalf("embed response = %+v", response)
	}
	if len(response.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", response.Warnings)
	}
	mdPath := filepath.Join(workspace, "notes.md")
	orgPath := filepath.Join(workspace, "tasks.org")
	for _, source := range []string{mdPath, orgPath} {
		if _, err := os.Stat(orgmcp.EmbeddingsFileNameFor(source)); err != nil {
			t.Errorf("embeddings sidecar missing for %s: %v", source, err)
		}
		if _, err := os.Stat(orgmcp.EmbeddingsHashesFileNameFor(source)); err != nil {
			t.Errorf("hashes sidecar missing for %s: %v", source, err)
		}
	}
	if content, _ := os.ReadFile(mdPath); string(content) != "# Notes <!-- ID: notes1 -->\n\nAlpha body.\n" {
		t.Errorf("embed modified Markdown source:\n%s", content)
	}
	if stderr != "" {
		t.Errorf("unexpected stderr: %s", stderr)
	}
}

func prepareEmbedCLIWorkspace(t *testing.T, workspace string) []string {
	t.Helper()
	mdPath := filepath.Join(workspace, "notes.md")
	orgPath := filepath.Join(workspace, "tasks.org")
	if err := os.WriteFile(mdPath, []byte("# Notes <!-- ID: notes1 -->\n\nAlpha body.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orgPath, []byte("* Task\n  :PROPERTIES:\n  :ID: task1\n  :END:\n  Beta body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return []string{"notes.md", "tasks.org"}
}

func verifyEmbedCLICentralStore(t *testing.T, workspace, stdout, stderr string) {
	t.Helper()
	var response EmbedResponse
	if err := json.Unmarshal([]byte(stdout), &response); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, stdout)
	}
	if response.Version != EmbedResponseVersion || len(response.Files) != 2 {
		t.Fatalf("embed response = %+v", response)
	}
	if len(response.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", response.Warnings)
	}
	if response.Files[0].EmbeddingsFile != filepath.Join(workspace, "index.sqlite") {
		t.Errorf("embeddings_file = %q, want central index path", response.Files[0].EmbeddingsFile)
	}
	for _, source := range []string{filepath.Join(workspace, "notes.md"), filepath.Join(workspace, "tasks.org")} {
		if _, err := os.Stat(orgmcp.EmbeddingsFileNameFor(source)); !os.IsNotExist(err) {
			t.Errorf("sibling embeddings sidecar unexpectedly created for %s", source)
		}
		if _, err := os.Stat(orgmcp.EmbeddingsHashesFileNameFor(source)); !os.IsNotExist(err) {
			t.Errorf("sibling hashes sidecar unexpectedly created for %s", source)
		}
	}
	ix, err := sqlite.OpenIndex()
	if err != nil {
		t.Fatal(err)
	}
	defer ix.Close()
	vectors, hashes, err := ix.LoadEmbeddings(filepath.Join(workspace, "notes.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(vectors) == 0 || len(vectors) != len(hashes) {
		t.Errorf("central vectors/hashes = %d/%d, want matching non-empty", len(vectors), len(hashes))
	}
	searchStdout, searchStderr, searchErr := searchCLISubject(liveSearchCLI{}).search(t, workspace, searchCLIOptions{
		query: "alpha", paths: []string{"notes.md"}, limit: 10, format: searchFormatJSON,
	})
	if searchErr != nil {
		t.Fatalf("central search: %v", searchErr)
	}
	if searchStderr != "" {
		t.Errorf("central search stderr: %s", searchStderr)
	}
	searchResponse := decodeSearchResponse(t, searchStdout)
	if len(searchResponse.Results) == 0 || len(searchResponse.Warnings) != 0 {
		t.Errorf("central search results/warnings = %d/%v, want hits with no warnings", len(searchResponse.Results), searchResponse.Warnings)
	}
	if stderr != "" {
		t.Errorf("unexpected embed stderr: %s", stderr)
	}
}

func TestEmbedCLI(t *testing.T) {
	cases := []embedCLICase{
		{
			caseName: "legacy fallback writes sidecars when index is disabled",
			setup:    prepareEmbedCLIWorkspace,
			verify:   verifyEmbedCLIJSON,
		},
		{
			caseName: "central sqlite store avoids sidecars and supports search",
			useIndex: true,
			setup:    prepareEmbedCLIWorkspace,
			verify:   verifyEmbedCLICentralStore,
		},
		{
			caseName: "empty path list errors",
			setup:    func(t *testing.T, workspace string) []string { return nil },
			wantErr:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}
