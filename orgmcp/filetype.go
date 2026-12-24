package orgmcp

import orgmcp_types "github.com/p3rtang/org-mcp/orgmcp/types"

// FileType aliases the shared render-layer format enum so callers can keep
// using orgmcp.FileType alongside the RenderBase.FileType parent-chain method.
type FileType = orgmcp_types.SourceFormat

const (
	OrgFileType      = orgmcp_types.OrgSourceFormat
	MarkdownFileType = orgmcp_types.MarkdownSourceFormat
)
