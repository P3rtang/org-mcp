package tools

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/itertools"
	"github.com/p3rtang/org-mcp/utils/option"
)

// InsertRawInputSchema is the single insert_raw operation: parse
// content in the given format (org or md) and graft the resulting
// subtree under parent_uid, translated to the destination file's
// format on save. Addressing reuses move_item semantics
// (target_index among non-blank children, before_uid/after_uid
// anchors, position top/bottom); with no addressing mode the
// fragment appends at the bottom of the parent.
type InsertRawInputSchema struct {
	ParentUID    string              `json:"parent_uid" jsonschema:"description=UID of the parent under which to insert the parsed content ('0' targets the file root: top-level/preamble content).,required=true"`
	Format       string              `json:"format" jsonschema:"description=Syntax of content: org or md (markdown accepted). Explicit — never inferred from the destination file.,enum=org;md;markdown,required=true"`
	Content      string              `json:"content" jsonschema:"description=Raw org or markdown content to parse and insert (headers, bullets, text, tables, codeblocks).,required=true"`
	TargetIndex  *int                `json:"target_index,omitempty" jsonschema:"description=Index among the parent's non-blank children (0-based, like positional UIDs) at which to insert; count appends at the end."`
	BeforeUID    string              `json:"before_uid,omitempty" jsonschema:"description=UID of the child of parent_uid before which to insert."`
	AfterUID     string              `json:"after_uid,omitempty" jsonschema:"description=UID of the child of parent_uid after which to insert."`
	Position     string              `json:"position,omitempty" jsonschema:"description=Semantic target: top (first non-blank child) or bottom (last).,enum=top;bottom"`
	Path         string              `json:"path,omitempty" jsonschema:"description=Org or Markdown file to modify (default ./.tasks.org).,required=false"`
	ShowDiff     bool                `json:"show_diff,omitempty" jsonschema:"description=Return the diff of changes made.,default=false"`
	ShowAffected option.Option[bool] `json:"show_affected,omitempty" jsonschema:"description=Include affected items (and children) in response.,default=true,required=false"`
	Columns      []*orgmcp.Column    `json:"columns,omitempty" jsonschema:"description=Output columns; default [UID; PREVIEW]."`
}

func (t *InsertRawInputSchema) modeCount() int {
	modes := 0
	if t.TargetIndex != nil {
		modes++
	}
	if t.BeforeUID != "" {
		modes++
	}
	if t.AfterUID != "" {
		modes++
	}
	if t.Position != "" {
		modes++
	}
	return modes
}

// insertRawCollectAffected walks an inserted item's subtree into the
// affected set (the root is never reported, like move_item; blank
// lines are structural spacing, not affected content).
func insertRawCollectAffected(res *ApplyResult, item Render) {
	if _, isRoot := item.(*orgmcp.OrgFile); isRoot {
		return
	}
	if _, isBlank := item.(*orgmcp.BlankLine); isBlank {
		return
	}

	res.affectedItems[item.Uid()] = item

	for _, child := range item.Children() {
		insertRawCollectAffected(res, child)
	}
}

// assertInsertRawInput runs the input-only insert_raw assertions
// (all checkable before loading the file); the callback checks the
// returned error and returns through fail(). Placement assertions
// that need the loaded tree live in assertInsertRawPlacement.
func assertInsertRawInput(input InsertRawInputSchema) error {
	switch strings.ToLower(strings.TrimSpace(input.Format)) {
	case "org", "md", "markdown":
	default:
		return fmt.Errorf(INSERT_RAW_INVALID_FORMAT, input.Format)
	}

	if strings.TrimSpace(input.Content) == "" {
		return fmt.Errorf(INSERT_RAW_EMPTY_CONTENT)
	}

	if input.ParentUID == "" {
		return fmt.Errorf(INSERT_RAW_EMPTY_PARENT)
	}

	if modes := input.modeCount(); modes > 1 {
		return fmt.Errorf(INSERT_RAW_MODE_CONFLICT, modes)
	}

	if input.Position != "" && input.Position != "top" && input.Position != "bottom" {
		return fmt.Errorf(INSERT_RAW_INVALID_POSITION, input.Position)
	}

	return nil
}

// assertInsertRawPlacement resolves the raw insertion index from
// the input's addressing mode and asserts the slot is addressable
// (anchor exists and is a child of the parent, target_index in
// range). The unrepresentable-slot assertion runs in the callback
// right after, since it needs the parsed fragment.
func assertInsertRawPlacement(input InsertRawInputSchema, orgFile *orgmcp.OrgFile, parent Render) (int, error) {
	children := parent.Children()
	rawIndex := len(children)

	switch {
	case input.TargetIndex != nil:
		maxValid := moveNonBlankCount(parent)
		if *input.TargetIndex < 0 || *input.TargetIndex > maxValid {
			return 0, fmt.Errorf(INSERT_RAW_INDEX_OUT_OF_RANGE, *input.TargetIndex, parent.Uid(), maxValid)
		}
		rawIndex = moveRawIndexForNonBlank(children, *input.TargetIndex)

	case input.BeforeUID != "" || input.AfterUID != "":
		anchorUID := input.BeforeUID
		if anchorUID == "" {
			anchorUID = input.AfterUID
		}

		anchor, found := orgFile.GetUid(NewUid(anchorUID)).Split()
		if !found {
			return 0, fmt.Errorf(INSERT_RAW_ANCHOR_NOT_FOUND, anchorUID)
		}

		if !moveIsChild(parent, anchor) {
			return 0, fmt.Errorf(INSERT_RAW_ANCHOR_NOT_IN_PARENT, anchorUID, parent.Uid())
		}

		rawIndex = moveRawIndexOf(children, anchor)
		if input.AfterUID != "" {
			rawIndex++
		}

	case input.Position == "top":
		rawIndex = moveRawIndexForNonBlank(children, 0)
	}

	return rawIndex, nil
}

var InsertRawTool = mcp.GenericTool[InsertRawInputSchema]{
	Name:        "insert_raw",
	Description: "Insert raw org/markdown content under a parent in one call: content is parsed in the explicit format (org or md — never inferred from the destination) and grafted under parent_uid, rendering in the destination file's format on save, so a Markdown subtree can be pasted into an Org file and vice versa. Headers in the fragment nest under the parent with relative levels preserved; a header fragment under a bullet parent is rejected, as is any fragment whose header IDs already exist in the destination — rejections are atomic: the file is not written. Position addressing matches move_item (target_index among the parent's non-blank children, before_uid/after_uid anchors, position top/bottom); with no addressing mode the fragment appends at the bottom. parent_uid `0` targets the file root; leaf items (text, tables, codeblocks) cannot be parents. Affected items (the inserted subtree and the parent) are reported with their new UIDs; positional UIDs of existing siblings may shift, so re-query after structural changes. Explicit position addressing that file syntax cannot represent (body content renders before subheaders — see move_item) is rejected with an explanatory error and nothing is inserted; omitting addressing appends. show_diff returns the file diff of the change.",
	Callback: func(ctx context.Context, input InsertRawInputSchema, options mcp.FuncOptions) (resp []any, err error) {
		fail := func(e error) ([]any, error) {
			return []any{e.Error()}, nil
		}

		if err := assertInsertRawInput(input); err != nil {
			return fail(err)
		}

		path := options.ResolvePath(input.Path)

		orgFile, err := mcp.LoadOrgFile(ctx, path)
		if err != nil {
			return nil, err
		}

		parent, ok := orgFile.GetUid(NewUid(input.ParentUID)).Split()
		if !ok {
			return fail(fmt.Errorf(INSERT_RAW_PARENT_NOT_FOUND, input.ParentUID))
		}
		if !parent.CanAcceptChildren() {
			return fail(fmt.Errorf(INSERT_RAW_INVALID_PARENT, parent.Uid(), parent.TypeName()))
		}

		fragment, err := orgmcp.OrgFileFromRawContent(ctx, input.Format, input.Content).Split()
		if err != nil {
			return fail(err)
		}

		// Resolve the raw insertion index with move_item addressing.
		// No mode (or position bottom) appends at the end.
		children := parent.Children()
		rawIndex, err := assertInsertRawPlacement(input, orgFile, parent)
		if err != nil {
			return fail(err)
		}

		// Explicit addressing promises an exact slot; reject slots
		// file syntax cannot represent (body content renders before
		// subheaders) instead of silently landing elsewhere. The
		// default append (no addressing mode) is exempt: it means
		// "append to the parent" and lands at the end of the body
		// group by render design.
		if input.modeCount() > 0 && !placementRepresentable(splicedSequence(children, nil, rawIndex, fragment.Children()...)) {
			return fail(fmt.Errorf(INSERT_RAW_UNREPRESENTABLE, parent.TypeName(), parent.Uid()))
		}

		res := ApplyResult{affectedItems: make(map[Uid]Render)}
		inserted, err := orgFile.InsertRaw(parent, fragment, rawIndex)
		if err != nil {
			// Atomic rejection: nothing is written when the graft
			// fails validation (illegal child type, ID collision,
			// empty fragment). The destination file on disk is
			// byte-identical to before the call.
			return fail(err)
		}
		for _, item := range inserted {
			insertRawCollectAffected(&res, item)
		}

		moveAddAffected(&res, parent)

		if input.ShowAffected.UnwrapOr(true) {
			locationTable := orgFile.BuildLocationTable()
			ordered := append([]Render{}, itertools.Collect(maps.Values(res.affectedItems))...)

			slices.SortFunc(ordered, func(a, b Render) int {
				return (*locationTable)[a.Uid()] - (*locationTable)[b.Uid()]
			})

			if len(input.Columns) == 0 {
				input.Columns = append(input.Columns, &orgmcp.ColUidValue, &orgmcp.ColPreviewValue)
			}

			resp = append(resp, orgmcp.PrintCsv(orgmcp.RowsOf(ordered), input.Columns))
			resp = append(resp, map[string]any{
				"affected_count": len(res.affectedItems),
			})
		}

		diff, err := mcp.WriteOrgFileToDisk(ctx, orgFile, path)
		if input.ShowDiff {
			resp = append(resp, diff)
		}

		return
	},
}
