package mcp

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
	"github.com/p3rtang/org-mcp/utils/diff"
)

// indexOrgFile best-effort indexes a loaded/written file into the
// central SQLite index. Indexing must never break the calling tool:
// failures are ignored (the next search refreshes from disk anyway).
func indexOrgFile(of *orgmcp.OrgFile) {
	ix, err := sqlite.OpenIndex()
	if err != nil || ix == nil {
		return
	}
	defer ix.Close()
	_ = ix.IndexFile(of)
}

// LoadOrgFile loads an OrgFile from the given file path, selecting the
// Org or Markdown parser from the file extension.
func LoadOrgFile(ctx context.Context, filePath string) (*orgmcp.OrgFile, error) {
	if !orgmcp.IsSupportedPath(filePath) {
		return nil, fmt.Errorf("unsupported file format for %s; expected .org, .md, or .markdown", filePath)
	}
	file, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	of, err := orgmcp.OrgFileFromReaderForPath(ctx, filePath, file).Split()
	if err != nil {
		return nil, err
	}
	of.SetName(filePath)
	indexOrgFile(of)

	return of, nil
}

// writeOrgFileToDisk renders the OrgFile and writes it to the provided file path.
// It returns a diff of the changes made to the file.
func WriteOrgFileToDisk(ctx context.Context, of *orgmcp.OrgFile, filePath string) (res string, err error) {
	oldContent, err := os.ReadFile(filePath)
	if err != nil && !os.IsNotExist(err) {
		return
	}

	builder := strings.Builder{}
	of.Render(&builder, -1)
	newContent := builder.String()

	if !strings.HasSuffix(newContent, "\n") {
		newContent += "\n"
	}

	// Canonicalisation is idempotent: when the rendered output is
	// byte-identical to what is on disk (e.g. a no-op update on an
	// already-canonical file), skip the rewrite entirely. This
	// must happen before the truncating open below.
	if string(oldContent) == newContent {
		indexOrgFile(of)
		return "", nil
	}

	file, err := os.OpenFile(filePath, os.O_WRONLY|os.O_TRUNC|os.O_CREATE, 0666)
	if err != nil {
		return
	}
	defer file.Close()

	_, err = file.WriteString(newContent)
	if err != nil {
		return
	}

	// Server-side edits update the index synchronously, so the
	// search-time refresh scan already sees matching watermarks.
	indexOrgFile(of)

	res = diff.GetDiff(filePath, string(oldContent), newContent)

	return
}
