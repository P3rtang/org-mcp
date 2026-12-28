package tools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/p3rtang/org-mcp/mcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

type PinInputSchema struct {
	UID   string `json:"uid,omitempty" jsonschema:"description=Item UID to pin in the OpenCode sidebar (positional bullet/text UIDs work too, resolving against the file as loaded)."`
	Path  string `json:"path,omitempty" jsonschema:"description=Org or Markdown file the UID belongs to (default ./.tasks.org); ignored when listing."`
	Unpin bool   `json:"unpin,omitempty" jsonschema:"description=Remove the pin(s) for uid (all files) instead of adding."`
	List  bool   `json:"list,omitempty" jsonschema:"description=List current pins instead of modifying them."`
}

var PinTool = mcp.GenericTool[PinInputSchema]{
	Name:        "pin_item",
	Description: "Pin an Org/Markdown item UID for display in editor sidebars. Pins are stored as absolute {path, uid} pairs in a shared pins file (~/.config/org-mcp/pins.json, override ORG_MCP_PINS_FILE) consumed by per-editor surfaces — the bundled OpenCode pins TUI plugin (`org-mcp plugin install opencode`) and the VS Code Org MCP Search sidebar — so agents in any MCP harness (OpenCode, VS Code/Copilot, Copilot CLI) can pin and list; surfaces watching the file update live. Exactly one action per call: uid alone pins (validated against the file first), uid with unpin=true removes every pin for that UID, list=true returns current pins. Positional UIDs (.b0, .t1) resolve against the file as loaded at call time; after structural edits on disk they may point at a different item on reparse — prefer stable header IDs for long-lived pins.",
	Callback: func(ctx context.Context, input PinInputSchema, options mcp.FuncOptions) (resp []any, err error) {
		input.UID = strings.TrimSpace(input.UID)
		fail := func(format string, args ...any) ([]any, error) {
			return []any{fmt.Sprintf(format, args...)}, nil
		}

		actions := 0
		if input.UID != "" {
			actions++
		}
		if input.List {
			actions++
		}
		if actions != 1 {
			return fail(PIN_ACTION_REQUIRED)
		}

		pins, loadErr := loadPins()
		if loadErr != nil {
			return fail("%v", loadErr)
		}

		if input.List {
			if len(pins) == 0 {
				resp = append(resp, "no pins")
			}
			for _, pin := range pins {
				resp = append(resp, fmt.Sprintf("PIN %s %s", pin.Path, pin.UID))
			}
			resp = append(resp, map[string]any{"pin_count": len(pins)})
			return resp, nil
		}

		if input.Unpin {
			kept := pins[:0]
			removed := 0
			for _, pin := range pins {
				if pin.UID == input.UID {
					removed++
					continue
				}
				kept = append(kept, pin)
			}
			if removed == 0 {
				return fail("UID `%s` was not pinned", input.UID)
			}
			if saveErr := savePins(kept); saveErr != nil {
				return fail("%v", saveErr)
			}
			resp = append(resp, fmt.Sprintf("UNPINNED %s", input.UID), map[string]any{"pin_count": len(kept)})
			return resp, nil
		}

		path := options.ResolvePath(input.Path)
		orgFile, loadErr := mcp.LoadOrgFile(ctx, path)
		if loadErr != nil {
			return fail("ERROR | pin_item: %v", loadErr)
		}
		if _, ok := orgFile.GetUid(NewUid(input.UID)).Split(); !ok {
			return fail(PIN_UID_NOT_FOUND, input.UID, path)
		}

		absPath, absErr := filepath.Abs(path)
		if absErr != nil {
			return fail("ERROR | pin_item: failed to resolve path %s: %v", path, absErr)
		}
		for _, pin := range pins {
			if pin.Path == absPath && pin.UID == input.UID {
				resp = append(resp, fmt.Sprintf("PINNED %s %s", input.UID, absPath), map[string]any{"pin_count": len(pins)})
				return resp, nil
			}
		}
		pins = append(pins, Pin{Path: absPath, UID: input.UID})
		if saveErr := savePins(pins); saveErr != nil {
			return fail("%v", saveErr)
		}
		resp = append(resp, fmt.Sprintf("PINNED %s %s", input.UID, absPath), map[string]any{"pin_count": len(pins)})
		return resp, nil
	},
}
