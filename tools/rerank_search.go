package tools

import (
	"context"
	"strings"

	"github.com/p3rtang/org-mcp/orgmcp"
	types "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/rerank"
)

const rerankDocRunes = 1200

func rerankDocuments(items []types.Render) []string {
	docs := make([]string, len(items))
	for i, item := range items {
		if item == nil {
			continue
		}
		docs[i] = truncateRunes(strings.TrimSpace(orgmcp.EmbeddingText(item)), rerankDocRunes)
	}
	return docs
}

func rerankScoresForItems(ctx context.Context, query string, items []types.Render) ([]float64, error) {
	return rerank.Score(ctx, query, rerankDocuments(items), rerank.ConfigFromEnv())
}
