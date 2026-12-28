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
// bundled VS Code/Neovim/OpenCode plugin assets and returning the CLI
// instructions printed to stdout.
type pluginInstallSubject interface {
	install(editor, extensionsDir, dataDir, configDir string) (string, error)
	uninstall(editor, extensionsDir, dataDir, configDir string) (string, error)
}

type livePluginInstaller struct{}

func (livePluginInstaller) install(editor, extensionsDir, dataDir, configDir string) (string, error) {
	var output bytes.Buffer
	err := installPlugin(editor, extensionsDir, dataDir, configDir, &output)
	return output.String(), err
}

func (livePluginInstaller) uninstall(editor, extensionsDir, dataDir, configDir string) (string, error) {
	var output bytes.Buffer
	err := uninstallPlugin(editor, extensionsDir, dataDir, configDir, &output)
	return output.String(), err
}

type pluginInstallCase struct {
	caseName string
	editor   string
	setup    func(t *testing.T, installDir string)
	wantErr  bool
	verify   func(t *testing.T, installDir, output string)
}

func (c pluginInstallCase) name() string { return c.caseName }

func (c pluginInstallCase) run(t *testing.T) {
	t.Helper()
	installDir := t.TempDir()
	if c.setup != nil {
		c.setup(t, installDir)
	}
	extensionsDir, dataDir, configDir := "", "", ""
	switch c.editor {
	case "vscode", "vs-code", "code":
		extensionsDir = installDir
	case "nvim", "neovim":
		dataDir = installDir
	case "opencode":
		configDir = installDir
	}
	output, err := pluginInstallSubject(livePluginInstaller{}).install(c.editor, extensionsDir, dataDir, configDir)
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
	registryRaw, err := os.ReadFile(filepath.Join(installDir, "extensions.json"))
	if err != nil {
		t.Fatalf("extensions.json missing after install: %v", err)
	}
	var registry []struct {
		Identifier struct {
			ID string `json:"id"`
		} `json:"identifier"`
		Version          string `json:"version"`
		RelativeLocation string `json:"relativeLocation"`
	}
	if err := json.Unmarshal(registryRaw, &registry); err != nil {
		t.Fatalf("invalid extensions.json after install: %v", err)
	}
	foundRegistered := false
	for _, entry := range registry {
		if entry.Identifier.ID == vsCodeExtensionID {
			foundRegistered = true
			if entry.Version != pluginVersion || entry.RelativeLocation != filepath.Base(destination) {
				t.Errorf("unexpected extension registry entry: %+v", entry)
			}
		}
	}
	if !foundRegistered {
		t.Errorf("extension not registered in extensions.json: %s", registryRaw)
	}
	obsoletePath := filepath.Join(installDir, ".obsolete")
	if raw, err := os.ReadFile(obsoletePath); err == nil {
		var outdated map[string]bool
		if err := json.Unmarshal(raw, &outdated); err != nil {
			t.Fatalf("invalid .obsolete after install: %v", err)
		}
		if outdated[vsCodeExtensionID+"-"+pluginVersion] {
			t.Errorf(".obsolete still marks installed extension removed: %+v", outdated)
		}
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

func verifyOpenCodePluginInstall(t *testing.T, installDir, output string) {
	t.Helper()
	destination := filepath.Join(installDir, "plugins", openCodePinsPluginDir)
	for _, relative := range []string{"index.ts", "tui.tsx", "package.json"} {
		if _, err := os.Stat(filepath.Join(destination, relative)); err != nil {
			t.Errorf("installed plugin missing %s: %v", relative, err)
		}
	}
	if !strings.Contains(output, "Installed OpenCode pins plugin") || !strings.Contains(output, "/orgpin") {
		t.Errorf("install output missing instructions: %q", output)
	}
}

type pluginUninstallCase struct {
	caseName string
	editor   string
	setup    func(t *testing.T, installDir string)
	wantErr  bool
	verify   func(t *testing.T, installDir, output string)
}

func (c pluginUninstallCase) name() string { return c.caseName }

func (c pluginUninstallCase) run(t *testing.T) {
	t.Helper()
	installDir := t.TempDir()
	if c.setup != nil {
		c.setup(t, installDir)
	}
	extensionsDir, dataDir, configDir := "", "", ""
	switch c.editor {
	case "vscode":
		extensionsDir = installDir
	case "nvim":
		dataDir = installDir
	case "opencode":
		configDir = installDir
	}
	output, err := pluginInstallSubject(livePluginInstaller{}).uninstall(c.editor, extensionsDir, dataDir, configDir)
	if c.wantErr {
		if err == nil {
			t.Fatal("expected uninstall error")
		}
		return
	}
	if err != nil {
		t.Fatalf("uninstallPlugin(%q): %v", c.editor, err)
	}
	if c.verify != nil {
		c.verify(t, installDir, output)
	}
}

func TestUninstallPlugin(t *testing.T) {
	cases := []pluginUninstallCase{
		{
			caseName: "vscode uninstall removes extension directory and registry entry while preserving other extensions",
			editor:   "vscode",
			setup: func(t *testing.T, installDir string) {
				t.Helper()
				extensionDir := filepath.Join(installDir, vsCodeExtensionID+"-"+pluginVersion)
				if err := os.MkdirAll(extensionDir, 0o755); err != nil {
					t.Fatal(err)
				}
				registry := `[{"identifier":{"id":"other.extension"},"version":"1.0.0"},{"identifier":{"id":"p3rtang.org-mcp-search"},"version":"0.1.0","relativeLocation":"p3rtang.org-mcp-search-0.1.0"}]`
				if err := os.WriteFile(filepath.Join(installDir, "extensions.json"), []byte(registry), 0o644); err != nil {
					t.Fatal(err)
				}
				obsolete := `{"p3rtang.org-mcp-search-0.1.0":true,"other.extension-1.0.0":true}`
				if err := os.WriteFile(filepath.Join(installDir, ".obsolete"), []byte(obsolete), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			verify: func(t *testing.T, installDir, output string) {
				t.Helper()
				if _, err := os.Stat(filepath.Join(installDir, vsCodeExtensionID+"-"+pluginVersion)); !os.IsNotExist(err) {
					t.Errorf("extension directory still exists")
				}
				raw, err := os.ReadFile(filepath.Join(installDir, "extensions.json"))
				if err != nil {
					t.Fatal(err)
				}
				var entries []struct {
					Identifier struct {
						ID string `json:"id"`
					} `json:"identifier"`
				}
				if err := json.Unmarshal(raw, &entries); err != nil {
					t.Fatalf("invalid extensions.json after uninstall: %v", err)
				}
				if len(entries) != 1 || entries[0].Identifier.ID != "other.extension" {
					t.Errorf("unexpected registry entries after uninstall: %+v", entries)
				}
				obsoleteRaw, err := os.ReadFile(filepath.Join(installDir, ".obsolete"))
				if err != nil {
					t.Fatal(err)
				}
				var obsolete map[string]bool
				if err := json.Unmarshal(obsoleteRaw, &obsolete); err != nil {
					t.Fatal(err)
				}
				if len(obsolete) != 1 || !obsolete["other.extension-1.0.0"] {
					t.Errorf("unexpected .obsolete entries after uninstall: %+v", obsolete)
				}
				if !strings.Contains(output, "Removed VS Code extension") {
					t.Errorf("uninstall output missing confirmation: %q", output)
				}
			},
		},
		{
			caseName: "nvim uninstall removes start package",
			editor:   "nvim",
			setup: func(t *testing.T, installDir string) {
				t.Helper()
				var output bytes.Buffer
				if err := installPlugin("nvim", "", installDir, "", &output); err != nil {
					t.Fatal(err)
				}
			},
			verify: func(t *testing.T, installDir, output string) {
				t.Helper()
				destination := filepath.Join(installDir, "site", "pack", "org-mcp", "start", "org-mcp")
				if _, err := os.Stat(destination); !os.IsNotExist(err) {
					t.Errorf("nvim plugin directory still exists")
				}
				if !strings.Contains(output, "Removed Neovim plugin") {
					t.Errorf("uninstall output missing confirmation: %q", output)
				}
			},
		},
		{
			caseName: "opencode uninstall removes pins plugin directory",
			editor:   "opencode",
			setup: func(t *testing.T, installDir string) {
				t.Helper()
				var output bytes.Buffer
				if err := installPlugin("opencode", "", "", installDir, &output); err != nil {
					t.Fatal(err)
				}
			},
			verify: func(t *testing.T, installDir, output string) {
				t.Helper()
				destination := filepath.Join(installDir, "plugins", openCodePinsPluginDir)
				if _, err := os.Stat(destination); !os.IsNotExist(err) {
					t.Errorf("opencode plugin directory still exists")
				}
				if !strings.Contains(output, "Removed OpenCode pins plugin") {
					t.Errorf("uninstall output missing confirmation: %q", output)
				}
			},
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

func TestInstallPlugin(t *testing.T) {
	cases := []pluginInstallCase{
		{
			caseName: "vscode extension installs with package metadata and syntax-valid entrypoint",
			editor:   "vscode",
			setup: func(t *testing.T, installDir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(installDir, ".obsolete"), []byte(`{"p3rtang.org-mcp-search-0.1.0":true}`), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(installDir, "extensions.json"), []byte(`[{"identifier":{"id":"other.extension"},"version":"1.0.0","relativeLocation":"other.extension-1.0.0"}]`), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			verify: verifyVSCodePluginInstall,
		},
		{
			caseName: "nvim plugin installs start package with plugin and lua modules",
			editor:   "nvim",
			verify:   verifyNvimPluginInstall,
		},
		{
			caseName: "opencode plugin installs pins plugin into global plugins directory",
			editor:   "opencode",
			verify:   verifyOpenCodePluginInstall,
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
