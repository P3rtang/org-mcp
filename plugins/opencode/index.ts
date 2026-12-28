import { Plugin } from "@opencode/plugin"

// Server part placeholder: the org-mcp pins sidebar is implemented
// entirely in the TUI part (./tui). This entrypoint exists so the
// directory follows the standard plugin layout (server + TUI kept
// together) and loads automatically from the global plugins directory.
export default Plugin.define({
  id: "org-mcp.pins",
  setup() {},
})
