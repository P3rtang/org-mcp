package orgmcp_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/p3rtang/org-mcp/orgmcp"
)

func TestEmbeddingsFileNamesIncludeSourceExtension(t *testing.T) {
	assertEqual(t, "org embeddings name", orgmcp.EmbeddingsFileNameFor("tasks.org"), "tasks.org_embeddings.json")
	assertEqual(t, "org hashes name", orgmcp.EmbeddingsHashesFileNameFor("tasks.org"), "tasks.org_embeddings.hashes.json")
	assertEqual(t, "markdown embeddings name", orgmcp.EmbeddingsFileNameFor("tasks.md"), "tasks.md_embeddings.json")
	assertEqual(t, "markdown hashes name", orgmcp.EmbeddingsHashesFileNameFor("tasks.md"), "tasks.md_embeddings.hashes.json")

	of, err := orgmcp.OrgFileFromMarkdown(context.Background(), strings.NewReader("# Title <!-- ID: 123 -->\n")).Split()
	if err != nil {
		t.Fatalf("OrgFileFromMarkdown: %v", err)
	}
	of.SetName("tasks.md")
	assertEqual(t, "markdown method embeddings name", of.EmbeddingsFileName(), "tasks.md_embeddings.json")
	assertEqual(t, "markdown method hashes name", of.EmbeddingsHashesFileName(), "tasks.md_embeddings.hashes.json")
}

func TestLegacyOrgEmbeddingsFileNameStillLoads(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "tasks.org")
	if err := os.WriteFile(source, []byte("* Task\n  :PROPERTIES:\n  :ID: 123\n  :END:\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(dir, "tasks_embeddings.json")
	if err := os.WriteFile(legacy, []byte(`{"123":[0.1,0.2]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	legacyHashes := filepath.Join(dir, "tasks_embeddings.hashes.json")
	if err := os.WriteFile(legacyHashes, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, "legacy org embeddings path", orgmcp.ExistingEmbeddingsFileName(source), legacy)
	assertEqual(t, "legacy org hashes path", orgmcp.ExistingEmbeddingsHashesFileName(source), legacyHashes)

	of, err := orgmcp.OrgFileFromReader(context.Background(), strings.NewReader("* Task\n  :PROPERTIES:\n  :ID: 123\n  :END:\n")).Split()
	if err != nil {
		t.Fatalf("OrgFileFromReader: %v", err)
	}
	of.SetName(source)
	loaded, err := of.LoadEmbeddings()
	if err != nil {
		t.Fatalf("LoadEmbeddings legacy: %v", err)
	}
	assertEqual(t, "legacy embeddings loaded", len(loaded), 1)
	if _, ok := loaded["123"]; !ok {
		t.Errorf("legacy embedding for item 123 not loaded: %+v", loaded)
	}
}
