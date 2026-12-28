package orgmcp

import (
	"errors"
	"fmt"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

// reindexChildren reassigns positional sibling indexes from slice
// order: bullets/text/codeblocks share the non-blank counter (the same
// counting CountNonBlankSiblings uses for UIDs), blank lines use their
// own counter. Slice surgery (Move/Insert) changes positions without
// touching stored indexes, which desyncs derived UIDs from actual
// positions mid-batch — reporting phantom UIDs and, worse, letting two
// items share one derived UID so UID-matched removals delete both.
// Reindexing after every structural op keeps Uid() == slice position
// at all times within a call. Snapshot resolution is unaffected: it
// goes through OrgFile.items (pointer lookup), never through indexes.
func reindexChildren(parent Render) {
	nonBlank := 0
	blank := 0
	for _, child := range parent.Children() {
		if child.TypeName() == "blank" {
			if blankLine, ok := child.(*BlankLine); ok {
				blankLine.index = blank
			}
			blank++
			continue
		}
		switch c := child.(type) {
		case *Bullet:
			c.index = nonBlank
		case *PlainText:
			c.index = nonBlank
		case *CodeBlock:
			c.SetIndex(nonBlank)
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
	var walk func(parent Render) bool
	walk = func(p Render) bool {
		for _, child := range p.Children() {
			if child.Uid() == uid {
				item, parent, found = child, p, true
				return true
			}
			if walk(child) {
				return true
			}
		}
		return false
	}
	walk(of)
	return item, parent, found
}

func (of *OrgFile) moveAcrossParents(op SwapParentOperation) error {
	if op.Uid == NewUid(0) || op.Uid == NewUid("root") {
		return fmt.Errorf(MOVE_ROOT)
	}

	source, oldParent, ok := of.findByCurrentUid(op.Uid)
	if !ok {
		return fmt.Errorf(MOVE_SOURCE_NOT_FOUND, op.Uid)
	}

	target, _, ok := of.findByCurrentUid(op.NewParent)
	if op.NewParent == NewUid(0) || op.NewParent == NewUid("root") {
		target, ok = of, true
	}
	if !ok {
		return fmt.Errorf(MOVE_TARGET_PARENT_NOT_FOUND, op.NewParent)
	}

	switch target.(type) {
	case *OrgFile, *Header, *Bullet:
	default:
		return fmt.Errorf(MOVE_INVALID_PARENT, op.NewParent, target.TypeName())
	}

	// Mirror Bullet.AddChildren legality for bullet targets. Checked
	// before the same-parent delegation below so reordering within a
	// bullet cannot smuggle in an illegal child type either.
	if _, isBullet := target.(*Bullet); isBullet {
		switch source.(type) {
		case *Bullet, *PlainText, *CodeBlock, *Table:
		default:
			return fmt.Errorf(MOVE_ILLEGAL_CHILD_TYPE, source.TypeName(), op.Uid, op.NewParent)
		}
	}

	// Same-parent moves delegate to the slice operation so index semantics
	// (final position after removal) match IndexOperation exactly.
	if oldParent.Uid() == target.Uid() {
		return target.Move(NewMoveOperation(NewIndexOperation(op.Uid, op.Index)))
	}

	// Cycle check: the target must not be the source itself or inside the
	// source's subtree. Ancestors are resolved by current UID (see
	// findByCurrentUid) so the walk stays correct mid-batch.
	for cur := target; cur != nil; {
		if cur.Uid() == source.Uid() {
			return fmt.Errorf(MOVE_CYCLE, op.Uid, op.NewParent)
		}
		if _, isRoot := cur.(*OrgFile); isRoot {
			break
		}
		_, parent, found := of.findByCurrentUid(cur.Uid())
		if !found {
			break
		}
		cur = parent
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
