package orgmcp

import (
	"context"
	"fmt"
	"strings"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/result"
)

// OrgFileFromRawContent parses raw content with the front-end selected
// by an explicit format name ("org", "md"/"markdown") into a detached
// fragment tree, for grafting into a destination file via InsertRaw.
// The format is explicit rather than inferred from the destination:
// cross-format paste (a Markdown fragment into an Org file) is the
// headline use case, and a fragment can be valid in both syntaxes.
func OrgFileFromRawContent(ctx context.Context, format string, content string) result.Result[*OrgFile] {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "org":
		return OrgFileFromParser(ctx, NewOrgParser(), strings.NewReader(content))
	case "md", "markdown":
		return OrgFileFromParser(ctx, NewMarkdownParser(), strings.NewReader(content))
	default:
		return result.Err[*OrgFile](fmt.Errorf(INSERT_RAW_INVALID_FORMAT, format))
	}
}

// trimFragmentBlanks drops leading and trailing blank lines from a
// parsed fragment's top level: they carry no placement meaning at a
// graft boundary (the destination supplies its own spacing), while
// blank lines between fragment items are structural and kept.
func trimFragmentBlanks(children []Render) []Render {
	start := 0
	for start < len(children) && children[start].TypeName() == "blank" {
		start++
	}
	end := len(children)
	for end > start && children[end-1].TypeName() == "blank" {
		end--
	}
	return children[start:end]
}

// InsertRaw grafts the top-level items of a parsed fragment (see
// OrgFileFromRawContent) under parent at raw child index rawIndex,
// returning the inserted top-level items. Validation runs before any
// mutation: the parent must accept children, every top-level item
// must be legal under it (per-type CanBeChildOf — e.g. never a header
// under a bullet), and no header ID in the fragment may already exist
// in the destination. On rejection the destination tree is untouched.
// Grafted headers are level-shifted so the subtree nests under the
// parent (relative levels preserved, like a cross-parent move), and
// the destination index is rebuilt so new items resolve immediately.
func (of *OrgFile) InsertRaw(parent Render, fragment *OrgFile, rawIndex int) ([]Render, error) {
	if fragment == nil {
		return nil, fmt.Errorf(INSERT_RAW_EMPTY_FRAGMENT)
	}
	items := trimFragmentBlanks(fragment.Children())
	if len(items) == 0 {
		return nil, fmt.Errorf(INSERT_RAW_EMPTY_FRAGMENT)
	}
	if !parent.CanAcceptChildren() {
		return nil, fmt.Errorf(INSERT_RAW_INVALID_PARENT, parent.Uid(), parent.TypeName())
	}
	for _, item := range items {
		if item.TypeName() == "blank" {
			continue
		}
		if !item.CanBeChildOf(parent) {
			return nil, fmt.Errorf(INSERT_RAW_ILLEGAL_CHILD, item.TypeName()+" `"+item.Preview(60)+"`", parent.TypeName(), parent.Uid())
		}
	}
	// Persisted header IDs must not collide with the destination;
	// parsed headers always carry an ID (generated when absent), so
	// this is the fragment-vs-file uniqueness check. Fragment-
	// internal duplicates were already rejected by the parse.
	// Empty-title headers are rejected too: both syntaxes tolerate
	// them syntactically, but every add tool refuses empty content,
	// and a graft should not smuggle one in.
	var checkIDs func(r Render) error
	checkIDs = func(r Render) error {
		if header, ok := r.(*Header); ok {
			if strings.TrimSpace(header.Content) == "" {
				return fmt.Errorf(INSERT_RAW_EMPTY_HEADER)
			}
			if id := header.Uid(); id != NewUid("") {
				if _, found := of.GetUid(id).Split(); found {
					return fmt.Errorf(INSERT_RAW_ID_COLLISION, id)
				}
			}
		}
		for _, child := range r.Children() {
			if err := checkIDs(child); err != nil {
				return err
			}
		}
		return nil
	}
	for _, item := range items {
		if err := checkIDs(item); err != nil {
			return nil, err
		}
	}
	if rawIndex < 0 || rawIndex > len(parent.Children()) {
		return nil, fmt.Errorf(INDEX_OUT_OF_RANGE, rawIndex, len(parent.Children()))
	}

	// Graft. SetParent first (plain text bumps its indent to the new
	// parent's child indent there), level-shift top-level headers so
	// the subtree nests under the parent, then insert in order —
	// Insert reindexes the parent's positional UIDs after each step.
	for _, item := range items {
		if err := item.SetParent(parent); err != nil {
			return nil, err
		}
		if header, ok := item.(*Header); ok {
			header.SetLevel(parent.Level() + 1)
		}
	}
	for i, item := range items {
		if err := parent.Insert(rawIndex+i, item); err != nil {
			return nil, err
		}
	}

	// Rebuild the UID index from the grafted tree: registers the new
	// items for immediate resolution and rejects any remaining
	// duplicate UID (e.g. a named codeblock/table colliding with a
	// same-named sibling) file-wide. Callers must not write the file
	// when this errors.
	if err := of.rebuildIndex(); err != nil {
		return nil, err
	}

	return items, nil
}
