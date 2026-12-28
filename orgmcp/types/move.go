package orgmcp_types

import (
	"errors"
	"fmt"
)

type MoveOperationKind interface {
	SwapOperation | IndexOperation | IndexRelativeOperation | SwapParentOperation
}

type MoveOperation struct {
	Swap          *SwapOperation
	Index         *IndexOperation
	IndexRelative *IndexRelativeOperation
	SwapParent    *SwapParentOperation
}

func NewMoveOperation[T MoveOperationKind](kind T) MoveOperation {
	switch v := any(kind).(type) {
	case SwapOperation:
		return MoveOperation{Swap: &v}
	case IndexOperation:
		return MoveOperation{Index: &v}
	case IndexRelativeOperation:
		return MoveOperation{IndexRelative: &v}
	case SwapParentOperation:
		return MoveOperation{SwapParent: &v}
	default:
		panic("invalid move operation kind")
	}
}

func NewSwapOperation(left, right Uid) SwapOperation {
	return SwapOperation{UidLeft: left, UidRight: right}
}

func NewIndexOperation(uid Uid, to int) IndexOperation {
	return IndexOperation{Uid: uid, To: to}
}

func NewIndexRelativeOperation(uid Uid, offset int) IndexRelativeOperation {
	return IndexRelativeOperation{Uid: uid, Offset: offset}
}

// NewSwapParentOperation builds a cross-parent move: detach the item with
// the given UID from its current parent and insert it into NewParent at
// raw child index Index (0..len(children) of the new parent). Cross-parent
// moves are executed by OrgFile.Move; applying one to a single parent via
// MoveSlice is an error.
func NewSwapParentOperation(uid, newParent Uid, index int) SwapParentOperation {
	return SwapParentOperation{Uid: uid, NewParent: newParent, Index: index}
}

// MoveSlice applies a single-slice move operation. It only
// delegates: each match arm is implemented by its own method below,
// sharing the find/relocate primitives where the operations agree.
func (op MoveOperation) MoveSlice(slice []Render) ([]Render, error) {
	switch {
	case op.Swap != nil:
		return op.moveSwap(slice)
	case op.Index != nil:
		return op.moveIndex(slice)
	case op.IndexRelative != nil:
		return op.moveIndexRelative(slice)
	case op.SwapParent != nil:
		return slice, errors.New(MOVE_SWAP_PARENT_ON_SLICE)
	default:
		return slice, errors.New(MOVE_OPERATION_EMPTY)
	}
}

func (op MoveOperation) moveSwap(slice []Render) ([]Render, error) {
	leftIndex, found := indexOfUid(slice, op.Swap.UidLeft)
	if !found {
		return slice, fmt.Errorf(MOVE_UID_NOT_FOUND, op.Swap.UidLeft)
	}

	rightIndex, found := indexOfUid(slice, op.Swap.UidRight)
	if !found {
		return slice, fmt.Errorf(MOVE_UID_NOT_FOUND, op.Swap.UidRight)
	}

	slice[leftIndex], slice[rightIndex] = slice[rightIndex], slice[leftIndex]
	return slice, nil
}

func (op MoveOperation) moveIndex(slice []Render) ([]Render, error) {
	if op.Index.To < 0 || op.Index.To >= len(slice) {
		return slice, fmt.Errorf(INDEX_OUT_OF_RANGE, op.Index.To, len(slice))
	}

	index, found := indexOfUid(slice, op.Index.Uid)
	if !found {
		return slice, fmt.Errorf(MOVE_UID_NOT_FOUND, op.Index.Uid)
	}

	return relocate(slice, index, op.Index.To), nil
}

func (op MoveOperation) moveIndexRelative(slice []Render) ([]Render, error) {
	index, found := indexOfUid(slice, op.IndexRelative.Uid)
	if !found {
		return slice, fmt.Errorf(MOVE_UID_NOT_FOUND, op.IndexRelative.Uid)
	}

	newIndex := index + op.IndexRelative.Offset
	if newIndex < 0 || newIndex >= len(slice) {
		return slice, fmt.Errorf(INDEX_OUT_OF_RANGE, newIndex, len(slice))
	}

	return relocate(slice, index, newIndex), nil
}

// indexOfUid returns the slice position of the item with uid.
func indexOfUid(slice []Render, uid Uid) (int, bool) {
	for i, item := range slice {
		if item.Uid() == uid {
			return i, true
		}
	}
	return -1, false
}

// relocate moves the item at from to position to in the shortened
// slice (final-position semantics shared by index and index-relative
// moves). Callers validate bounds against the original slice first.
func relocate(slice []Render, from, to int) []Render {
	item := slice[from]
	slice = append(slice[:from], slice[from+1:]...)
	return append(slice[:to], append([]Render{item}, slice[to:]...)...)
}

type SwapOperation struct {
	UidLeft  Uid
	UidRight Uid
}

type IndexOperation struct {
	Uid Uid
	To  int
}

type IndexRelativeOperation struct {
	Uid    Uid
	Offset int
}

type SwapParentOperation struct {
	Uid       Uid
	NewParent Uid
	Index     int
}
