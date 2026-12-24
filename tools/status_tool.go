package tools

import (
	"context"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
)

type StatusInputSchema struct {
	Path string `json:"path,omitempty" jsonschema:"description=Org or Markdown file to modify (default ./.tasks.org).,required=false"`
}

var StatusTool = mcp.GenericTool[StatusInputSchema]{
	Name:        "status_overview",
	Description: "Overview of an org file: header counts+uids per status (TODO/NEXT/PROG/REVW/DONE/DELG) and tag counts. Tags are inherited, so children count toward ancestor tags.",

	Callback: func(ctx context.Context, input StatusInputSchema, options mcp.FuncOptions) (resp []any, err error) {
		path := options.ResolvePath(input.Path)

		orgFile, err := mcp.LoadOrgFile(ctx, path)
		if err != nil {
			return
		}

		resp = []any{map[string]any{
			"status_overview": orgFile.GetStatusOverview(),
			"tag_overview":    orgFile.GetTagOverview(),
		}}

		if orgFile.FileType() != orgmcp.MarkdownFileType {
			_, err = mcp.WriteOrgFileToDisk(ctx, orgFile, path)
		}

		return
	},
}
