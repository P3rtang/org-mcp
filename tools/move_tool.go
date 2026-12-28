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

type MoveInputSchema struct {
	Moves        []MoveInputMove     `json:"moves" jsonschema:"description=The list of move operations to perform"`
	Path         string              `json:"path,omitempty" jsonschema:"description=Org or Markdown file to modify (default ./.tasks.org).,required=false"`
	ShowDiff     bool                `json:"show_diff,omitempty" jsonschema:"description=Return the diff of changes made.,default=false"`
	ShowAffected option.Option[bool] `json:"show_affected,omitempty" jsonschema:"description=Include affected items (and children) in response.,default=true,required=false"`
	Columns      []*orgmcp.Column    `json:"columns,omitempty" jsonschema:"description=Output columns; default [UID; PREVIEW]."`
}

// MoveInputMove moves one item. Exactly one addressing mode must be
// given: target_index (non-blank index under the target parent),
// before_uid, after_uid, swap_with_uid, or position (top/bottom).
// UIDs are snapshot UIDs from query time: they keep resolving to the
// same items for the whole batch even after earlier ops move siblings.
type MoveInputMove struct {
	Method          string  `json:"method,omitempty" jsonschema:"description=Move operation.,enum=move,default=move"`
	SourceUID       string  `json:"source_uid" jsonschema:"description=UID of the item to move.,required=true"`
	TargetParentUID *string `json:"target_parent_uid,omitempty" jsonschema:"description=UID of the new parent ('0' targets the file root: top-level/preamble content); omit to move within the current parent — an explicit empty string is an error. With swap_with_uid, omit or repeat the swap partner's parent UID."`
	TargetIndex     *int    `json:"target_index,omitempty" jsonschema:"description=Final index among the target parent's non-blank children (0-based, matching positional UIDs). Same parent: 0..count-1. Cross-parent: 0..count, where count appends at the end."`
	BeforeUID       string  `json:"before_uid,omitempty" jsonschema:"description=UID of the sibling in the target parent before which to insert the source."`
	AfterUID        string  `json:"after_uid,omitempty" jsonschema:"description=UID of the sibling in the target parent after which to insert the source."`
	SwapWithUID     string  `json:"swap_with_uid,omitempty" jsonschema:"description=UID of the item to atomically exchange positions with (same or different parent)."`
	Position        string  `json:"position,omitempty" jsonschema:"description=Semantic target: top (first non-blank child) or bottom (last).,enum=top;bottom"`
}

func (t *MoveInputMove) modeCount() int {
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
	if t.SwapWithUID != "" {
		modes++
	}
	if t.Position != "" {
		modes++
	}
	return modes
}

func moveResolveParent(of *orgmcp.OrgFile, item Render) (Render, bool) {
	return of.GetUid(item.ParentUid()).Split()
}

func moveIsChild(parent, child Render) bool {
	for _, c := range parent.Children() {
		if c == child {
			return true
		}
	}
	return false
}

// moveBulletTargetAllows mirrors the legality rule in
// Bullet.AddChildren: only bullets, plain text, code blocks and
// tables may live under a bullet (each type decides via its own
// CanBeChildOf method).
func moveBulletTargetAllows(parent, item Render) bool {
	if _, isBullet := parent.(*orgmcp.Bullet); !isBullet {
		return true
	}

	return item.CanBeChildOf(parent)
}

func moveIsAncestor(of *orgmcp.OrgFile, maybeAncestor, item Render) bool {
	for parent, ok := moveResolveParent(of, item); ok; {
		if parent == maybeAncestor {
			return true
		}
		if _, isRoot := parent.(*orgmcp.OrgFile); isRoot {
			return false
		}
		parent, ok = moveResolveParent(of, parent)
	}
	return false
}

func moveNonBlankCount(parent Render) int {
	count := 0
	for _, c := range parent.Children() {
		if c.TypeName() != "blank" {
			count++
		}
	}
	return count
}

func moveChildrenExcluding(parent, exclude Render) []Render {
	children := make([]Render, 0, len(parent.Children()))
	for _, c := range parent.Children() {
		if c != exclude {
			children = append(children, c)
		}
	}
	return children
}

// moveRawIndexForNonBlank returns the raw children-slice index at which
// to insert so the item lands at non-blank index k (0-based) among the
// given children: the position of the k-th non-blank child, or
// len(children) when k equals the non-blank count (append).
func moveRawIndexForNonBlank(children []Render, k int) int {
	nonBlank := 0
	for i, c := range children {
		if c.TypeName() == "blank" {
			continue
		}
		if nonBlank == k {
			return i
		}
		nonBlank++
	}
	return len(children)
}

// moveNonBlankIndexOf returns target's index among the non-blank
// children (the counting positional UIDs use), or -1 when absent.
func moveNonBlankIndexOf(children []Render, target Render) int {
	nonBlank := 0
	for _, c := range children {
		if c == target {
			return nonBlank
		}
		if c.TypeName() != "blank" {
			nonBlank++
		}
	}
	return -1
}

// moveAddAffected records an affected item, except the OrgFile root:
// a `0` row is phantom noise (the root cannot be moved or addressed as
// a result), so root parents are never reported.
func moveAddAffected(res *ApplyResult, item Render) {
	if _, isRoot := item.(*orgmcp.OrgFile); isRoot {
		return
	}
	res.affectedItems[item.Uid()] = item
}

// placementRepresentable reports whether a children sequence is in
// render order: every non-header item before every header item
// (blank lines ignored — they are invisible in either group).
// OrgFile/Header rendering emits body content before subheaders, so
// a slice violating this cannot be written at the promised position:
// reload would silently relocate the item. Explicitly addressed
// placements (move_item modes, insert_raw addressing, swaps) that
// would break the partition are rejected instead of being silently
// relocated on save.
func placementRepresentable(seq []Render) bool {
	seenHeader := false
	for _, c := range seq {
		if c.TypeName() == "blank" {
			continue
		}
		if c.TypeName() == "header" {
			seenHeader = true
			continue
		}
		if seenHeader {
			return false
		}
	}
	return true
}

// splicedSequence builds the children sequence that results from
// inserting items at insertAt in children (skipping exclude).
func splicedSequence(children []Render, exclude Render, insertAt int, items ...Render) []Render {
	base := make([]Render, 0, len(children))
	for _, c := range children {
		if c != exclude {
			base = append(base, c)
		}
	}
	if insertAt > len(base) {
		insertAt = len(base)
	}
	out := make([]Render, 0, len(base)+len(items))
	out = append(out, base[:insertAt]...)
	out = append(out, items...)
	out = append(out, base[insertAt:]...)
	return out
}

func moveItemDesc(item Render) string {
	return item.TypeName() + " `" + item.Preview(60) + "`"
}

func moveRawIndexOf(children []Render, target Render) int {
	for i, c := range children {
		if c == target {
			return i
		}
	}
	return -1
}

// validate checks the op's own fields before any UID resolution.
// Apply early-returns its error exactly like the inline checks it
// replaces, so extraction changes nothing about reporting.
func (t *MoveInputMove) validate() error {
	if t.Method != "" && t.Method != "move" {
		return fmt.Errorf(MOVE_TOOL_INVALID_METHOD, t.Method)
	}

	if modes := t.modeCount(); modes == 0 {
		return fmt.Errorf(MOVE_TOOL_MODE_REQUIRED)
	} else if modes > 1 {
		return fmt.Errorf(MOVE_TOOL_MODE_CONFLICT, modes)
	}

	if t.Position != "" && t.Position != "top" && t.Position != "bottom" {
		return fmt.Errorf(MOVE_TOOL_INVALID_POSITION, t.Position)
	}

	// Explicit empty target_parent_uid is an error (reported per-op like
	// every other validation failure), not a silent "omit": distinguish
	// absent (nil) from present-but-empty.
	if t.TargetParentUID != nil && *t.TargetParentUID == "" {
		return fmt.Errorf(MOVE_TOOL_EMPTY_TARGET_PARENT)
	}

	return nil
}

func (t *MoveInputMove) Apply(ctx context.Context, of *orgmcp.OrgFile) (res ApplyResult) {
	res.affectedItems = make(map[Uid]Render)

	if err := t.validate(); err != nil {
		res.err = err
		return
	}

	// Resolve by snapshot UID to item pointers first; internal orgmcp
	// ops match on current UIDs, which change for positional items
	// after earlier ops in the batch, so re-derive UIDs from the
	// resolved pointers below.
	source, ok := of.GetUid(NewUid(t.SourceUID)).Split()
	if !ok {
		res.err = fmt.Errorf(MOVE_TOOL_SOURCE_NOT_FOUND, t.SourceUID)
		return
	}
	if _, isRoot := source.(*orgmcp.OrgFile); isRoot {
		res.err = fmt.Errorf(MOVE_ROOT)
		return
	}

	if t.SwapWithUID != "" {
		res.err = t.applySwap(of, source, &res)
		return
	}

	sourceParent, ok := moveResolveParent(of, source)
	if !ok {
		res.err = fmt.Errorf(MOVE_TOOL_TARGET_PARENT_NOT_FOUND, source.ParentUid())
		return
	}

	targetParent := sourceParent
	if t.TargetParentUID != nil {
		tp, found := of.GetUid(NewUid(*t.TargetParentUID)).Split()
		if !found {
			res.err = fmt.Errorf(MOVE_TOOL_TARGET_PARENT_NOT_FOUND, *t.TargetParentUID)
			return
		}
		targetParent = tp
	}
	if !targetParent.CanAcceptChildren() {
		res.err = fmt.Errorf(MOVE_INVALID_PARENT, targetParent.Uid(), targetParent.TypeName())
		return
	}
	if !moveBulletTargetAllows(targetParent, source) {
		res.err = fmt.Errorf(MOVE_ILLEGAL_CHILD_TYPE, source.TypeName(), source.Uid(), targetParent.Uid())
		return
	}

	var anchor Render
	if t.BeforeUID != "" || t.AfterUID != "" {
		anchorUID := t.BeforeUID
		if anchorUID == "" {
			anchorUID = t.AfterUID
		}
		a, found := of.GetUid(NewUid(anchorUID)).Split()
		if !found {
			res.err = fmt.Errorf(MOVE_TOOL_ANCHOR_NOT_FOUND, anchorUID)
			return
		}
		if a == source {
			res.err = fmt.Errorf(MOVE_TOOL_ANCHOR_SELF, anchorUID)
			return
		}
		if !moveIsChild(targetParent, a) {
			res.err = fmt.Errorf(MOVE_TOOL_ANCHOR_NOT_IN_PARENT, anchorUID, targetParent.Uid())
			return
		}
		anchor = a
	}

	sameParent := targetParent == sourceParent

	if sameParent {
		children := moveChildrenExcluding(targetParent, source)
		var rawTo int
		switch {
		case t.TargetIndex != nil:
			maxValid := moveNonBlankCount(targetParent) - 1
			if *t.TargetIndex < 0 || *t.TargetIndex > maxValid {
				res.err = fmt.Errorf(MOVE_TOOL_INDEX_OUT_OF_RANGE, *t.TargetIndex, targetParent.Uid(), maxValid)
				return
			}
			rawTo = moveRawIndexForNonBlank(children, *t.TargetIndex)
		case t.BeforeUID != "":
			rawTo = moveRawIndexOf(children, anchor)
		case t.AfterUID != "":
			rawTo = moveRawIndexOf(children, anchor) + 1
		case t.Position == "top":
			rawTo = moveRawIndexForNonBlank(children, 0)
		default: // bottom
			rawTo = len(children)
		}
		// No-op: the item already sits at the intended non-blank
		// position in this parent. Leave the tree (and affected
		// reporting) untouched instead of counting a phantom move.
		intended := 0
		for _, c := range children[:rawTo] {
			if c.TypeName() != "blank" {
				intended++
			}
		}
		if intended == moveNonBlankIndexOf(targetParent.Children(), source) {
			return
		}
		if !placementRepresentable(splicedSequence(children, nil, rawTo, source)) {
			res.err = fmt.Errorf(MOVE_TOOL_UNREPRESENTABLE, moveItemDesc(source), targetParent.TypeName(), targetParent.Uid())
			return
		}
		res.err = targetParent.Move(NewMoveOperation(NewIndexOperation(source.Uid(), rawTo)))
	} else {
		var rawIndex int
		switch {
		case t.TargetIndex != nil:
			maxValid := moveNonBlankCount(targetParent)
			if *t.TargetIndex < 0 || *t.TargetIndex > maxValid {
				res.err = fmt.Errorf(MOVE_TOOL_INDEX_OUT_OF_RANGE, *t.TargetIndex, targetParent.Uid(), maxValid)
				return
			}
			rawIndex = moveRawIndexForNonBlank(targetParent.Children(), *t.TargetIndex)
		case t.BeforeUID != "":
			rawIndex = moveRawIndexOf(targetParent.Children(), anchor)
		case t.AfterUID != "":
			rawIndex = moveRawIndexOf(targetParent.Children(), anchor) + 1
		case t.Position == "top":
			rawIndex = moveRawIndexForNonBlank(targetParent.Children(), 0)
		default: // bottom
			rawIndex = len(targetParent.Children())
		}
		if !placementRepresentable(splicedSequence(targetParent.Children(), nil, rawIndex, source)) {
			res.err = fmt.Errorf(MOVE_TOOL_UNREPRESENTABLE, moveItemDesc(source), targetParent.TypeName(), targetParent.Uid())
			return
		}
		res.err = of.Move(NewMoveOperation(NewSwapParentOperation(source.Uid(), targetParent.Uid(), rawIndex)))
	}
	if res.err != nil {
		return
	}

	moveAddAffected(&res, source)
	moveAddAffected(&res, targetParent)
	return
}

// applySwap exchanges source and partner atomically as two cross-parent
// moves: partner takes source's exact raw slot in source's parent, then
// source takes partner's exact raw slot in partner's parent. Relatedness
// and bullet-legality are pre-checked in both directions so a rejected
// swap never leaves the tree half-swapped.
func (t *MoveInputMove) applySwap(of *orgmcp.OrgFile, source Render, res *ApplyResult) error {
	partner, ok := of.GetUid(NewUid(t.SwapWithUID)).Split()
	if !ok {
		return fmt.Errorf(MOVE_TOOL_SWAP_NOT_FOUND, t.SwapWithUID)
	}
	if partner == source {
		return fmt.Errorf(MOVE_TOOL_SWAP_SELF, t.SwapWithUID)
	}
	if _, isRoot := partner.(*orgmcp.OrgFile); isRoot {
		return fmt.Errorf(MOVE_ROOT)
	}

	sourceParent, ok := moveResolveParent(of, source)
	if !ok {
		return fmt.Errorf(MOVE_TOOL_TARGET_PARENT_NOT_FOUND, source.ParentUid())
	}
	partnerParent, ok := moveResolveParent(of, partner)
	if !ok {
		return fmt.Errorf(MOVE_TOOL_TARGET_PARENT_NOT_FOUND, partner.ParentUid())
	}

	if t.TargetParentUID != nil {
		tp, found := of.GetUid(NewUid(*t.TargetParentUID)).Split()
		if !found {
			return fmt.Errorf(MOVE_TOOL_TARGET_PARENT_NOT_FOUND, *t.TargetParentUID)
		}
		if tp != partnerParent {
			return fmt.Errorf(MOVE_TOOL_SWAP_PARENT_MISMATCH, t.SwapWithUID, partnerParent.Uid(), tp.Uid())
		}
	}

	if moveIsAncestor(of, source, partner) || moveIsAncestor(of, partner, source) {
		return fmt.Errorf(MOVE_TOOL_SWAP_RELATED, t.SourceUID, t.SwapWithUID)
	}
	if !sourceParent.CanAcceptChildren() || !partnerParent.CanAcceptChildren() {
		badParent := sourceParent
		if sourceParent.CanAcceptChildren() {
			badParent = partnerParent
		}
		return fmt.Errorf(MOVE_INVALID_PARENT, badParent.Uid(), badParent.TypeName())
	}
	if !moveBulletTargetAllows(sourceParent, partner) {
		return fmt.Errorf(MOVE_ILLEGAL_CHILD_TYPE, partner.TypeName(), partner.Uid(), sourceParent.Uid())
	}
	if !moveBulletTargetAllows(partnerParent, source) {
		return fmt.Errorf(MOVE_ILLEGAL_CHILD_TYPE, source.TypeName(), source.Uid(), partnerParent.Uid())
	}

	// Both resulting sequences must stay render-ordered, or the swap
	// would silently relocate an item on save (body content renders
	// before subheaders). Checked before any mutation so a rejected
	// swap never half-applies.
	if sourceParent == partnerParent {
		seq := slices.Clone(sourceParent.Children())
		seq[moveRawIndexOf(seq, source)] = partner
		seq[moveRawIndexOf(sourceParent.Children(), partner)] = source
		if !placementRepresentable(seq) {
			return fmt.Errorf(MOVE_TOOL_UNREPRESENTABLE, moveItemDesc(source)+" swapped with "+moveItemDesc(partner), sourceParent.TypeName(), sourceParent.Uid())
		}
	} else {
		srcSeq := splicedSequence(sourceParent.Children(), source, moveRawIndexOf(sourceParent.Children(), source), partner)
		if !placementRepresentable(srcSeq) {
			return fmt.Errorf(MOVE_TOOL_UNREPRESENTABLE, moveItemDesc(partner), sourceParent.TypeName(), sourceParent.Uid())
		}
		prtSeq := splicedSequence(partnerParent.Children(), partner, moveRawIndexOf(partnerParent.Children(), partner), source)
		if !placementRepresentable(prtSeq) {
			return fmt.Errorf(MOVE_TOOL_UNREPRESENTABLE, moveItemDesc(source), partnerParent.TypeName(), partnerParent.Uid())
		}
	}

	sourceIndex := moveRawIndexOf(sourceParent.Children(), source)
	partnerIndex := moveRawIndexOf(partnerParent.Children(), partner)

	// Same-parent swap: one slice operation.
	if sourceParent == partnerParent {
		err := sourceParent.Move(NewMoveOperation(NewSwapOperation(source.Uid(), partner.Uid())))
		if err != nil {
			return err
		}
	} else {
		if err := of.Move(NewMoveOperation(NewSwapParentOperation(partner.Uid(), sourceParent.Uid(), sourceIndex))); err != nil {
			return err
		}
		if err := of.Move(NewMoveOperation(NewSwapParentOperation(source.Uid(), partnerParent.Uid(), partnerIndex))); err != nil {
			return err
		}
	}

	moveAddAffected(res, source)
	moveAddAffected(res, partner)
	moveAddAffected(res, sourceParent)
	moveAddAffected(res, partnerParent)
	return nil
}

var MoveTool = mcp.GenericTool[MoveInputSchema]{
	Name:        "move_item",
	Description: "Move or reorder items: move a header, bullet, text, table or codeblock within its parent or under a new parent, or atomically swap two items. Each op takes source_uid plus exactly one addressing mode: target_index (final index among the target parent's non-blank children, 0-based like positional UIDs; same parent 0..count-1, cross-parent 0..count where count appends), before_uid / after_uid (insert next to that sibling in the target parent), swap_with_uid (exchange positions with that item, same or different parent), or position top/bottom. Omit target_parent_uid to move within the current parent; an explicit empty target_parent_uid is an error. target_parent_uid `0` targets the file root (top-level/preamble content). A bullet parent may only contain bullets, plain text, code blocks and tables — never headers; plain text and other leaf items can never be parents. Cross-type swaps (e.g. header with bullet) are allowed when both resulting placements obey those parent rules. UIDs are snapshot UIDs from query time and keep resolving to the same items for the whole batch, even after earlier ops move siblings; positional UIDs in the saved file are re-derived on next load, so re-query after structural changes. show_diff returns the file diff of the change. Placements file syntax cannot represent are rejected with an explanatory error instead of silently landing elsewhere on save: a parent's body content renders before its subheaders, so e.g. a header swapped/anchored into the middle of a parent's body, or body content explicitly addressed to the root's bottom (root content is preamble, before the first header), cannot be honored — address body content after the parent's last body item and headers with the subheaders (last) instead. An empty moves array is an error (nothing is written); a move to the item's current position within its parent is a no-op and does not count as affected; failing ops are reported prefixed with their batch index and source_uid." + batchBestEffortNote + " Check per-op errors and affected_count, don't assume every op succeeded." + batchSnapshotNote,
	Callback: func(ctx context.Context, input MoveInputSchema, options mcp.FuncOptions) (resp []any, err error) {
		// Empty batch: report and return before touching the file at
		// all (no load, no canonicalizing rewrite).
		if len(input.Moves) == 0 {
			resp = append(resp, MOVE_TOOL_EMPTY_MOVES)
			return resp, nil
		}

		path := options.ResolvePath(input.Path)

		orgFile, err := mcp.LoadOrgFile(ctx, path)
		if err != nil {
			return
		}

		affectedCount := 0
		affectedItems := map[Uid]Render{}

		for i := range input.Moves {
			res := input.Moves[i].Apply(ctx, orgFile)

			if res.err != nil {
				// Attribute the failure to its op (index + source) so
				// the agent can tell which entry of its batch was
				// faulty, and normalize internal `move:` errors to
				// the tool's `move_item:` prefix at this boundary.
				msg := strings.Replace(res.err.Error(), "ERROR | move:", "ERROR | move_item:", 1)
				resp = append(resp, fmt.Sprintf("op %d (source_uid %s): %s", i, input.Moves[i].SourceUID, msg))
			}

			maps.Copy(affectedItems, res.affectedItems)
			affectedCount += len(res.affectedItems)
		}

		ordered := []Render{}

		if input.ShowAffected.UnwrapOr(true) {
			locationTable := orgFile.BuildLocationTable()
			ordered = append(ordered, itertools.Collect(maps.Values(affectedItems))...)

			slices.SortFunc(ordered, func(a, b Render) int {
				return (*locationTable)[a.Uid()] - (*locationTable)[b.Uid()]
			})

			if len(input.Columns) == 0 {
				input.Columns = append(input.Columns, &orgmcp.ColUidValue, &orgmcp.ColPreviewValue)
			}

			resp = append(resp, orgmcp.PrintCsv(orgmcp.RowsOf(ordered), input.Columns))
			resp = append(resp, map[string]any{
				"affected_count": affectedCount,
			})
		}

		diff, err := mcp.WriteOrgFileToDisk(ctx, orgFile, path)
		if input.ShowDiff {
			resp = append(resp, diff)
		}

		return
	},
}
