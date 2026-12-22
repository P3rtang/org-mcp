package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/p3rtang/org-mcp/utils/logging"
)

func main() {
	logger := slog.New(&logging.OrgMcpLogHandler{})
	logger.Info("Starting org-mcp server")

	ctx := context.Background()
	ctx = context.WithValue(ctx, "logger", logger)

	if err := rootCmd.ExecuteContext(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "org-mcp: %v\n", err)
		os.Exit(1)
	}
}
