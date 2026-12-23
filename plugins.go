package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
)

//go:embed plugins/vscode plugins/nvim
var pluginAssets embed.FS

const pluginVersion = "0.1.0"

var pluginCmd = cobra.Command{
	Use:   "plugin",
	Short: "Manage org-mcp editor plugins",
}

var pluginInstallCmd = cobra.Command{
	Use:   "install <vscode|nvim>",
	Args:  cobra.ExactArgs(1),
	Short: "Install the Org MCP Search plugin for VS Code or Neovim",
	Long: `
Installs the bundled Org MCP Search editor plugin.

  vscode  copies the extension into the VS Code extensions directory
          (default ~/.vscode/extensions; override with --extensions-dir)
  nvim    copies the Lua plugin into Neovim's data directory
          (default $XDG_DATA_HOME/nvim or ~/.local/share/nvim;
          override with --data-dir). Requires telescope.nvim.
`,
	RunE: func(cmd *cobra.Command, args []string) error {
		extensionsDir, _ := cmd.Flags().GetString("extensions-dir")
		dataDir, _ := cmd.Flags().GetString("data-dir")
		force, _ := cmd.Flags().GetBool("force")
		if err := guardRunningVSCode(args[0], force); err != nil {
			return err
		}
		return installPlugin(args[0], extensionsDir, dataDir, cmd.OutOrStdout())
	},
}

var pluginUninstallCmd = cobra.Command{
	Use:   "uninstall <vscode|nvim>",
	Args:  cobra.ExactArgs(1),
	Short: "Uninstall the Org MCP Search plugin for VS Code or Neovim",
	Long: `
Removes the installed Org MCP Search editor plugin.

  vscode  removes the extension directory and its extensions.json entry
  nvim    removes the start package from Neovim's data directory
`,
	RunE: func(cmd *cobra.Command, args []string) error {
		extensionsDir, _ := cmd.Flags().GetString("extensions-dir")
		dataDir, _ := cmd.Flags().GetString("data-dir")
		force, _ := cmd.Flags().GetBool("force")
		if err := guardRunningVSCode(args[0], force); err != nil {
			return err
		}
		return uninstallPlugin(args[0], extensionsDir, dataDir, cmd.OutOrStdout())
	},
}

func init() {
	for _, command := range []*cobra.Command{&pluginInstallCmd, &pluginUninstallCmd} {
		command.Flags().String("extensions-dir", "", "Override the VS Code extensions directory")
		command.Flags().String("data-dir", "", "Override the Neovim data directory (stdpath('data'))")
		command.Flags().Bool("force", false, "Run even if VS Code appears to be running")
		pluginCmd.AddCommand(command)
	}
	rootCmd.AddCommand(&pluginCmd)
}

func isVSCodeEditor(editor string) bool {
	switch strings.ToLower(strings.TrimSpace(editor)) {
	case "vscode", "vs-code", "code":
		return true
	default:
		return false
	}
}

func guardRunningVSCode(editor string, force bool) error {
	if force || !isVSCodeEditor(editor) || runtime.GOOS != "linux" {
		return nil
	}
	processes := runningVSCodeProcesses()
	if len(processes) == 0 {
		return nil
	}
	summary := processes[0]
	if len(processes) > 1 {
		summary = fmt.Sprintf("%s plus %d helper process(es)", summary, len(processes)-1)
	}
	return fmt.Errorf("VS Code appears to be running (%s); quit all VS Code windows completely, then retry (or pass --force)", summary)
}

func runningVSCodeProcesses() []string {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	self := os.Getpid()
	found := []string{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		var pid int
		if _, err := fmt.Sscanf(entry.Name(), "%d", &pid); err != nil || pid == self {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil || len(raw) == 0 {
			continue
		}
		argv0 := strings.Split(string(raw), "\x00")[0]
		if argv0 == "" {
			continue
		}
		base := strings.ToLower(filepath.Base(argv0))
		if base == "code" || base == "code-insiders" || base == "codium" || base == "cursor" || strings.Contains(base, "vscode") {
			found = append(found, fmt.Sprintf("%s (pid %d)", filepath.Base(argv0), pid))
		}
	}
	return found
}

func resolveVSCodeExtensionsDir(override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return filepath.Abs(override)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("could not determine home directory: %w", err)
	}
	return filepath.Join(home, ".vscode", "extensions"), nil
}

func resolveNvimDataDir(override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return filepath.Abs(override)
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, "nvim"), nil
	}
	if runtime.GOOS == "windows" {
		if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
			return filepath.Join(local, "nvim-data"), nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("could not determine home directory: %w", err)
	}
	return filepath.Join(home, ".local", "share", "nvim"), nil
}

func installEmbeddedTree(sourceRoot, destinationRoot string) error {
	if err := os.RemoveAll(destinationRoot); err != nil {
		return err
	}
	return fs.WalkDir(pluginAssets, sourceRoot, func(entryPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative := strings.TrimPrefix(entryPath, sourceRoot)
		relative = strings.TrimPrefix(relative, "/")
		if relative == "" {
			relative = "."
		}
		target := filepath.Join(destinationRoot, filepath.FromSlash(relative))
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := pluginAssets.ReadFile(entryPath)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func installPlugin(editor, extensionsDir, dataDir string, output io.Writer) error {
	switch strings.ToLower(strings.TrimSpace(editor)) {
	case "vscode", "vs-code", "code":
		root, err := resolveVSCodeExtensionsDir(extensionsDir)
		if err != nil {
			return err
		}
		destination := filepath.Join(root, fmt.Sprintf("p3rtang.org-mcp-search-%s", pluginVersion))
		if err := installEmbeddedTree("plugins/vscode", destination); err != nil {
			return fmt.Errorf("failed to install VS Code extension: %w", err)
		}
		if err := removeVSCodeObsoleteEntry(filepath.Join(root, ".obsolete")); err != nil {
			return err
		}
		if err := registerVSCodeExtension(filepath.Join(root, "extensions.json"), destination); err != nil {
			return err
		}
		fmt.Fprintf(output, "Installed VS Code extension to %s\n", destination)
		fmt.Fprintln(output, `Quit VS Code completely before installing/updating, then start it again and open "Org MCP Search" from the activity bar.`)
		return nil
	case "nvim", "neovim":
		dataRoot, err := resolveNvimDataDir(dataDir)
		if err != nil {
			return err
		}
		destination := filepath.Join(dataRoot, "site", "pack", "org-mcp", "start", "org-mcp")
		if err := installEmbeddedTree("plugins/nvim", destination); err != nil {
			return fmt.Errorf("failed to install Neovim plugin: %w", err)
		}
		fmt.Fprintf(output, "Installed Neovim plugin to %s\n", destination)
		fmt.Fprintln(output, "Requires telescope.nvim. Restart Neovim, then use :OrgMcpBasket, :OrgMcpIndex, :OrgMcpSearch, and :OrgMcpQuickfix.")
		return nil
	default:
		return fmt.Errorf("unsupported editor %q; expected vscode or nvim", editor)
	}
}

const vsCodeExtensionID = "p3rtang.org-mcp-search"

func uninstallPlugin(editor, extensionsDir, dataDir string, output io.Writer) error {
	switch strings.ToLower(strings.TrimSpace(editor)) {
	case "vscode", "vs-code", "code":
		root, err := resolveVSCodeExtensionsDir(extensionsDir)
		if err != nil {
			return err
		}
		removed := []string{}
		entries, err := os.ReadDir(root)
		if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("failed to read VS Code extensions directory: %w", err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() && strings.HasPrefix(name, vsCodeExtensionID+"-") {
				path := filepath.Join(root, name)
				if err := os.RemoveAll(path); err != nil {
					return fmt.Errorf("failed to remove VS Code extension at %s: %w", path, err)
				}
				removed = append(removed, path)
			}
		}
		if err := removeVSCodeExtensionRegistryEntry(filepath.Join(root, "extensions.json")); err != nil {
			return err
		}
		if err := removeVSCodeObsoleteEntry(filepath.Join(root, ".obsolete")); err != nil {
			return err
		}
		if len(removed) == 0 {
			fmt.Fprintln(output, "VS Code extension was not installed.")
			return nil
		}
		for _, path := range removed {
			fmt.Fprintf(output, "Removed VS Code extension from %s\n", path)
		}
		fmt.Fprintln(output, "Quit VS Code completely before uninstalling, then start it again to finish.")
		return nil
	case "nvim", "neovim":
		dataRoot, err := resolveNvimDataDir(dataDir)
		if err != nil {
			return err
		}
		destination := filepath.Join(dataRoot, "site", "pack", "org-mcp", "start", "org-mcp")
		if _, err := os.Stat(destination); os.IsNotExist(err) {
			fmt.Fprintln(output, "Neovim plugin was not installed.")
			return nil
		} else if err != nil {
			return fmt.Errorf("failed to inspect Neovim plugin at %s: %w", destination, err)
		}
		if err := os.RemoveAll(destination); err != nil {
			return fmt.Errorf("failed to remove Neovim plugin at %s: %w", destination, err)
		}
		// Clean up now-empty org-mcp pack directories; leave site/pack itself.
		for _, dir := range []string{
			filepath.Join(dataRoot, "site", "pack", "org-mcp", "start"),
			filepath.Join(dataRoot, "site", "pack", "org-mcp"),
		} {
			_ = os.Remove(dir)
		}
		fmt.Fprintf(output, "Removed Neovim plugin from %s\n", destination)
		fmt.Fprintln(output, "If you added a lazy.nvim spec pointing at this directory, remove it from your config.")
		return nil
	default:
		return fmt.Errorf("unsupported editor %q; expected vscode or nvim", editor)
	}
}

func removeVSCodeExtensionRegistryEntry(registryPath string) error {
	raw, err := os.ReadFile(registryPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", registryPath, err)
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return fmt.Errorf("failed to parse %s: %w", registryPath, err)
	}
	kept := make([]json.RawMessage, 0, len(entries))
	for _, entry := range entries {
		var identifier struct {
			ID string `json:"id"`
		}
		var metadata struct {
			Identifier struct {
				ID string `json:"id"`
			} `json:"identifier"`
		}
		_ = json.Unmarshal(entry, &metadata)
		_ = json.Unmarshal(entry, &identifier)
		if metadata.Identifier.ID == vsCodeExtensionID || identifier.ID == vsCodeExtensionID {
			continue
		}
		kept = append(kept, entry)
	}
	if len(kept) == len(entries) {
		return nil
	}
	updated, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	if err := os.WriteFile(registryPath, updated, 0o644); err != nil {
		return fmt.Errorf("failed to write %s: %w", registryPath, err)
	}
	return nil
}

func registerVSCodeExtension(registryPath, destination string) error {
	entries := []json.RawMessage{}
	if raw, err := os.ReadFile(registryPath); err == nil {
		if err := json.Unmarshal(raw, &entries); err != nil {
			return fmt.Errorf("failed to parse %s: %w", registryPath, err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("failed to read %s: %w", registryPath, err)
	}
	entry := map[string]any{
		"identifier":       map[string]any{"id": vsCodeExtensionID},
		"version":          pluginVersion,
		"location":         map[string]any{"$mid": 1, "path": destination, "scheme": "file"},
		"relativeLocation": filepath.Base(destination),
	}
	entryRaw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	kept := make([]json.RawMessage, 0, len(entries)+1)
	for _, existing := range entries {
		var metadata struct {
			Identifier struct {
				ID string `json:"id"`
			} `json:"identifier"`
		}
		_ = json.Unmarshal(existing, &metadata)
		if metadata.Identifier.ID == vsCodeExtensionID {
			continue
		}
		kept = append(kept, existing)
	}
	kept = append(kept, entryRaw)
	updated, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	if err := os.WriteFile(registryPath, updated, 0o644); err != nil {
		return fmt.Errorf("failed to write %s: %w", registryPath, err)
	}
	return nil
}

func removeVSCodeObsoleteEntry(obsoletePath string) error {
	raw, err := os.ReadFile(obsoletePath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", obsoletePath, err)
	}
	entries := map[string]bool{}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return fmt.Errorf("failed to parse %s: %w", obsoletePath, err)
	}
	changed := false
	for name := range entries {
		if strings.HasPrefix(name, vsCodeExtensionID+"-") {
			delete(entries, name)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	updated, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	if err := os.WriteFile(obsoletePath, updated, 0o644); err != nil {
		return fmt.Errorf("failed to write %s: %w", obsoletePath, err)
	}
	return nil
}
