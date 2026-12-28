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

func (op MoveOperation) MoveSlice(slice []Render) (res []Render, err error) {
	switch {
	case op.Swap != nil:
		leftIndex := -1
		rightIndex := -1

		for i, item := range slice {
			if item.Uid() == op.Swap.UidLeft {
				leftIndex = i
			}
			if item.Uid() == op.Swap.UidRight {
				rightIndex = i
			}
		}

		if leftIndex == -1 {
			return slice, fmt.Errorf(MOVE_UID_NOT_FOUND, op.Swap.UidLeft)
		}
		if rightIndex == -1 {
			return slice, fmt.Errorf(MOVE_UID_NOT_FOUND, op.Swap.UidRight)
		}

		slice[leftIndex], slice[rightIndex] = slice[rightIndex], slice[leftIndex]
		res = slice
	case op.Index != nil:
		if op.Index.To < 0 || op.Index.To >= len(slice) {
			return slice, fmt.Errorf(INDEX_OUT_OF_RANGE, op.Index.To, len(slice))
		}

		index := -1

		for i, item := range slice {
			if item.Uid() == op.Index.Uid {
				index = i
				break
			}
		}

		if index == -1 {
			return slice, fmt.Errorf(MOVE_UID_NOT_FOUND, op.Index.Uid)
		}

		item := slice[index]
		slice = append(slice[:index], slice[index+1:]...)
		res = append(slice[:op.Index.To], append([]Render{item}, slice[op.Index.To:]...)...)
	case op.IndexRelative != nil:
		index := -1

		for i, item := range slice {
			if item.Uid() == op.IndexRelative.Uid {
				index = i
				break
			}
		}

		if index == -1 {
			return slice, fmt.Errorf(MOVE_UID_NOT_FOUND, op.IndexRelative.Uid)
		}

		newIndex := index + op.IndexRelative.Offset
		if newIndex < 0 || newIndex >= len(slice) {
			return slice, fmt.Errorf(INDEX_OUT_OF_RANGE, newIndex, len(slice))
		}

		item := slice[index]
		slice = append(slice[:index], slice[index+1:]...)
		res = append(slice[:newIndex], append([]Render{item}, slice[newIndex:]...)...)
	case op.SwapParent != nil:
		err = errors.New(MOVE_SWAP_PARENT_ON_SLICE)
	default:
		err = errors.New(MOVE_OPERATION_EMPTY)
	}

	return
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
