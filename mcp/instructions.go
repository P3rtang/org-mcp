package mcp

import "strings"

// HarnessQuirk list of harness specific quirks; matched against clientInfo
// from the MCP initialize request and appended to the base instructions.
type harnessQuirk struct {
	names   []string
	section string
}

var harnessQuirks = []harnessQuirk{
	{
		names: []string{"opencode"},
		section: `
## Known harness quirks (opencode)
The client may mangle escape sequences in tool-call string args before this server receives them (backticks can arrive as close brackets, escaped quotes can be dropped).
When quoting inside bullet text, table cells, or header content, prefer smart quotes over escaped straight quotes.
`,
	},
}

// buildInstructions composes the initialize instructions: the base always
// applies; harness quirks are appended when clientInfo matches.
func buildInstructions(base string, clientName string) string {
	instructions := base
	for _, entry := range harnessQuirks {
		for _, name := range entry.names {
			if strings.Contains(strings.ToLower(clientName), strings.ToLower(name)) {
				instructions += entry.section
				break
			}
		}
	}
	return instructions
}

// baseInstructions is the always-included session guidance (columns doc,
// single-source-of-truth rules). Harness quirk sections are appended on top.
const baseInstructions = `Use org-mcp tools to parse/change org files instead of reading or editing them directly: targeted queries/updates keep the file consistent and save context.

The org-mode file is the single source of truth for both the programmer and the LLM, and long-term memory between sessions: anything not stored there is lost. Every task/step must be added to the document; start implementation by extracting its metadata/statuses with the tools.

## Table format contract
Tools write tables as: #+NAME:/#+TYPE: lines directly BEFORE the rows (org binding), rows indented under their header. Legacy trailing NAME/TYPE still parses (first one binds). Notes:
- flush-left (unindented) tables are not parsed
- two tables under one header need a blank line between them; contiguous | rows are one table
- a table without a NAME gets a random uid that changes on every load until a tool call persists one

## Error conventions & response shapes
Top-level errors are for server failures. Tool-level mistakes (bad op, not found, duplicate, out of range) arrive as per-op response items naming the failure and remedy. Batched tools return one chunk per op with neighborhood context; rows can repeat across chunks and earlier chunks may be superseded — the final on-disk state counts, so re-query when uncertain. An empty response usually means nothing to report.

## Columns
!!IMPORTANT!!
Tools with potentially large output accept columns to return only what's needed. Possible columns:
	- UID: Unique identifier for the org item.
	- TYPE: header, bullet, text, table, codeblock, or file (root).
	- PREVIEW: Short preview (first 60 characters).
	- CONTENT: The item's own rendered line(s) only (a header's title line; children/body not included) — use PREVIEW/queries for children.
	- PARENT: UID of the parent item, if any.
	- LEVEL: Depth level in the org file (1 = top-level header).
	- STATUS: TODO/checkbox status (e.g. TODO, DONE, CHECKED, UNCHECKED).
	- TAGS: Comma-separated tags (inherited from ancestors, deduplicated).
	- PROGRESS: "X/Y", computed only for headers whose title carries an [x/y] cookie (recomputed from children; cookie numbers not echoed). Empty otherwise.
	- CHILDREN_COUNT: Number of direct children.
	- PATH: Hierarchical UID path within its file (e.g. /parent/child).
	- FILE: Absolute path of the org file the item came from. UIDs are only unique within one file — multi-file pass this as path to manage_* tools.
	- PROJECT: Basename of the server working directory that registered the file (search_memory).
	- SCHEDULED: The scheduled date of the header, if any.
	- DEADLINE: The deadline date of the header, if any.
	- CLOSED: The closed date of the header, if any.
	- SCORE: Similarity score (scored searches only; empty otherwise).
	- LANGUAGE: Codeblock language, if any.`
