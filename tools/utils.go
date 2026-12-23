package tools

import (
	"context"
	"os"
	"strings"

	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/diff"
)

const (
	ITEM_NOT_FOUND   = "Uid `%s` was not found."
	PARENT_NOT_FOUND = "The parent of Codeblock `%s` could not be found. This is a bug, please report."
	WRONG_TYPE       = "Uid `%s` is not a `%s`, but a `%s`."
)

// GetDiffOnly renders the OrgFile and returns a diff against the current disk content
// without modifying the file on disk.
func GetDiffOnly(of *orgmcp.OrgFile, filePath string) (res string, err error) {
	oldContent, err := os.ReadFile(filePath)
	if err != nil && !os.IsNotExist(err) {
		return
	}

	builder := strings.Builder{}
	of.Render(&builder, -1)
	newContent := builder.String()

	res = diff.GetDiff(filePath, string(oldContent), newContent)

	return
}

// Shared batch-semantics sentences for the manage_* tool
// definitions. The text lives in each tool definition (not
// server instructions, which can be dropped after compaction
// while definitions are re-sent per request); defining it once
// here keeps the Go source DRY.
const (
	batchBestEffortNote = " Batches are best-effort: ops run sequentially; a failing op reports its error and later ops still run, and successful ops are saved."
	batchSnapshotNote   = " Within one call, uids keep resolving to the same items even if earlier ops insert or remove siblings; positional uids may still shift between calls after structural changes, so re-query before further edits in a later call."
)

type ApplyResult struct {
	affectedItems map[Uid]Render
	err           error
}

type ApplicableTool interface {
	Apply(ctx context.Context) (ApplyResult, error)
}

type TableApplicableTool interface {
	Apply(ctx context.Context) TableApplyResult
}
