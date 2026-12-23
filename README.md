# org-mcp

<p>
  <a href="https://github.com/p3rtang/org-mcp/blob/main/LICENSE"><img src="https://img.shields.io/github/license/p3rtang/org-mcp" alt="License"></a>
</p>

An MCP (Model Context Protocol) server that gives AI models direct access to your Emacs Org-mode files. Build AI-powered workflows on top of one of the most powerful plain-text task management systems in existence.

## Why org-mcp?

If you already use Emacs Org-mode, you know its power. But now you can supercharge it with AI:

- **AI-Assisted Task Management** - Let AI help organize, prioritize, and manage your org files
- **Semantic Search** - Find relevant headers using natural language queries
- **Automated Metadata** - Automatically set timestamps, properties, and status changes
- **Bridge to Modern AI Tools** - Connect Claude, GPT, or any MCP-compatible AI to your existing org workflow
- **Persistent memory** - Stable UIDs and structured metadata ensures a consistent experience across interactions

## Two Modes

org-mcp operates in two distinct modes depending on your needs:

### MCP Server Mode (`serve`)

The default mode. Connect org-mcp to your AI editor (Zed, VS Code, Cursor, etc.) and interact with your org files through AI conversation.

```bash
# Run as MCP server
./org-mcp serve
```

When running in MCP mode, the server listens for JSON-RPC messages on stdin and responds on stdout. This is the mode to use when integrating with AI assistants.

Relative paths and the default `./.tasks.org` resolve against a *workspace root*. Some harnesses (notably VS Code) launch MCP servers with the server's install directory as cwd, so the server also captures the workspace the client reports at `initialize` time (`workspaceFolders`/`rootUri`). Precedence: explicit `--workspace <dir>` flag > client-reported workspace > process cwd. The resolved workspace also drives the index `PROJECT` label and `.env` loading (see below).

### Export Mode (`export`)

Convert Org files to Markdown for sharing or publishing.

```bash
# Export to markdown (default input: .tasks.org, output: stdout)
./org-mcp export

# Custom input/output
./org-mcp export --input my-tasks.org --output README.md

# Strip tracking comments (IDs, properties, schedules, block names)
./org-mcp export -i my-tasks.org --detail clean

# Export every item as a CSV table instead of Markdown
./org-mcp export -i my-tasks.org -f table
```

Flags: `-i/--input`, `-o/--output`, `-f/--format` (`markdown` default, or `table`), and `--detail full|clean` (default `full` keeps the tracking comments write-back needs; `clean` strips them for human-facing output). Input format is selected by extension (`.org`, `.md`, `.markdown`); in-place Org→Markdown export onto the same path is refused.

### Other CLI commands

```bash
./org-mcp embed -i .tasks.org        # (re)generate embeddings, mirroring them into the index
./org-mcp prune-index                # forget registered files that no longer exist on disk
./org-mcp prune-index --all          # clear the whole index (files are never touched)
./org-mcp migrate-index              # apply/report SQLite index migrations
./org-mcp migrate-index down         # roll back the latest index migration
```

`--workspace <dir>` is a persistent flag for `serve`/`export` (works before or after the subcommand) and pins the workspace root described above.

MCP tools also accept `.md` / `.markdown` file paths directly: files are parsed with
the Markdown front-end and edits are written back as Markdown, so exported files
can be edited and managed without a separate import step.

## Features

| Tool | Description |
|------|-------------|
| `manage_header` | Create, update, remove headers with full status tracking (TODO -> PROG -> DONE) |
| `manage_bullet` | Add, remove, complete, toggle checklist items |
| `manage_text` | Add or update plain text content within headers |
| `manage_code_block` | Add, update, remove `#+BEGIN_SRC` blocks (named blocks included) |
| `manage_table` | Create tables and add/update/remove rows and columns |
| `query_table` | Read tables by range/column selectors, or with SQL — `SELECT` queries calculate; `INSERT`/`UPDATE`/`DELETE`/`ALTER` execute **and persist back** into the table and file (typed by the `#+TYPE:` row, under the full uid, short name, or `t`) |
| `query_items` | Query items with filters (status/tags/text/date), pagination, and return token-efficient CSV |
| `vector_search` | Semantic search using embeddings (`item` and `depth1` rows, max-scored) |
| `regenerate_embeddings` | Regenerate the embeddings file so `vector_search` sees recent edits |
| `search_memory` | Search across every org file registered in the central SQLite index (tags/status/text filters, optional semantic ranking, optional header-aggregation trial) |
| `status_overview` | Get a summary of task statuses and a list of tags in use |

Embeddings are generated with the `regenerate_embeddings` tool (or the equivalent `./org-mcp embed` CLI command) against a local Ollama server (`/api/embed`). Each source gets a sibling `<source>_embeddings.json` file (for example `tasks.org_embeddings.json` and `tasks.md_embeddings.json`, so sibling Org/Markdown files do not collide; legacy Org `tasks_embeddings.json` files are still read). Unchanged items reuse their previous vectors (tracked in a `<source>_embeddings.hashes.json` sidecar), so regenerating after small edits is fast; a first generation still embeds every item before returning, which can take a while on larger files and may hit tool-call timeouts in some harnesses — for large org files prefer the CLI. The model defaults to `qwen3-embedding:0.6b` and can be changed with the `ORG_MCP_EMBED_MODEL` environment variable (e.g. `embeddinggemma`); `ORG_MCP_OLLAMA_URL` overrides the endpoint (default `http://localhost:11434`). The same environment must be set for the server process so `vector_search` queries use the same model. Switching models requires regenerating embeddings — vectors from different models are not comparable. At session start (MCP `initialize`) the server also background-refreshes stale embeddings for index files registered under its project — incrementally, and only for files that already have a hashes sidecar (cold first generations stay explicit). Semantic searches (`vector_search` and `search_memory` with a query) likewise re-embed changed items in-call before ranking them, under the same sidecar/model gates, so edits made during a session do not decay out of search results; disable both with `ORG_MCP_AUTO_EMBED=off`.

### Embedding methods

Every item can carry up to two embedding rows, distinguished by *method*. Both are generated together by `regenerate_embeddings`, stored as separate rows keyed by `(file, uid, model, method)` in the index and as method-qualified keys in the sibling embeddings JSON (`uid` for `item`, `uid\\u0000depth1` for `depth1`), and scored together (see below).

| Method | Content embedded | Which items | Invalidated by |
| ------ | ---------------- | ----------- | -------------- |
| `item` | The item's own rendered content at depth 0 (a header's title line, a bullet's own line, a text line, a table/codeblock in full) | Every non-root, non-blank item | Any change to the item's own content |
| `depth1` | The item rendered at depth 1: its own content **plus its direct children's own content** (grandchildren excluded) | Any item with children — headers and bullets with sub-bullets alike; leaf items have no `depth1` row (identical to `item`) | Any change to the item or to any direct child |

Scoring takes the **max over the item's methods** (dimension-guarded like all scoring): a parent can rank by its own line or by its immediate context, whichever matches the query better, while leaves rank exactly as before. Callers can choose per search with `embedding_method`: `depth1` (default, max over both rows) for context/section finds, or `node` (item rows only) for exact own-content matches — available on both `vector_search` and `search_memory`. Generation is incremental per row (the hashes sidecar is keyed the same way, so changing one bullet re-embeds only that bullet plus its parent's `depth1` row), requests are chunked (32 items per Ollama call, so large regenerations cannot crash the runner with one oversized batch), and switching models (`ORG_MCP_EMBED_MODEL`) invalidates all rows, as vectors from different models are not comparable.

On top of per-item scoring, `search_memory` offers an opt-in trial (`header_aggregation`): with `max` or `topk` (`header_topk`, default 3) a parent item's score is raised to the max / top-k-mean of its **direct children's** scores, and only parent items (items with children) are returned — one slot per subtree root, annotated with the best contributing child (`Note: <uid> aggregated from direct child <uid> (score …)`). Blind trials on corpora up to ~12,800 items found aggregation never beat plain per-item ranking for finding the target item, so it stays opt-in with plain ranking as the default; it may still suit section-browsing queries.

The server also reads `.env` files, layered by ascending precedence: the per-user global config (`<UserConfigDir>/org-mcp/.env` — `%AppData%\org-mcp\.env` on Windows, `~/.config/org-mcp/.env` elsewhere), then a local `.env` in the working directory / client workspace, then variables already set in the real environment (which always win). See `.env.example` for the template. Bullet markers are configurable there: plain bullets render with `*` by default (visually distinct from checkbox bullets, which render with `-`); `ORG_MCP_PLAIN_BULLET_MARKER` and `ORG_MCP_CHECKBOX_BULLET_MARKER` accept `star`, `dash`, or `keep` (preserve the bullet's existing marker on conversion); parsed bullets always keep the marker used in the source file.

Every file the server loads or writes is also registered in a central SQLite index (`<user cache>/org-mcp/index.sqlite`, override with `ORG_MCP_INDEX_DB`, disable with `off`), holding all items with tags/status as indexed columns plus embeddings mirrored at regeneration time. `search_memory` queries that index across all known files; before searching it refreshes files whose mtime/size changed (hand edits included), never creating embeddings implicitly — `regenerate_embeddings` stays the only place vectors are made. Files that have vanished from disk are excluded from search but kept registered; `./org-mcp prune-index` forgets them entirely, and `./org-mcp prune-index --all` empties the index (org files and their sibling embeddings files are untouched either way). Schema changes ship as numbered migrations (`orgmcp/sqlite/indexdb/migrations/`, applied on open and tracked in `schema_migrations`); `./org-mcp migrate-index` applies and reports them explicitly. `search_memory` results carry a `PROJECT` column (basename of the workspace root resolved by the server that registered the file — see workspace resolution above) and accept a `scope` of `all` (default), `path` (restrict to `path`/`paths`) or `project` (restrict to one project label, defaulting to this server's own).

- **Full support for basic org mode items**: Properties, tags, scheduled/deadline dates, CLOSED timestamps
- **CSV Output**: All query results return CSV for maximum token efficiency
- **ID Persistence**: Stable UIDs for headers that survive across operations
- **Structured Metadata**: Automatic property drawer management
- **Markdown round-trip**: `.md` files are first-class (same tools, Markdown written back; blank lines preserved as items)
- **SQL table editing**: `query_table` SQL mutations persist into the table structure and file, typed by `#+TYPE:`
- **Memory search**: every loaded file joins a central SQLite index, searchable across files/projects without naming paths

## Quick Start

### 1. Build the Server

```bash
go build -o org-mcp .
```

### 2. Configure Your Editor

#### Zed

Add to your `~/.config/zed/settings.json`:

```json
{
  "mcp_servers": {
    "org-mcp": {
      "command": "/path/to/org-mcp",
      "args": ["serve"]
    }
  }
}
```

#### VS Code / Cursor

Use the MCP client extension and configure:

```json
{
  "mcpServers": {
    "org-mcp": {
      "command": "/path/to/org-mcp",
      "args": ["serve"]
    }
  }
}
```

(VS Code launches MCP servers with the install directory as cwd; org-mcp detects the workspace from the client at startup, so no extra config is normally needed. Pin it explicitly with `"args": ["--workspace", "/path/to/project", "serve"]` if your harness reports no workspace.)

### 3. Start Chatting with AI

```
AI: Show me my TODO tasks
[org-mcp returns CSV of all TODO items]

AI: Mark task 12345 as DONE
[org-mcp updates status and sets CLOSED timestamp]

AI: Add a new task for reviewing PRs
[org-mcp creates new header with TODO status]

AI: Could you find the most relevant notes about "debugging tips"?
[org-mcp performs vector search and returns top results]

AI: What is scheduled for next week?
[org-mcp queries for items with scheduled dates in the next 7 days]
```

## Usage Examples

### Query Tasks by Status

```json
{
  "items": [{"status": "TODO"}],
  "columns": ["UID", "STATUS", "PREVIEW", "TAGS"]
}
```

### Create a New Header

```json
{
  "headers": [{
    "content": "Review PR #42",
    "status": "TODO",
    "method": "add",
    "uid": "root"
  }]
}
```

### Update Header Status

```json
{
  "headers": [{
    "method": "update",
    "status": "DONE",
    "uid": "12345"
  }]
}
```

### Semantic Search

```json
{
  "query": "debugging tips",
  "top_n": 5
}
```

## Environment Variables

| Variable | Description |
|----------|-------------|
| `ORG_MCP_EMBED_MODEL` | Embedding model (default `qwen3-embedding:0.6b`); switching requires regenerating embeddings |
| `ORG_MCP_OLLAMA_URL` | Ollama endpoint (default `http://localhost:11434`) |
| `ORG_MCP_AUTO_EMBED` | Set to `off` to disable automatic embeddings refresh (session-start background refresh and heal-on-search) |
| `ORG_MCP_INDEX_DB` | Central index path (default `<user cache>/org-mcp/index.sqlite`); `off` disables the index |
| `ORG_MCP_PLAIN_BULLET_MARKER` | Marker for created plain bullets: `star` (default), `dash`, or `keep` |
| `ORG_MCP_CHECKBOX_BULLET_MARKER` | Marker for created checkbox bullets: `dash` (default), `star`, or `keep` |
| `MARKDOWN_COLOR` | Render markdown with github compatible colors |

Most of these can also be set in a `.env` file (global config < local cwd/workspace `.env` < real environment) — see `.env.example`.

## Command-Line Options

```bash
org-mcp -h
```

## Example Use Cases

- **AI Project Manager**: Let AI read your org file, suggest priorities, and update tasks
- **Meeting Notes**: AI summarizes conversations and creates action items in org format
- **Knowledge Base**: Vector search your org files for instant answers
- **Automated Workflows**: AI can trigger status changes, add tags, or schedule tasks
- **Writing Assistant**: Use AI to help structure and organize org documents
- **Persistent Memory**: With stable UIDs and structured metadata, AI can maintain context across interactions, making it ideal for long-term task management and knowledge retention.

## Related

- [Emacs Org-mode](https://orgmode.org/) - The world's best plain-text task management system
- [Model Context Protocol](https://spec.modelcontextprotocol.io/) - Open protocol for AI tool integration
