package testutil

import (
	"fmt"
	"strings"

	"github.com/p3rtang/org-mcp/orgmcp/types"
)

// OutlineOf renders a structural outline of the tree under root, one
// line per non-blank item: indented by depth, then type and preview
// (headers also carry their level). BlankLine items are skipped so the
// outline is stable across formats and blank-line placement.
func OutlineOf(root orgmcp_types.Render) string {
	var sb strings.Builder
	outlineWalk(root, 0, &sb)
	return sb.String()
}

func outlineWalk(r orgmcp_types.Render, depth int, sb *strings.Builder) {
	for _, child := range r.Children() {
		if orgmcp_types.IsBlank(child) {
			continue
		}

		line := fmt.Sprintf("%s%s %s", strings.Repeat("  ", depth), child.TypeName(), child.Preview(60))

		if orgmcp_types.IsHeader(child) {
			line += fmt.Sprintf(" lvl=%d", child.Level())
		}

		sb.WriteString(line + "\n")
		outlineWalk(child, depth+1, sb)
	}
}
