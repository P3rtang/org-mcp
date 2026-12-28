package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	orgmcp_types "github.com/p3rtang/org-mcp/orgmcp/types"
)

// Pin is one sidebar-pinned Org/Markdown item: an absolute file path
// plus the item UID within it. The pins file is shared between this
// MCP tool and the bundled OpenCode TUI pins plugin, which watches it
// and mirrors it into its reactive storage for the sidebar slot.
type Pin struct {
	Path string `json:"path"`
	UID  string `json:"uid"`
}

type pinFile struct {
	Pins []Pin `json:"pins"`
}

// ResolvePinsFile locates the shared pins file: ORG_MCP_PINS_FILE
// override, else <user config dir>/org-mcp/pins.json (the same config
// dir layering as the global .env).
func ResolvePinsFile() string {
	if override := strings.TrimSpace(os.Getenv("ORG_MCP_PINS_FILE")); override != "" {
		return override
	}
	if configDir, err := os.UserConfigDir(); err == nil && configDir != "" {
		return filepath.Join(configDir, "org-mcp", "pins.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "org-mcp", "pins.json")
}

func loadPins() ([]Pin, error) {
	path := ResolvePinsFile()
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ERROR | pin_item: failed to read pins file %s: %w", path, err)
	}
	var decoded pinFile
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf(orgmcp_types.PIN_FILE_CORRUPT, path, err)
	}
	return decoded.Pins, nil
}

func savePins(pins []Pin) error {
	path := ResolvePinsFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("ERROR | pin_item: failed to create pins directory: %w", err)
	}
	raw, err := json.MarshalIndent(pinFile{Pins: pins}, "", "  ")
	if err != nil {
		return fmt.Errorf("ERROR | pin_item: failed to encode pins: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return fmt.Errorf("ERROR | pin_item: failed to write pins file %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("ERROR | pin_item: failed to replace pins file %s: %w", path, err)
	}
	return nil
}
