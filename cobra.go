package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
	orgmcp_types "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/tools"
	"github.com/spf13/cobra"
)

func init() {
	rootCmd.PersistentFlags().String("workspace", "", "Workspace root for relative paths and the default .tasks.org (default: the client-reported workspace, else cwd)")
	rootCmd.AddCommand(&serveCmd)

	exportCmd.Flags().StringP("input", "i", ".tasks.org", "Input Org file")
	exportCmd.Flags().StringP("output", "o", "", "Output Markdown file, will default to stdout.")
	exportCmd.Flags().StringP("format", "f", "markdown", "Output format")
	exportCmd.Flags().String("detail", "full", "Markdown detail level: full keeps tracking comments (IDs, properties, schedules, block names), clean strips them")
	rootCmd.AddCommand(&exportCmd)

	embedCommand.Flags().StringP("input", "i", ".tasks.org", "Input Org/Markdown file (default .tasks.org when no --paths/--paths-from are given)")
	embedCommand.Flags().StringArray("paths", nil, "Org/Markdown file or directory to embed (repeatable; all .org/.md/.markdown files are supported)")
	embedCommand.Flags().String("paths-from", "", "Read newline-separated paths from a file, or '-' for stdin")
	embedCommand.Flags().Bool("json", false, "Emit a machine-readable JSON summary")
	rootCmd.AddCommand(&embedCommand)

	searchCmd.Flags().StringArray("paths", nil, "Org/Markdown file or directory to search (repeatable; all .org/.md/.markdown files are supported)")
	searchCmd.Flags().String("paths-from", "", "Read newline-separated paths from a file, or '-' for stdin")
	searchCmd.Flags().Int("limit", 10, "Maximum number of results")
	searchCmd.Flags().String("format", "table", "Output format: table, json, or quickfix")
	searchCmd.Flags().String("embedding-method", "depth1", "Embedding scoring method: depth1 (items with children) or node (all items, own content)")
	searchCmd.Flags().Bool("rerank", false, "Rerank a wider candidate shortlist with the configured reranker (also ORG_MCP_RERANK=on)")
	searchCmd.Flags().Int("rerank-candidates", 0, "Candidate shortlist size for reranking (default max(20, 3*limit), capped at 50)")
	searchCmd.Flags().Bool("json", false, "Emit machine-readable JSON (alias for --format json)")
	rootCmd.AddCommand(&searchCmd)

	itemCmd.Flags().String("path", "", "Org/Markdown file to resolve the UID in (default .tasks.org)")
	itemCmd.Flags().Bool("content", false, "Include the rendered subtree (item plus descendants) in the file's own format")
	itemCmd.Flags().Int("max-lines", 0, "Cap --content at this many lines (0 = unlimited)")
	itemCmd.Flags().String("format", "", "Content format: org or markdown (default: the file's own format)")
	rootCmd.AddCommand(&itemCmd)

	pruneIndexCmd.Flags().Bool("all", false, "Clear the entire index (every registered file), not just files missing from disk")
	rootCmd.AddCommand(&pruneIndexCmd)

	rootCmd.AddCommand(&migrateIndexCmd)
}

var rootCmd = cobra.Command{
	Use:   "org-mcp",
	Short: "A tool for managing Org files using the MCP protocol",
	Long: `
org-mcp is a command-line tool that implements the MCP protocol to manage Org files.
It can run as a server that listens for MCP messages and responds accordingly, or it can export Org files to Markdown format.
`,
}

var serveCmd = cobra.Command{
	Use:   "serve",
	Short: "Start the MCP server",
	Long: `
Starts the MCP server which listens for incoming messages and responds accordingly.
The server uses a message sender that encodes messages as JSON and sends them to stdout.

This command can be simply run without the "serve" subcommand, as it is the default action when running "org-mcp".
`,
	Run: func(cmd *cobra.Command, args []string) {
		ctx := cmd.Context()
		logger := ctx.Value("logger").(*slog.Logger)

		// Create a message sender that encodes and sends JSON to stdout
		// Using a persistent encoder for better performance and proper flushing
		encoder := json.NewEncoder(os.Stdout)
		sender := mcp.NewMessageSender(func(msg any) error {
			return encoder.Encode(msg)
		})

		// Create and run the MCP server
		workspace, _ := cmd.Flags().GetString("workspace")
		server := mcp.NewServerWithWorkspace(os.Stdin, sender, logger, workspace)

		server.AddTool(&tools.ViewTool)
		server.AddTool(&tools.HeaderTool)
		server.AddTool(&tools.BulletTool)
		server.AddTool(&tools.StatusTool)
		server.AddTool(&tools.VectorSearch)
		server.AddTool(&tools.SearchMemory)
		server.AddTool(&tools.RegenerateEmbeddings)
		server.AddTool(&tools.TextTool)
		server.AddTool(&tools.QueryTableTool)
		server.AddTool(&tools.ManageTableTool)
		server.AddTool(&tools.ManageCodeBlockTool)
		server.AddTool(&tools.MoveTool)
		server.AddTool(&tools.InsertRawTool)
		// pin_item is opt-in (ORG_MCP_INCLUDE_PIN_TOOL=1): keep it out
		// of the default tool list and its token cost.
		if tools.PinToolEnabled() {
			server.AddTool(&tools.PinTool)
		}

		if err := server.Run(ctx); err != nil {
			logger.Error(fmt.Sprintf("Server error: %v", err))
			os.Exit(1)
		}
	},
}

var exportCmd = cobra.Command{
	Use:   "export",
	Short: "Export an Org or Markdown file to Markdown format",
	Long: `
Exports the specified Org or Markdown file to Markdown format. Input files
are parsed with the format selected by their extension, so .md/.markdown
inputs are handled as Markdown rather than Org. If no input file is provided,
it defaults to .tasks.org. If no output file is provided, output goes to stdout.
`,
	Run: func(cmd *cobra.Command, args []string) {
		ctx := cmd.Context()
		logger := ctx.Value("logger").(*slog.Logger)

		input, _ := cmd.Flags().GetString("input")
		output, _ := cmd.Flags().GetString("output")
		format, _ := cmd.Flags().GetString("format")
		detail, _ := cmd.Flags().GetString("detail")
		workspace, _ := cmd.Root().PersistentFlags().GetString("workspace")
		if workspace != "" {
			if input != "" && !filepath.IsAbs(input) {
				input = filepath.Join(workspace, input)
			}
			if output != "" && !filepath.IsAbs(output) {
				output = filepath.Join(workspace, output)
			}
		}

		if err := runExportWithDetail(ctx, input, output, format, detail, os.Stdout); err != nil {
			logger.Error(err.Error())
			if msg := err.Error(); strings.HasPrefix(msg, "ERROR |") {
				fmt.Fprintln(os.Stderr, msg)
			} else {
				fmt.Fprintf(os.Stderr, "ERROR | %v\n", err)
			}
			os.Exit(1)
		}
	},
}

// runExport parses input with the extension-selected front-end, renders the
// requested format, and only then opens/writes output. Separating parsing
// from output opening prevents in-place export (-i file.md -o file.md) from
// truncating the source before it has been read.
func runExport(ctx context.Context, inputPath, outputPath, format string, stdout io.Writer) error {
	return runExportWithDetail(ctx, inputPath, outputPath, format, "full", stdout)
}

func runExportWithDetail(ctx context.Context, inputPath, outputPath, format string, detail string, stdout io.Writer) error {
	markdownDetail, ok := orgmcp_types.ParseMarkdownDetail(detail)
	if !ok {
		return fmt.Errorf(orgmcp_types.INVALID_EXPORT_DETAIL, detail)
	}
	if strings.TrimSpace(inputPath) == "" {
		inputPath = ".tasks.org"
	}
	if format == "" {
		format = "markdown"
	}
	if format != "markdown" && format != "table" {
		return fmt.Errorf("unsupported export format %q; expected markdown or table", format)
	}
	if !orgmcp.IsSupportedPath(inputPath) {
		return fmt.Errorf("unsupported input format for %s; expected .org, .md, or .markdown", inputPath)
	}
	if outputPath != "" {
		inputAbs, inputErr := filepath.Abs(inputPath)
		outputAbs, outputErr := filepath.Abs(outputPath)
		if inputErr == nil && outputErr == nil && inputAbs == outputAbs && orgmcp.FileTypeForPath(inputPath) != orgmcp.MarkdownFileType {
			return fmt.Errorf("refusing to overwrite %s in place with %s export output", inputPath, format)
		}
	}

	file, err := os.Open(inputPath)
	if err != nil {
		return fmt.Errorf("failed to open %s: %w", inputPath, err)
	}
	orgFile, parseErr := orgmcp.OrgFileFromReaderForPath(ctx, inputPath, file).Split()
	closeErr := file.Close()
	if parseErr != nil {
		return fmt.Errorf("failed to parse %s: %w", inputPath, parseErr)
	}
	if closeErr != nil {
		return closeErr
	}

	builder := strings.Builder{}
	switch format {
	case "markdown":
		orgFile.RenderMarkdownDetail(&builder, -1, markdownDetail)
	case "table":
		builder.WriteString(orgmcp.PrintTable(orgFile.ChildrenRec(-1), orgmcp.AllColumns))
	}
	content := builder.String()

	if outputPath != "" {
		if err := os.WriteFile(outputPath, []byte(content), 0o644); err != nil {
			return fmt.Errorf("failed to write output file %s: %w", outputPath, err)
		}
		return nil
	}
	_, err = io.WriteString(stdout, content)
	return err
}

var embedCommand = cobra.Command{
	Use:   "embed",
	Args:  cobra.NoArgs,
	Short: "Generate embeddings for Org/Markdown file content",
	Long: `
Generates vector embeddings for the content of Org/Markdown files. This can be used for tasks like semantic search or clustering.
The command reads the specified files (or --paths/--paths-from), extracts relevant content, and stores the resulting
embeddings and content hashes in the central SQLite store (legacy sibling sidecars are read as a migration cache, or
used as fallback when ORG_MCP_INDEX_DB=off).

The embedding model and Ollama endpoint come from the environment:
ORG_MCP_EMBED_MODEL (default "qwen3-embedding:0.6b") and ORG_MCP_OLLAMA_URL (default "http://localhost:11434").
Switching models requires regenerating embeddings: vectors from different models are not comparable.
`,
	Run: func(cmd *cobra.Command, args []string) {
		ctx := cmd.Context()
		logger := ctx.Value("logger").(*slog.Logger)

		paths, _ := cmd.Flags().GetStringArray("paths")
		pathsFrom, _ := cmd.Flags().GetString("paths-from")
		asJSON, _ := cmd.Flags().GetBool("json")
		input, _ := cmd.Flags().GetString("input")
		workspace, _ := cmd.Root().PersistentFlags().GetString("workspace")
		entries, err := collectPathEntries(paths, pathsFrom, workspace, cmd.InOrStdin())
		if err != nil {
			logger.Error(err.Error())
			fmt.Fprintf(os.Stderr, "ERROR | %v\n", err)
			os.Exit(1)
		}
		if cmd.Flags().Changed("input") && input != "" {
			entries = append(entries, input)
		}
		if len(entries) == 0 {
			entries = []string{".tasks.org"}
		}
		if err := runEmbedCLI(ctx, entries, workspace, asJSON, os.Stdout, os.Stderr); err != nil {
			logger.Error(err.Error())
			fmt.Fprintf(os.Stderr, "ERROR | %v\n", err)
			os.Exit(1)
		}
	},
}

var migrateIndexCmd = cobra.Command{
	Use:   "migrate-index [up|down]",
	Args:  cobra.MaximumNArgs(1),
	Short: "Apply or roll back SQLite index migrations",
	Long: `
Opens the central SQLite index and applies any pending schema
migrations (numbered up/down .sql pairs in
orgmcp/sqlite/indexdb/migrations/, tracked in the schema_migrations
table), then reports how many are applied. With the "down" argument,
rolls back the most recently applied migration instead. Opening the
index through the server applies pending migrations automatically too;
this command is for running them explicitly — e.g. after upgrading the
binary — without starting the server. Up is the default.
`,
	Run: func(cmd *cobra.Command, args []string) {
		ctx := cmd.Context()
		logger := ctx.Value("logger").(*slog.Logger)

		direction := "up"
		if len(args) > 0 {
			direction = args[0]
		}
		if direction != "up" && direction != "down" {
			fmt.Fprintf(os.Stderr, orgmcp_types.INVALID_MIGRATE_DIRECTION+"\n", direction)
			os.Exit(1)
		}
		if direction == "down" {
			// Don't let OpenIndex re-apply the migration we are
			// about to roll back (previously every `down` call
			// re-migrated up on open, then rolled back again).
			os.Setenv("ORG_MCP_INDEX_NO_MIGRATE", "1")
		}

		ix, err := sqlite.OpenIndex()
		if err != nil {
			logger.Error(fmt.Sprintf("Failed to open index: %v", err))
			os.Exit(1)
		}
		if ix == nil {
			logger.Error("Index is disabled (ORG_MCP_INDEX_DB=off); nothing to migrate")
			os.Exit(1)
		}
		defer ix.Close()

		var newly int
		switch direction {
		case "up":
			newly, err = ix.Migrate()
			if err != nil {
				logger.Error(fmt.Sprintf("Failed to migrate index: %v", err))
				os.Exit(1)
			}
		case "down":
			rolledBack, rbErr := ix.MigrateDown()
			if rbErr != nil {
				logger.Error(fmt.Sprintf("Failed to roll back migration: %v", rbErr))
				fmt.Fprintf(os.Stderr, orgmcp_types.MIGRATE_ROLLBACK_FAILED+"\n", rbErr)
				os.Exit(1)
			}
			fmt.Printf("Rolled back migration %s\n", rolledBack)
		}
		applied, total, err := ix.MigrationStatus()
		if err != nil {
			logger.Error(fmt.Sprintf("Failed to read migration status: %v", err))
			os.Exit(1)
		}
		msg := fmt.Sprintf("Index migrations: %d applied (%d newly) of %d at %s", applied, newly, total, sqlite.IndexPath())
		logger.Info(msg)
		fmt.Println(msg)
	},
}

var pruneIndexCmd = cobra.Command{
	Use:   "prune-index",
	Args:  cobra.NoArgs,
	Short: "Prune the central org index",
	Long: `
Removes registered files that no longer exist on disk from the central
SQLite index (along with their items, tags and embeddings). Files that
reappeared since being marked missing are reindexed instead. Run this to
forget dead entries — e.g. temp files registered by older test runs —
that search_memory would otherwise keep excluding (and warning about).

With --all, clears the entire index instead: every registered file is
removed and search_memory starts from an empty registry, repopulating as
files are loaded again. The org files themselves are never touched, and
no embeddings are lost from their sibling *_embeddings.json files —
regenerate_embeddings or the embed CLI re-mirrors them on demand.
`,
	Run: func(cmd *cobra.Command, args []string) {
		ctx := cmd.Context()
		logger := ctx.Value("logger").(*slog.Logger)

		ix, err := sqlite.OpenIndex()
		if err != nil {
			logger.Error(fmt.Sprintf("Failed to open index: %v", err))
			os.Exit(1)
		}
		if ix == nil {
			logger.Error("Index is disabled (ORG_MCP_INDEX_DB=off); nothing to prune")
			os.Exit(1)
		}
		defer ix.Close()

		all, _ := cmd.Flags().GetBool("all")
		if all {
			n, err := ix.Clear()
			if err != nil {
				logger.Error(fmt.Sprintf("Failed to clear index: %v", err))
				os.Exit(1)
			}
			logger.Info(fmt.Sprintf("Cleared index %s (%d registered file(s) removed)", sqlite.IndexPath(), n))
			fmt.Printf("Cleared index %s (%d registered file(s) removed)\n", sqlite.IndexPath(), n)
			return
		}

		n, err := ix.PruneMissing()
		if err != nil {
			logger.Error(fmt.Sprintf("Failed to prune index: %v", err))
			os.Exit(1)
		}
		logger.Info(fmt.Sprintf("Pruned %d missing file(s) from index %s", n, sqlite.IndexPath()))
		fmt.Printf("Pruned %d missing file(s) from index %s\n", n, sqlite.IndexPath())
	},
}
