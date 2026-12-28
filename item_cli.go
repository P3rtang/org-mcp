package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/p3rtang/org-mcp/orgmcp"
	orgmcp_types "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/spf13/cobra"
)

// itemInfo is the JSON shape printed by `org-mcp item`. Editor plugins
// (the bundled OpenCode TUI pins plugin) resolve pinned UIDs through
// this command instead of reimplementing parsing.
type itemInfo struct {
	UID       string `json:"uid"`
	Type      string `json:"type"`
	Preview   string `json:"preview"`
	Status    string `json:"status,omitempty"`
	Level     int    `json:"level"`
	Line      int    `json:"line"`
	ParentUID string `json:"parent_uid"`
	Path      string `json:"path"`
	// Content is the rendered subtree (item plus descendants) in the
	// file's own format, present only with --content.
	Content string `json:"content,omitempty"`
}

var itemCmd = cobra.Command{
	Use:   "item <uid>",
	Args:  cobra.ExactArgs(1),
	Short: "Print one Org/Markdown item as JSON",
	Long: `
Resolves a single item UID (as reported by query_items and the manage
tools) in one Org/Markdown file and prints it as a single-line JSON
object: uid, type, preview, status (headers only), level, 1-based
source line, parent_uid, and the file path. With --content, also
render the item's full subtree (descendants included), optionally
capped with --max-lines. Content renders in the file's own format
by default; --format markdown renders Markdown instead (so pin
surfaces can display real tables). Exits non-zero when the UID is
not found. Used by the bundled editor pins surfaces (OpenCode TUI
plugin, VS Code sidebar); defaults to .tasks.org when --path is
omitted.
`,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		path, _ := cmd.Flags().GetString("path")
		content, _ := cmd.Flags().GetBool("content")
		maxLines, _ := cmd.Flags().GetInt("max-lines")
		format, _ := cmd.Flags().GetString("format")
		if path == "" {
			path = ".tasks.org"
		}
		if workspace, _ := cmd.Root().PersistentFlags().GetString("workspace"); workspace != "" && !filepath.IsAbs(path) {
			path = filepath.Join(workspace, path)
		}

		info, err := lookupItem(cmd.Context(), path, args[0], content, maxLines, format)
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(info)
	},
}

func lookupItem(ctx context.Context, path, uid string, withContent bool, maxLines int, format string) (itemInfo, error) {
	if format != "" && format != "org" && format != "markdown" {
		return itemInfo{}, fmt.Errorf("ERROR | org-mcp item: invalid format `%s`; expected org or markdown", format)
	}
	if !orgmcp.IsSupportedPath(path) {
		return itemInfo{}, fmt.Errorf("ERROR | org-mcp item: unsupported input format for %s; expected .org, .md, or .markdown", path)
	}

	file, err := os.Open(path)
	if err != nil {
		return itemInfo{}, fmt.Errorf("ERROR | org-mcp item: failed to open %s: %w", path, err)
	}
	orgFile, parseErr := orgmcp.OrgFileFromReaderForPath(ctx, path, file).Split()
	closeErr := file.Close()
	if parseErr != nil {
		return itemInfo{}, fmt.Errorf("ERROR | org-mcp item: failed to parse %s: %w", path, parseErr)
	}
	if closeErr != nil {
		return itemInfo{}, fmt.Errorf("ERROR | org-mcp item: failed to close %s: %w", path, closeErr)
	}

	item, ok := orgFile.GetUid(orgmcp_types.NewUid(uid)).Split()
	if !ok {
		return itemInfo{}, fmt.Errorf("ERROR | org-mcp item: UID `%s` not found in %s", uid, path)
	}

	info := itemInfo{
		UID:       item.Uid().String(),
		Type:      item.TypeName(),
		Preview:   strings.TrimSpace(item.Preview(160)),
		Level:     item.Level(),
		Line:      orgFile.SourceLine(item),
		ParentUID: item.ParentUid().String(),
		Path:      path,
	}
	if header, isHeader := item.(*orgmcp.Header); isHeader {
		if status := header.Status().String(); status != "" && status != "NONE" {
			info.Status = status
		}
	}

	if withContent {
		var rendered strings.Builder
		if format == "markdown" || (format == "" && orgFile.FileType() == orgmcp_types.MarkdownSourceFormat) {
			item.RenderMarkdown(&rendered, -1)
		} else {
			item.Render(&rendered, -1)
		}
		content := rendered.String()
		if maxLines > 0 {
			lines := strings.Split(content, "\n")
			if len(lines) > maxLines {
				lines = append(lines[:maxLines], "…")
				content = strings.Join(lines, "\n")
			}
		}
		info.Content = content
	}
	return info, nil
}
