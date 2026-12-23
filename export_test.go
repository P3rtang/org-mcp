package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	orgmcp_types "github.com/p3rtang/org-mcp/orgmcp/types"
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

// exportDetailSubject is the interface under test: exporting a
// file at a detail level, capturing stdout.
type exportDetailSubject interface {
	export(input, detail string) (string, error)
}

type exportDetailRunner struct{}

func (exportDetailRunner) export(input, detail string) (string, error) {
	var out bytes.Buffer
	err := runExportWithDetail(context.Background(), input, "", "markdown", detail, &out)
	return out.String(), err
}

type exportDetailCase struct {
	caseName string
	detail   string
	contains []string
	notIn    []string
	wantErr  string
}

func (c exportDetailCase) name() string { return c.caseName }

func (c exportDetailCase) run(t *testing.T, input string) {
	t.Helper()
	content, err := exportDetailSubject(exportDetailRunner{}).export(input, c.detail)
	if c.wantErr != "" {
		if err == nil || err.Error() != c.wantErr {
			t.Fatalf("export detail %q: got err %v, want %q", c.detail, err, c.wantErr)
		}
		return
	}
	if err != nil {
		t.Fatalf("export detail %q: %v", c.detail, err)
	}
	for _, want := range c.contains {
		if !strings.Contains(content, want) {
			t.Errorf("export detail %q lost %q:\n%s", c.detail, want, content)
		}
	}
	for _, unwanted := range c.notIn {
		if strings.Contains(content, unwanted) {
			t.Errorf("export detail %q kept tracking %q:\n%s", c.detail, unwanted, content)
		}
	}
}

func TestRunExportDetailLevels(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "tasks.org")
	source := "* TODO Head\n  :PROPERTIES:\n  :ID: 42424242\n  :END:\n  Body paragraph stays.\n"
	if err := os.WriteFile(input, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []exportDetailCase{
		{
			caseName: "full keeps tracking",
			detail:   "full",
			contains: []string{"<!-- ID: 42424242", "Body paragraph stays."},
		},
		{
			caseName: "clean strips tracking",
			detail:   "clean",
			contains: []string{"Body paragraph stays."},
			notIn:    []string{"<!-- ID:", "42424242"},
		},
		{
			caseName: "empty detail defaults to full",
			detail:   "",
			contains: []string{"<!-- ID: 42424242"},
		},
		{
			caseName: "invalid detail errors via catalogue",
			detail:   "bogus",
			wantErr:  fmt.Sprintf(orgmcp_types.INVALID_EXPORT_DETAIL, "bogus"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t, input) })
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
