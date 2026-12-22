package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunExportDispatchesMarkdownInput(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "tasks.md")
	original := "# TODO Task <!-- ID: 12345 -->\n\nBody paragraph.\n"
	if err := os.WriteFile(input, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	output := filepath.Join(dir, "out.md")
	if err := runExport(context.Background(), input, output, "markdown", io.Discard); err != nil {
		t.Fatalf("runExport markdown input: %v", err)
	}
	content, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "# TODO Task") || !strings.Contains(string(content), "Body paragraph.") {
		t.Errorf("export mangled markdown input:\n%s", content)
	}
	if strings.Contains(string(content), "* TODO") {
		t.Errorf("export rendered markdown input as org:\n%s", content)
	}

	if err := runExport(context.Background(), input, input, "markdown", io.Discard); err != nil {
		t.Fatalf("runExport in-place markdown input: %v", err)
	}
	inPlace, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(inPlace), "Body paragraph.") {
		t.Errorf("in-place export truncated markdown input:\n%s", inPlace)
	}
}

func TestRunExportRejectsUnknownFormat(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "tasks.md")
	if err := os.WriteFile(input, []byte("# Task\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runExport(context.Background(), input, "", "bogus", io.Discard); err == nil {
		t.Fatal("expected unknown export format to error")
	}
}

func TestRunExportRejectsUnsupportedExtensionAndOrgInPlace(t *testing.T) {
	dir := t.TempDir()
	unsupported := filepath.Join(dir, "notes.txt")
	original := "# Task\n\nBody.\n"
	if err := os.WriteFile(unsupported, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runExport(context.Background(), unsupported, "", "markdown", io.Discard); err == nil {
		t.Fatal("expected unsupported input extension to error")
	}
	after, err := os.ReadFile(unsupported)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != original {
		t.Errorf("unsupported input was modified:\n%s", after)
	}

	orgInput := filepath.Join(dir, "tasks.org")
	orgSource := "* Task\n  :PROPERTIES:\n  :ID: 12345678\n  :END:\n"
	if err := os.WriteFile(orgInput, []byte(orgSource), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runExport(context.Background(), orgInput, orgInput, "markdown", io.Discard); err == nil {
		t.Fatal("expected in-place Org->Markdown export to be refused")
	}
	orgAfter, err := os.ReadFile(orgInput)
	if err != nil {
		t.Fatal(err)
	}
	if string(orgAfter) != orgSource {
		t.Errorf("Org input was overwritten in place:\n%s", orgAfter)
	}
}
