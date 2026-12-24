package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/utils/logging"
)

func main() {
	// Optional .env layering (real environment variables win):
	// global per-user config first, then the working directory;
	// the server additionally loads the client's workspace .env
	// at initialize time.
	mcp.LoadDotEnvFile(mcp.GlobalConfigDir())
	if cwd, err := os.Getwd(); err == nil {
		mcp.LoadDotEnvFile(cwd)
	}

	logger := slog.New(&logging.OrgMcpLogHandler{})
	logger.Info("Starting org-mcp server")

	ctx := context.Background()
	ctx = context.WithValue(ctx, "logger", logger)

	if err := rootCmd.ExecuteContext(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "org-mcp: %v\n", err)
		os.Exit(1)
	}
}
