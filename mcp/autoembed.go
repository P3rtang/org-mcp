package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"

	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite"
)

var windowsAbsPath = regexp.MustCompile(`^/[A-Za-z]:`)

// fileURIToPath converts a file:// URI from an initialize request
// to a local path ("" for non-file URIs). Handles VS Code's
// percent-encoded drive form (file:///c%3A/...).
func fileURIToPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	p := u.Path
	if windowsAbsPath.MatchString(p) {
		p = p[1:]
	}
	return p
}

// workspaceFromInitializeParams extracts the client's first
// workspace folder (or rootUri fallback) from initialize params.
// Some harnesses (VS Code) launch the server with cwd set to the
// install directory, so the client's reported workspace is the
// only reliable root.
func workspaceFromInitializeParams(params []byte) string {
	var req struct {
		RootURI string `json:"rootUri"`
		Folders []struct {
			URI string `json:"uri"`
		} `json:"workspaceFolders"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return ""
	}
	for _, f := range req.Folders {
		if p := fileURIToPath(f.URI); p != "" {
			return p
		}
	}
	return fileURIToPath(req.RootURI)
}

// autoRefreshEmbeddings regenerates stale embeddings in the
// background for files registered under this server's project
// label. Sidecar-gated: only files that already have a hashes
// sidecar + embeddings file are refreshed (incremental path —
// Ollama is only called for new/changed items); cold first
// generations stay explicit (regenerate_embeddings / CLI embed).
// Best-effort: failures are logged, never surfaced to tool calls.
// Disable with ORG_MCP_AUTO_EMBED=off.
func (s *Server) autoRefreshEmbeddings() {
	if os.Getenv("ORG_MCP_AUTO_EMBED") == "off" {
		return
	}
	go func() {
		ctx := context.Background()
		ix, err := sqlite.OpenIndex()
		if err != nil || ix == nil {
			return
		}
		defer ix.Close()

		project := sqlite.ProjectName()
		if project == "" {
			return
		}
		files, err := ix.FilesByProject(project)
		if err != nil {
			s.log.Warn(fmt.Sprintf("auto-embed: listing project files: %v", err))
			return
		}
		for _, file := range files {
			hashesFile := orgmcp.ExistingEmbeddingsHashesFileName(file)
			embeddingsFile := orgmcp.ExistingEmbeddingsFileName(file)
			if !fileExists(hashesFile) || !fileExists(embeddingsFile) {
				continue
			}
			of, err := LoadOrgFile(ctx, file)
			if err != nil {
				s.log.Warn(fmt.Sprintf("auto-embed: loading %s: %v", file, err))
				continue
			}
			stats, err := of.GenerateEmbeddings()
			if err != nil {
				s.log.Warn(fmt.Sprintf("auto-embed: regenerating %s: %v", file, err))
				continue
			}
			if stats.Generated > 0 {
				_ = ix.IndexEmbeddings(of)
				s.log.Info(fmt.Sprintf("auto-embed: %s (%d generated, %d reused)", filepath.Base(file), stats.Generated, stats.Reused))
			}
		}
	}()
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
