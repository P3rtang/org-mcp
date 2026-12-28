---
name: render-type-decisions
description: Use when adding a new Render item type or touching central type switches in org-mcp (move parents, bullet children, sibling indexing, level/indent handling, org/markdown rendering, parsing, indexing). Forces an explicit per-type decision at every central switch instead of silently inheriting behavior.
---

# Render type decisions

org-mcp's behavior is governed by several central type switches.
Adding a new `Render` type (or changing an existing one's nature)
silently inherits whatever those switches do today — usually wrong.
Work this checklist deliberately for the new type instead:

## 1. Child-of legality is a per-type method (compile-forced)

Every `Render` type implements `CanBeChildOf(parent Render) bool`:
may this type live under that parent? The compiler rejects a new
`Render` type until it answers, so the decision cannot be
forgotten. Decide for *every* parent kind (root/header/bullet and
any new container), not just bullets — e.g. headers: root+headers
only; text/codeblocks/tables: root+headers+bullets; root itself:
never a child.

The one remaining central predicate is structural:
`orgmcp.CanAcceptChildren(item)` in `predicates.go` (root, headers,
bullets) — used to classify invalid move targets. Never grow a new
inline type switch at a call site when a per-type method or this
predicate belongs.

## 2. Sibling indexing

Positional UIDs derive from a stored sibling index
(`.b<n>`/`.t<n>`/`.c<n>` among non-blank siblings; blanks use their
own `.n<n>` counter). If the type has a positional UID:

- Implement `SetIndex(int)` like Bullet/PlainText/CodeBlock, and
- register it in `reindexChildren` (`orgmcp/move.go`) under the
  correct counter so indexes never desync from slice positions.

## 3. Levels and indents

- Headers: `Header.SetLevel` shifts descendant header levels and
  plain-text indents in one traversal (`shiftDescendantLevels`).
  A new container level must participate or be explicitly excluded.
- PlainText stores indent absolutely and renders it verbatim —
  anything that changes levels must account for stored indents.

## 4. Parsing and rendering (both formats)

- Org frontend (`org_parser.go`) and Markdown frontend
  (`markdown_parser.go`) must both attach the type to the same
  parent. Pre-header content attaches to the root in both — with
  format quirks (e.g. Markdown lazy continuation vs Org flush-left
  text) to check, not assume.
- Renderers: org `Render` and Markdown `RenderMarkdownWithWriter`
  (`renderMarkdownChildren` separators!). Adjacent same-type blocks
  often need inherent separators or they merge on reparse
  (adjacent tables, bullet→text).
- Round-trip test with paired `.org`/`.md` fixtures via
  `testutil.OutlineOf` is the arbiter.

## 5. Indexing side tables

- `TypeName()` must be a stable consumer-facing name (never a Go
  type string like `*orgmcp.Header`); the SQLite index category set
  mirrors these names — extending it may need a schema migration.
- `rebuildIndex` duplicate-UID rejection, location table, and
  `CountNonBlankSiblings` counting all key off the above.

## Rule of thumb

Default deny, explicit allow, decide centrally. If a change needs a
new type switch somewhere, ask whether it belongs in
`predicates.go` (or another central registry) instead — future
readers should find the whole decision in one place.
