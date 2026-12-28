---
name: structured-issues
description: Use when creating or restructuring a TODO/PROG issue header in .tasks.org or other org-mcp-managed org/markdown files — Why, gap analysis with evidence, memory, decisions needed, roadmap checkboxes, acceptance, out of scope, structured as subheaders. Applies the compiler-remembers ethos to issue authoring so a future session can resume from the header alone, without re-deriving context.
---

# Structured issue headers

An issue header is long-term memory, not a title. A future
session (human or agent) must be able to pick it up cold and know
why it exists, what the code actually does today, what was already
decided, and what steps remain — without re-probing the codebase.
Structure every issue the same way so that scan is mechanical.

## Template

Sections are **subheaders** under the issue header — not bold
lead-in bullets. Roadmap steps are the one exception: they stay
as direct checkbox bullets of the main header so the header's
`[x/y]` cookie counts them (direct bullets render before
subheaders in the file, so the steps sit up front and the
context sections follow — fine UX, and forced by the model):

```
* TODO <imperative title> [0/N] :tags:
  :PROPERTIES:
  :ID: <assigned>
  :END:
  - [ ] <roadmap step 1 — actionable verb>
  - [ ] <roadmap step 2>
  ** Why
  - <problem + impact>
  ** Gap analysis
  - <current state with evidence>
  ** Memory
  - <durable facts/decisions/pointers>            (optional)
  ** Decisions needed
  - <open question>                                (optional)
  ** Acceptance
  - <testable end-state statement>
  ** Out of scope
  - <explicit non-goals>                           (optional)
```

Section rules:

- **Why** — the problem and who/what it hurts. One or two plain
  bullets. If you cannot write this, the issue is not ready.
- **Gap analysis** — current state *as probed*, with evidence:
  file:line references, probe dates, repro steps for bugs,
  test names that exist or are missing. Claims without evidence
  rot silently; dated evidence can be re-checked cheaply.
- **Memory** (optional, include when true) — facts a future
  session must not rediscover: decisions already made and why,
  gotchas learned the hard way, invariants, commit hashes,
  related item IDs (`90135268` etc.). This is the section that
  makes the issue a memory-restoration entry point.
- **Decisions needed** (optional) — one plain bullet per open
  question. When resolved, *append* a dated resolution
  sub-bullet under the question ("Decision (2026-12-28): stored
  cookie, because …") — never delete the question; the trail
  is the rationale.
- **Roadmap** (direct bullets) — the only checkbox bullets in
  the header, and the only thing the main `[x/y]` cookie counts
  (header progress counts direct checkbox children; plain
  bullets and subheader subtrees don't count). Actionable
  verbs, dependency-ordered, each independently checkable.
  Last step(s) name the verification: which tests, live probe.
- **Acceptance** — testable end-state statements, separate from
  the roadmap (roadmap = how, acceptance = what done looks
  like). Write them so a reviewer can tick them off without
  reading the implementation.
- **Out of scope** (optional) — non-goals in one bullet. Cheap
  insurance against scope creep during implementation.

## Tags

The main header carries topic tags (`:feature:parsing:` etc.);
subheaders inherit them. Tag a *section* subheader only when
the tag is a cross-issue filter you'll actually query:

- **Memory → `:memory:`** (recommended default): makes all
  accumulated knowledge file-wide findable in one tag query —
  that's the point of the section. Bullets inherit it, which
  is intended.
- **Decisions needed → `:design:`** when the decision is
  architectural (the file's existing design tag).
- Why / Gap analysis / Acceptance / Out of scope: **no tags** —
  every issue would carry them, counts become noise, and
  nothing is gained. Tag what you'll filter by, nothing else.

## Org markup, not Markdown

These files are Org (`.org`): emphasis is `*bold*` (single
asterisks), `/italic/`, `=verbatim=` — **never** Markdown
`**bold**`, which renders literally in Org. Section labels are
subheaders, so markup is rarely needed at all; reserve `*...*`
for inline emphasis inside bullet text. (Paired `.md` fixtures
use `**bold**` — markup follows the file format.)

## Sizing

- Flat single header + section subheaders for most issues
  (target ≤ ~12 bullets total).
- Larger issues: the section subheaders *are* the structure;
  split workstreams into their own sub-TODOs under the issue
  (precedent: `30384709` sub-TODOs) or promote sections with
  independent lifecycles to sibling headers (`91925568`
  Decisions/Reporting sub-headers). Older headers mix framing
  checkboxes with implementation checkboxes (`85045833`) — don't
  mass-rewrite history; restructure headers you touch.

## Authoring via tools

- **Prefer one `insert_raw`** for the whole subtree in a single
  call: the content carries the title with its `[0/N]` cookie
  (N = roadmap count) from the beginning, section subheaders,
  roadmap checkboxes and their bullets — no interim empty-cookie
  header and no follow-up cookie fixup. Example (org fragment
  inserted at the root; `format: "md"` for a Markdown file):

  ```json
  {"parent_uid": "0", "format": "org", "content": "* TODO Issue title [0/2]\n- [ ] step one\n- [ ] step two\n** Why\nbecause…\n"}
  ```

  Sections are subheaders; roadmap items are the header's direct
  checkbox bullets (N = their count); subheader bullets stay
  plain. Verify with `query_items` that PROGRESS shows `0/N` —
  if empty, the roadmap bullets aren't direct checkbox children.
- Fallback (incremental adds): `manage_header` add with content
  carrying NO status word (pass `status` separately), no trailing
  cookie yet; `manage_bullet` adds for roadmap (`Unchecked`),
  subheaders via `manage_header` add parented to the issue
  header, their bullets plain. Then append `[0/N]` via a header
  content update — the cookie only shows once the checkbox
  bullets are direct children, so this order matters.
- **Memory maintenance during implementation**: append dated
  findings/decisions under the relevant subheader where they
  happen; check roadmap boxes as steps land. The header trail
  *is* the changelog — no separate one.

## Worked example

`50707196` (Bullet partial progress) in `.tasks.org` follows this
template: roadmap checkboxes on the header (`[0/6]`), then Why /
Gap analysis / Memory (`:memory:`) / Decisions needed /
Acceptance / Out of scope subheaders, all verified via
`query_items`.
