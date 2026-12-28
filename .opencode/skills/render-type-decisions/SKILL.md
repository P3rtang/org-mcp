---
name: render-type-decisions
description: Use when adding a new Render item type or touching central type switches in org-mcp (move parents, bullet children, sibling indexing, level/indent handling, org/markdown rendering, parsing, indexing). Applies the compiler-remembers ethos — encode per-type decisions so missing one fails the build instead of relying on grep or memory to find every switch.
---

# Render type decisions

Ethos first (see the global `compiler-remembers` skill): the
compiler must carry this checklist, not your memory. If a design
here relies on someone remembering to grep for a type switch,
that's the bug — restructure it so the type system forces the
decision. The checklist below is what that looks like applied to
org-mcp's `Render` types; most of it is already encoded
mechanically, and your job when adding a type is to *answer the
compiler's questions deliberately*, not to hunt switches down.

## 1. Child-of legality is a per-type method (compile-forced)

Every `Render` type implements `CanBeChildOf(parent Render) bool`:
may this type live under that parent? The compiler rejects a new
`Render` type until it answers, so the decision cannot be
forgotten. Decide for *every* parent kind (root/header/bullet and
any new container), not just bullets — e.g. headers: root+headers
only; text/codeblocks/tables: root+headers+bullets; root itself:
never a child.

The parent-side question is likewise a per-type method:
`CanAcceptChildren() bool` — can items be moved under this type at
all? (root/headers/bullets: true; leaves: false). Both methods
together mean a new type cannot compile until it has explicitly
answered both "where can I live?" and "can anything live under
me?". Never grow a new inline type switch at a call site when a
per-type method belongs.

## 2. Sibling indexing

Positional UIDs derive from a stored sibling index
(`.b<n>`/`.t<n>`/`.c<n>`/`.d<n>` among positional siblings — headers
consume no positional index, render order is body-before-headers;
blanks use their own `.n<n>` counter). If the type has a positional UID:

- Implement `SetIndex(int)` like Bullet/PlainText/CodeBlock, and
- register it in `reindexChildren` (`orgmcp/move.go`) under the
  correct counter so indexes never desync from slice positions.

## 3. Levels and indents

- Headers: `Header.SetLevel` shifts descendant header levels and
  plain-text indents in one traversal (`shiftDescendantLevels`).
  A new container level must participate or be explicitly excluded.
- PlainText stores its source indent, but parented text derives
  render indent from the parent chain (detached text keeps the
  stored value) — level shifts still adjust the stored field for
  the detached case.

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

Default deny, explicit allow, decide in the type. If a change
needs a new type switch somewhere, ask whether the compiler can
be made to ask the question instead of a human grepping for it.
