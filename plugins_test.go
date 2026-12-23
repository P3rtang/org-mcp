package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pluginInstallSubject is the interface under test: installing the
// bundled VS Code/Neovim plugin assets and returning the CLI
// instructions printed to stdout.
type pluginInstallSubject interface {
	install(editor, extensionsDir, dataDir string) (string, error)
}

type livePluginInstaller struct{}

func (livePluginInstaller) install(editor, extensionsDir, dataDir string) (string, error) {
	var output bytes.Buffer
	err := installPlugin(editor, extensionsDir, dataDir, &output)
	return output.String(), err
}

type pluginInstallCase struct {
	caseName string
	editor   string
	wantErr  bool
	verify   func(t *testing.T, installDir, output string)
}

func (c pluginInstallCase) name() string { return c.caseName }

func (c pluginInstallCase) run(t *testing.T) {
	t.Helper()
	installDir := t.TempDir()
	extensionsDir, dataDir := "", ""
	switch c.editor {
	case "vscode", "vs-code", "code":
		extensionsDir = installDir
	case "nvim", "neovim":
		dataDir = installDir
	}
	output, err := pluginInstallSubject(livePluginInstaller{}).install(c.editor, extensionsDir, dataDir)
	if c.wantErr {
		if err == nil {
			t.Fatal("expected install error")
		}
		return
	}
	if err != nil {
		t.Fatalf("installPlugin(%q): %v", c.editor, err)
	}
	if c.verify != nil {
		c.verify(t, installDir, output)
	}
}

func verifyVSCodePluginInstall(t *testing.T, installDir, output string) {
	t.Helper()
	destination := filepath.Join(installDir, "p3rtang.org-mcp-search-"+pluginVersion)
	pkgPath := filepath.Join(destination, "package.json")
	raw, err := os.ReadFile(pkgPath)
	if err != nil {
		t.Fatalf("package.json missing: %v", err)
	}
	var pkg map[string]any
	if err := json.Unmarshal(raw, &pkg); err != nil {
		t.Fatalf("invalid package.json: %v", err)
	}
	if pkg["name"] != "org-mcp-search" || pkg["publisher"] != "p3rtang" || pkg["version"] != pluginVersion {
		t.Errorf("unexpected package metadata: %+v", pkg)
	}
	extensionJS := filepath.Join(destination, "extension.js")
	if _, err := os.Stat(extensionJS); err != nil {
		t.Fatalf("extension.js missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(destination, "media", "org-mcp.svg")); err != nil {
		t.Fatalf("activity bar icon missing: %v", err)
	}
	if !strings.Contains(output, "Installed VS Code extension") {
		t.Errorf("install output missing instructions: %q", output)
	}
	if node, err := exec.LookPath("node"); err == nil {
		if cmdOut, err := exec.Command(node, "--check", extensionJS).CombinedOutput(); err != nil {
			t.Errorf("node --check failed: %v\n%s", err, cmdOut)
		}
	}
}

func verifyNvimPluginInstall(t *testing.T, installDir, output string) {
	t.Helper()
	destination := filepath.Join(installDir, "site", "pack", "org-mcp", "start", "org-mcp")
	for _, relative := range []string{
		filepath.Join("plugin", "org_mcp.lua"),
		filepath.Join("lua", "org_mcp", "init.lua"),
	} {
		if _, err := os.Stat(filepath.Join(destination, relative)); err != nil {
			t.Errorf("installed plugin missing %s: %v", relative, err)
		}
	}
	if !strings.Contains(output, "telescope.nvim") || !strings.Contains(output, ":OrgMcpBasket") {
		t.Errorf("install output missing instructions: %q", output)
	}
}

func TestInstallPlugin(t *testing.T) {
	cases := []pluginInstallCase{
		{
			caseName: "vscode extension installs with package metadata and syntax-valid entrypoint",
			editor:   "vscode",
			verify:   verifyVSCodePluginInstall,
		},
		{
			caseName: "nvim plugin installs start package with plugin and lua modules",
			editor:   "nvim",
			verify:   verifyNvimPluginInstall,
		},
		{
			caseName: "unknown editor is rejected",
			editor:   "emacs",
			wantErr:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}
}
