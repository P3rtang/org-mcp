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
}

var itemCmd = cobra.Command{
	Use:   "item <uid>",
	Args:  cobra.ExactArgs(1),
	Short: "Print one Org/Markdown item as JSON",
	Long: `
Resolves a single item UID (as reported by query_items and the manage
tools) in one Org/Markdown file and prints it as a single-line JSON
object: uid, type, preview, status (headers only), level, 1-based
source line, parent_uid, and the file path. Exits non-zero when the
UID is not found. Used by the bundled editor pins surfaces (OpenCode
TUI plugin, VS Code sidebar); defaults to .tasks.org when --path is
omitted.
`,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		path, _ := cmd.Flags().GetString("path")
		if path == "" {
			path = ".tasks.org"
		}
		if workspace, _ := cmd.Root().PersistentFlags().GetString("workspace"); workspace != "" && !filepath.IsAbs(path) {
			path = filepath.Join(workspace, path)
		}

		info, err := lookupItem(cmd.Context(), path, args[0])
		if err != nil {
			return err
		}
		return json.NewEncoder(cmd.OutOrStdout()).Encode(info)
	},
}

func lookupItem(ctx context.Context, path, uid string) (itemInfo, error) {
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
		Preview:   strings.TrimSpace(item.Preview(80)),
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
	return info, nil
}
