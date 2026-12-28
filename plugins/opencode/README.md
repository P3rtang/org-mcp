# Org MCP Pins (OpenCode TUI plugin)

Pins Org/Markdown item UIDs in the OpenCode session sidebar so key
tasks stay visible and referenceable during a session.

## Install

```sh
org-mcp plugin install opencode
```

Copies this directory to `~/.config/opencode/plugins/org-mcp-pins/`
(OpenCode auto-discovers global plugins). Restart OpenCode. Requires
the `org-mcp` binary on `PATH` (used to resolve UIDs via
`org-mcp item`). To uninstall: `org-mcp plugin uninstall opencode`.

## Usage

- `/orgpin <uid> [path]` (or the "Org MCP: Pin item by UID" palette
  command) — pin an item. Without arguments you are prompted for the
  UID and file (defaults to `<workspace>/.tasks.org`). The UID is
  validated with `org-mcp item` before pinning.
- `/orgunpin <uid>` — remove pins with that UID.
- `/orgpins` — open the pins panel: `j`/`k` or mouse-click navigate pins, the selected item's source lines are shown, `f` toggles fullscreen, `q` closes. Sidebar pin entries are clickable too (opens the panel at that pin). `/orgpinsrefresh` clears the resolution cache and refreshes previews.

Pinned items render at the top of the sidebar as
`• <STATUS?> <preview> (<uid>)`. Resolution is cached per file mtime;
unresolvable pins (missing file/UID) show as `<uid> (unresolved)`.

The pins panel syntax-highlights both formats: Markdown via
OpenTUI's bundled Tree-sitter grammar, Org via the vendored
`tree-sitter-org` WASM parser + custom `highlights.scm` in
`grammars/` (from `@krisfremen/tree-sitter-org` 1.3.7, MIT; see
`grammars/LICENSE.tree-sitter-org`), registered on OpenTUI's shared
Tree-sitter client at plugin setup.

## Shared pins file (agent pinning)

The VS Code Org MCP Search sidebar renders the same file. Pins are stored in `~/.config/org-mcp/pins.json`
(`{"pins": [{"path": "/abs/file.org", "uid": "..."}]}`; override with
the `ORG_MCP_PINS_FILE` environment variable or the `pinsFile` plugin
option). The plugin watches this file and mirrors it into its sidebar
storage, and the org-mcp MCP tool `pin_item` writes it — so the agent
can pin/unpin items on your behalf (`pin_item` with `uid`,
`uid` + `unpin: true`, or `list: true`) and they appear in the sidebar
immediately. Prefer stable header IDs for long-lived pins: positional
bullet/text UIDs re-derive on reparse after structural edits.
