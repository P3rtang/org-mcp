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
- `/orgpins` — clear the resolution cache and refresh previews.

Pinned items render at the top of the sidebar as
`• <STATUS?> <preview> (<uid>)`. Resolution is cached per file mtime;
unresolvable pins (missing file/UID) show as `<uid> (unresolved)`.
Pins persist in plugin storage across restarts.
