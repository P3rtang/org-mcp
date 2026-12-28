package orgmcp

import (
	"errors"
	"fmt"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

func (of *OrgFile) Move(op MoveOperation) (err error) {
	if op.SwapParent != nil {
		return of.moveAcrossParents(*op.SwapParent)
	}

	c, err := op.MoveSlice(of.children)
	if err != nil {
		return err
	}

	of.children = c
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
// descendant's). That is safe mid-call because resolution always goes
// through the OrgFile.items map, which keeps the old UID keys pointing at
// the same items until the saved file is reparsed and the index rebuilt
// with the new structure's UIDs. Rendering follows children-slice order.
func (of *OrgFile) moveAcrossParents(op SwapParentOperation) error {
	source, ok := of.GetUid(op.Uid).Split()
	if !ok {
		return fmt.Errorf(MOVE_SOURCE_NOT_FOUND, op.Uid)
	}
	if _, isRoot := source.(*OrgFile); isRoot {
		return fmt.Errorf(MOVE_ROOT)
	}

	target, ok := of.GetUid(op.NewParent).Split()
	if !ok {
		return fmt.Errorf(MOVE_TARGET_PARENT_NOT_FOUND, op.NewParent)
	}

	switch target.(type) {
	case *OrgFile, *Header, *Bullet:
	default:
		return fmt.Errorf(MOVE_INVALID_PARENT, op.NewParent, target)
	}

	oldParent, ok := of.GetUid(source.ParentUid()).Split()
	if !ok {
		return fmt.Errorf(MOVE_UID_NOT_FOUND, source.ParentUid())
	}

	// Same-parent moves delegate to the slice operation so index semantics
	// (final position after removal) match IndexOperation exactly.
	if oldParent.Uid() == target.Uid() {
		return target.Move(NewMoveOperation(NewIndexOperation(op.Uid, op.Index)))
	}

	// Cycle check: the target must not be the source itself or inside the
	// source's subtree.
	for cur := target; cur != nil; {
		if cur.Uid() == source.Uid() {
			return fmt.Errorf(MOVE_CYCLE, op.Uid, op.NewParent)
		}
		if _, isRoot := cur.(*OrgFile); isRoot {
			break
		}
		parent, found := of.GetUid(cur.ParentUid()).Split()
		if !found {
			break
		}
		cur = parent
	}

	// Mirror Bullet.AddChildren legality for bullet targets.
	if _, isBullet := target.(*Bullet); isBullet {
		switch source.(type) {
		case *Bullet, *PlainText, *CodeBlock, *Table:
		default:
			return fmt.Errorf(MOVE_ILLEGAL_CHILD_TYPE, source, op.Uid, op.NewParent)
		}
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

	return nil
}
