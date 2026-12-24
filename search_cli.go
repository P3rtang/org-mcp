package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
	"github.com/p3rtang/org-mcp/tools"
	"github.com/spf13/cobra"
)

var searchCmd = cobra.Command{
	Use:   "search <query>",
	Short: "Semantic search over Org/Markdown files using their embeddings",
	Long: `
Searches the supplied .org/.md/.markdown files or directories using the
stored embeddings (central SQLite store; legacy sibling sidecars when
ORG_MCP_INDEX_DB=off). Paths are supplied with repeatable --paths flags
or with --paths-from (newline-separated paths, or "-" for stdin).

Output formats: table (default, human-readable), json (machine-readable
plugin interface; --json is an alias), and quickfix (file:line:message
lines suitable for Neovim quickfix/errorformat %f:%l:%m). Warnings are
included in JSON or printed to stderr in table/quickfix modes.

--embedding-method selects which items are returned and how they are
scored: depth1 (default; only actual items with children, scored by the
max over their own row and direct-child context row) or node (all items,
including leaves, scored by their own item row only). Both row types are
generated together by embed/regenerate_embeddings.

--rerank (or ORG_MCP_RERANK=on) retrieves a wider embedding shortlist and
asks an opt-in reranker to reorder it. Configure the backend with
ORG_MCP_RERANK_URL (HTTP rerank endpoint) or ORG_MCP_RERANK_MODEL (Ollama
chat model, default gemma3:4b); ORG_MCP_RERANK_CANDIDATES or
--rerank-candidates controls the shortlist size.
`,
	Args: cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		paths, _ := cmd.Flags().GetStringArray("paths")
		pathsFrom, _ := cmd.Flags().GetString("paths-from")
		limit, _ := cmd.Flags().GetInt("limit")
		jsonFlag, _ := cmd.Flags().GetBool("json")
		format, _ := cmd.Flags().GetString("format")
		embeddingMethod, _ := cmd.Flags().GetString("embedding-method")
		rerankFlag, _ := cmd.Flags().GetBool("rerank")
		rerankCandidates, _ := cmd.Flags().GetInt("rerank-candidates")
		if jsonFlag {
			if cmd.Flags().Changed("format") && format != searchFormatJSON {
				return fmt.Errorf("--json conflicts with --format %q", format)
			}
			format = searchFormatJSON
		}
		workspace, _ := cmd.Root().PersistentFlags().GetString("workspace")
		return runSearchCLIWithOptions(cmd.Context(), strings.Join(args, " "), paths, pathsFrom, limit, workspace, format, embeddingMethod, tools.SearchOptions{Rerank: rerankFlag, RerankCandidates: rerankCandidates}, cmd.InOrStdin(), os.Stdout, os.Stderr)
	},
}

const (
	searchFormatTable    = "table"
	searchFormatJSON     = "json"
	searchFormatQuickfix = "quickfix"
)

func collectPathEntries(paths []string, pathsFrom string, workspace string, stdin io.Reader) ([]string, error) {
	entries := append([]string{}, paths...)
	if strings.TrimSpace(pathsFrom) == "" {
		return entries, nil
	}
	var (
		data []byte
		err  error
	)
	if pathsFrom == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		path := pathsFrom
		if workspace != "" && !filepath.IsAbs(path) {
			path = filepath.Join(workspace, path)
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read paths-from %s: %w", pathsFrom, err)
	}
	parsed, err := parsePathList(data)
	if err != nil {
		return nil, err
	}
	entries = append(entries, parsed...)
	return entries, nil
}

func parsePathList(data []byte) ([]string, error) {
	text := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	if text == "" {
		return nil, nil
	}
	if strings.HasPrefix(text, "[") {
		var paths []string
		if err := json.Unmarshal([]byte(text), &paths); err != nil {
			return nil, fmt.Errorf("failed to parse paths JSON: %w", err)
		}
		return paths, nil
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var paths []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			paths = append(paths, line)
		}
	}
	return paths, nil
}

func setWorkspaceIndexScope(workspace string) {
	if strings.TrimSpace(workspace) == "" {
		return
	}
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return
	}
	sqlite.SetWorkspaceRootOverride(abs)
	sqlite.SetProjectNameOverride(filepath.Base(abs))
}

func runSearchCLI(ctx context.Context, query string, paths []string, pathsFrom string, limit int, workspace string, format string, embeddingMethod string, stdin io.Reader, stdout, stderr io.Writer) error {
	return runSearchCLIWithOptions(ctx, query, paths, pathsFrom, limit, workspace, format, embeddingMethod, tools.SearchOptions{}, stdin, stdout, stderr)
}

func runSearchCLIWithOptions(ctx context.Context, query string, paths []string, pathsFrom string, limit int, workspace string, format string, embeddingMethod string, options tools.SearchOptions, stdin io.Reader, stdout, stderr io.Writer) error {
	setWorkspaceIndexScope(workspace)
	switch format {
	case "":
		format = searchFormatTable
	case searchFormatTable, searchFormatJSON, searchFormatQuickfix:
	default:
		return fmt.Errorf("unsupported search output format %q; expected table, json, or quickfix", format)
	}
	entries, err := collectPathEntries(paths, pathsFrom, workspace, stdin)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return fmt.Errorf("at least one --paths or --paths-from entry is required")
	}
	response, err := tools.SearchPathsWithOptions(ctx, query, entries, limit, workspace, embeddingMethod, options)
	if err != nil {
		return err
	}
	if format == searchFormatJSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(response)
	}
	switch format {
	case searchFormatQuickfix:
		writeSearchQuickfix(stdout, response.Results, !response.Reranked)
	default:
		writeSearchTable(stdout, response.Results, !response.Reranked)
	}
	for _, warning := range response.Warnings {
		fmt.Fprintf(stderr, "Warning: %s\n", warning)
	}
	return nil
}

// writeSearchQuickfix emits one file:line:message item per result, matching
// Neovim/Vim errorformat %f:%l:%m. Previews are single-line, and paths are
// absolute so quickfix entries open regardless of the editor's cwd.
func writeSearchQuickfix(w io.Writer, results []tools.SearchResult, showScore bool) {
	for _, result := range results {
		line := result.Line
		if line <= 0 {
			line = 1
		}
		preview := strings.Join(strings.Fields(result.Preview), " ")
		if showScore {
			fmt.Fprintf(w, "%s:%d:%.4f [%s] %s\n", filepath.ToSlash(result.File), line, result.Score, result.Kind, preview)
		} else {
			fmt.Fprintf(w, "%s:%d:[%s] %s\n", filepath.ToSlash(result.File), line, result.Kind, preview)
		}
	}
}

func writeSearchTable(w io.Writer, results []tools.SearchResult, showScore bool) {
	type row struct {
		score    string
		location string
		kind     string
		preview  string
	}
	rows := make([]row, 0, len(results))
	locationWidth := len("LOCATION")
	kindWidth := len("TYPE")
	for _, result := range results {
		location := result.RelativePath
		if location == "" {
			location = result.File
		}
		if result.Line > 0 {
			location = fmt.Sprintf("%s:%d", location, result.Line)
		}
		r := row{
			score:    fmt.Sprintf("%.4f", result.Score),
			location: location,
			kind:     result.Kind,
			preview:  result.Preview,
		}
		if len(r.location) > locationWidth {
			locationWidth = len(r.location)
		}
		if len(r.kind) > kindWidth {
			kindWidth = len(r.kind)
		}
		rows = append(rows, r)
	}
	if showScore {
		fmt.Fprintf(w, "%-8s  %-*s  %-*s  %s\n", "SCORE", locationWidth, "LOCATION", kindWidth, "TYPE", "PREVIEW")
		for _, r := range rows {
			fmt.Fprintf(w, "%-8s  %-*s  %-*s  %s\n", r.score, locationWidth, r.location, kindWidth, r.kind, r.preview)
		}
		return
	}
	fmt.Fprintf(w, "%-*s  %-*s  %s\n", locationWidth, "LOCATION", kindWidth, "TYPE", "PREVIEW")
	for _, r := range rows {
		fmt.Fprintf(w, "%-*s  %-*s  %s\n", locationWidth, r.location, kindWidth, r.kind, r.preview)
	}
}

// EmbedResponseVersion is the schema version emitted by `org-mcp embed --json`.
const EmbedResponseVersion = 1

type EmbedFileResult struct {
	File           string `json:"file"`
	RelativePath   string `json:"relative_path"`
	Items          int    `json:"items"`
	Generated      int    `json:"generated"`
	Reused         int    `json:"reused"`
	EmbeddingsFile string `json:"embeddings_file"`
}

type EmbedResponse struct {
	Version  int               `json:"version"`
	Files    []EmbedFileResult `json:"files"`
	Warnings []string          `json:"warnings"`
}

func runEmbedCLI(ctx context.Context, entries []string, workspace string, asJSON bool, stdout, stderr io.Writer) error {
	setWorkspaceIndexScope(workspace)
	if len(entries) == 0 {
		return fmt.Errorf("at least one --paths or --paths-from entry is required")
	}
	files, warnings, err := tools.ResolveSearchFiles(entries, workspace)
	if err != nil {
		return err
	}
	response := EmbedResponse{
		Version:  EmbedResponseVersion,
		Files:    make([]EmbedFileResult, 0),
		Warnings: append([]string{}, warnings...),
	}
	base := workspace
	if base == "" {
		if cwd, err := os.Getwd(); err == nil {
			base = cwd
		}
	}
	if base != "" {
		if abs, err := filepath.Abs(base); err == nil {
			base = abs
		}
	}
	ix, ixErr := sqlite.OpenIndex()
	if ixErr != nil {
		return ixErr
	}
	if ix != nil {
		defer ix.Close()
	}
	failures := 0
	for _, file := range files {
		orgFile, loadErr := mcp.LoadOrgFile(ctx, file)
		if loadErr != nil {
			response.Warnings = append(response.Warnings, tools.FormatSkippedFileWarning(file, base, loadErr))
			failures++
			continue
		}
		// Org header IDs are random unless persisted; Markdown IDs are
		// deterministic, so avoid rewriting Markdown files during embedding.
		if orgFile.FileType() != orgmcp.MarkdownFileType {
			if _, writeErr := mcp.WriteOrgFileToDisk(ctx, orgFile, file); writeErr != nil {
				response.Warnings = append(response.Warnings, tools.FormatSkippedFileWarning(file, base, fmt.Errorf("could not persist IDs: %w", writeErr)))
				failures++
				continue
			}
		}
		var stats orgmcp.EmbeddingStats
		var genErr error
		if ix != nil {
			stats, genErr = orgFile.GenerateEmbeddingsWithStore(ix)
		} else {
			stats, genErr = orgFile.GenerateEmbeddings()
		}
		if genErr != nil {
			response.Warnings = append(response.Warnings, tools.FormatSkippedFileWarning(file, base, genErr))
			failures++
			continue
		}
		abs, absErr := filepath.Abs(file)
		if absErr != nil {
			abs = file
		}
		relative := abs
		if base != "" {
			if rel, relErr := filepath.Rel(base, abs); relErr == nil {
				relative = filepath.ToSlash(rel)
			}
		}
		embeddingsFile := orgFile.EmbeddingsFileName()
		if ix != nil {
			embeddingsFile = sqlite.IndexPath()
		}
		response.Files = append(response.Files, EmbedFileResult{
			File:           abs,
			RelativePath:   relative,
			Items:          stats.Total,
			Generated:      stats.Generated,
			Reused:         stats.Reused,
			EmbeddingsFile: embeddingsFile,
		})
	}
	if len(response.Files) == 0 && failures > 0 {
		return fmt.Errorf("no files could be embedded: %s", strings.Join(response.Warnings, "; "))
	}
	if asJSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(response)
	}
	for _, result := range response.Files {
		fmt.Fprintf(stdout, "Embeddings for %d items in %s (%d generated, %d reused)\n", result.Items, result.RelativePath, result.Generated, result.Reused)
	}
	for _, warning := range response.Warnings {
		fmt.Fprintf(stderr, "Warning: %s\n", warning)
	}
	return nil
}
