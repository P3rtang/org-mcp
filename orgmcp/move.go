package orgmcp

import (
	"errors"
	"fmt"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

// reindexChildren reassigns positional sibling indexes in RENDER
// order: bullets/text/codeblocks share one counter, blank lines use
// their own. Render order is not slice order for OrgFile/Header
// parents — rendering emits body children before headers (root
// preamble first; header body before subheaders) — so indexes are
// assigned over body-then-headers order, and headers themselves
// consume no positional index (they carry persisted IDs). Counting
// slice order (including headers) made appends under the root or a
// header-with-subheaders report UIDs that shifted on reload.
// Slice surgery (Move/Insert) changes positions without touching
// stored indexes, which desyncs derived UIDs from actual positions
// mid-batch — reporting phantom UIDs and, worse, letting two items
// share one derived UID so UID-matched removals delete both.
// Reindexing after every structural op keeps Uid() == rendered
// position at all times within a call. Snapshot resolution is
// unaffected: it goes through OrgFile.items (pointer lookup), never
// through indexes.
func reindexChildren(parent Render) {
	ordered := parent.Children()
	switch parent.(type) {
	case *OrgFile, *Header:
		body := make([]Render, 0, len(ordered))
		subs := make([]Render, 0)
		for _, child := range ordered {
			if _, isHeader := child.(*Header); isHeader {
				subs = append(subs, child)
			} else {
				body = append(body, child)
			}
		}
		ordered = append(body, subs...)
	}

	nonBlank := 0
	blank := 0
	for _, child := range ordered {
		if _, isBlank := child.(*BlankLine); isBlank {
			if setter, ok := child.(interface{ SetIndex(int) }); ok {
				setter.SetIndex(blank)
			}
			blank++
			continue
		}
		if _, isHeader := child.(*Header); isHeader {
			continue
		}
		switch c := child.(type) {
		case *Bullet, *PlainText, *CodeBlock, *Divider:
			// Multi-type case: c keeps the switch expression's
			// Render type, so assert the shared SetIndex interface.
			c.(interface{ SetIndex(int) }).SetIndex(nonBlank)
		}
		nonBlank++
	}
}

func (of *OrgFile) Move(op MoveOperation) (err error) {
	if op.SwapParent != nil {
		return of.moveAcrossParents(*op.SwapParent)
	}

	c, err := op.MoveSlice(of.children)
	if err != nil {
		return err
	}

	of.children = c
	reindexChildren(of)
	return nil
}

func (h *Header) Move(op MoveOperation) (err error) {
	if op.SwapParent != nil {
		return fmt.Errorf(MOVE_CROSS_PARENT_ROOT, h.Uid())
	}

	c, err := op.MoveSlice(h.children)
	if err != nil {
		return err
	}

	h.children = c
	reindexChildren(h)
	return nil
}

func (b *Bullet) Move(op MoveOperation) (err error) {
	if op.SwapParent != nil {
		return fmt.Errorf(MOVE_CROSS_PARENT_ROOT, b.Uid())
	}

	c, err := op.MoveSlice(b.children)
	if err != nil {
		return err
	}

	b.children = c
	reindexChildren(b)
	return nil
}

func (p *PlainText) Move(op MoveOperation) (err error) {
	return errors.New("PlainText cannot have children")
}

// moveAcrossParents detaches the source item from its current parent and
// inserts it into the target parent at the given raw child index.
//
// Snapshot-ID invariant: within a single operation (and single tool call)
// no item becomes unaddressable by its pre-move ID. Positional UIDs
// (.b<n>, .t<n>) derive from the parent pointer and a stored sibling
// index, so SetParent changes the moved item's derived UID (and every
// descendant's). That is safe mid-call because callers resolve items to
// pointers through the OrgFile.items map (keyed by pre-move UIDs, rebuilt
// only when the saved file is reparsed) and then address orgmcp ops by
// current UID, which findByCurrentUid resolves by walking the tree.
// Rendering follows children-slice order.
// findByCurrentUid walks the children slices matching items by their
// current derived UID, returning the item and its parent. Cross-parent
// moves resolve this way rather than through the OrgFile.items map:
// the map is keyed by parse-time (snapshot) UIDs, so an item moved
// earlier in the same batch — whose derived UID changed when it was
// reparented — is only findable by its current UID here. Callers that
// snapshot-resolve pointers first (the tool layer) pass current UIDs.
func (of *OrgFile) findByCurrentUid(uid Uid) (item, parent Render, found bool) {
	return of.findByCurrentUidIn(of, uid)
}

// findItemByCurrentUid is findByCurrentUid for callers that only
// need the item; findParentByCurrentUid likewise for the parent.
// Both still do the same single walk — separate methods for the
// separate questions, without forcing every caller through the
// three-result form.
func (of *OrgFile) findItemByCurrentUid(uid Uid) (item Render, found bool) {
	item, _, found = of.findByCurrentUid(uid)
	return item, found
}

func (of *OrgFile) findParentByCurrentUid(uid Uid) (parent Render, found bool) {
	_, parent, found = of.findByCurrentUid(uid)
	return parent, found
}

func (of *OrgFile) findByCurrentUidIn(parent Render, uid Uid) (Render, Render, bool) {
	for _, child := range parent.Children() {
		if child.Uid() == uid {
			return child, parent, true
		}

		if item, foundParent, found := of.findByCurrentUidIn(child, uid); found {
			return item, foundParent, true
		}
	}

	return nil, nil, false
}

func (of *OrgFile) moveAcrossParents(op SwapParentOperation) error {
	if op.Uid == NewUid(0) || op.Uid == NewUid("root") {
		return fmt.Errorf(MOVE_ROOT)
	}

	source, oldParent, ok := of.findByCurrentUid(op.Uid)
	if !ok {
		return fmt.Errorf(MOVE_SOURCE_NOT_FOUND, op.Uid)
	}

	target, err := of.resolveMoveTarget(op)
	if err != nil {
		return err
	}

	// Mirror Bullet.AddChildren legality for bullet targets. Checked
	// before the same-parent delegation below so reordering within a
	// bullet cannot smuggle in an illegal child type either.
	if _, isBullet := target.(*Bullet); isBullet && !source.CanBeChildOf(target) {
		return fmt.Errorf(MOVE_ILLEGAL_CHILD_TYPE, source.TypeName(), op.Uid, op.NewParent)
	}

	// Same-parent moves delegate to the slice operation so index semantics
	// (final position after removal) match IndexOperation exactly.
	if oldParent.Uid() == target.Uid() {
		return target.Move(NewMoveOperation(NewIndexOperation(op.Uid, op.Index)))
	}

	if err := of.checkMoveCycle(source, target, op); err != nil {
		return err
	}

	if op.Index < 0 || op.Index > len(target.Children()) {
		return fmt.Errorf(INDEX_OUT_OF_RANGE, op.Index, len(target.Children()))
	}

	// Detach by the pre-move UID (RemoveChildren matches on current UIDs),
	// then reparent. The OrgFile.items map still resolves the old UID to
	// this item for the remainder of the call (see snapshot-ID invariant).
	sourceUID := source.Uid()
	if err := oldParent.RemoveChildren(sourceUID); err != nil {
		return err
	}

	if err := source.SetParent(target); err != nil {
		return err
	}

	if err := target.Insert(op.Index, source); err != nil {
		return err
	}

	// A reparented header keeps its subtree's relative levels: shift the
	// whole subtree by the depth delta (SetLevel recurses).
	if header, isHeader := source.(*Header); isHeader {
		header.SetLevel(target.Level() + 1)
	}

	// Target children were reindexed by Insert; the old parent's are not
	// (its remaining items shifted positions when the source detached).
	reindexChildren(oldParent)

	return nil
}

// resolveMoveTarget resolves a cross-parent move's target parent by
// current UID (the file root for `0`/`root`) and rejects targets
// that cannot accept children.
func (of *OrgFile) resolveMoveTarget(op SwapParentOperation) (Render, error) {
	if op.NewParent == NewUid(0) || op.NewParent == NewUid("root") {
		return of, nil
	}

	target, found := of.findItemByCurrentUid(op.NewParent)
	if !found {
		return nil, fmt.Errorf(MOVE_TARGET_PARENT_NOT_FOUND, op.NewParent)
	}

	if !target.CanAcceptChildren() {
		return nil, fmt.Errorf(MOVE_INVALID_PARENT, op.NewParent, target.TypeName())
	}

	return target, nil
}

// checkMoveCycle rejects moves whose target is the source itself or
// inside the source's subtree. Ancestors are resolved by current UID
// (see findByCurrentUid) so the walk stays correct mid-batch.
func (of *OrgFile) checkMoveCycle(source, target Render, op SwapParentOperation) error {
	for cur := target; cur != nil; {
		if cur.Uid() == source.Uid() {
			return fmt.Errorf(MOVE_CYCLE, op.Uid, op.NewParent)
		}

		if _, isRoot := cur.(*OrgFile); isRoot {
			break
		}

		parent, found := of.findParentByCurrentUid(cur.Uid())
		if !found {
			break
		}

		cur = parent
	}

	return nil
}
