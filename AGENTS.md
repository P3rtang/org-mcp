# org-mcp — agent notes

Go MCP server for Org/Markdown files. Build: `go build ./...`.
Test: `go test ./...`. Task tracking lives in `.tasks.org`
(use the org-mcp tools to read/change it, not raw edits).

## GitHub identity: use the bot app

Agent-authored GitHub actions (PR comments/replies, reviews,
pushes) **must** use the `p3rtang-agent[bot]` GitHub App
installation token — never bare `gh`, which is the owner's personal
account. This repo is covered by the app installation; canonical
instructions (minting snippet, per-repo coverage check, secrets
handling, bot-authored push recipe):

`~/projects/llm-editor-plugins/tools/github-app-token/README.md` (§ "For agents")

If minting fails or the repo isn't covered, stop and report instead
of falling back to personal auth.
