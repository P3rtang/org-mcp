package orgmcp

import (
	"errors"
	"fmt"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

func insertAt(children []Render, index int, render Render) ([]Render, error) {
	if index < 0 || index > len(children) {
		return children, fmt.Errorf(INDEX_OUT_OF_RANGE, index, len(children))
	}

	// Build a fresh slice: appending into a sub-slice of the original
	// backing array would overwrite the element at index before the tail
	// is copied, duplicating the inserted item and losing that element.
	result := make([]Render, 0, len(children)+1)
	result = append(result, children[:index]...)
	result = append(result, render)
	result = append(result, children[index:]...)

	return result, nil
}

func (of *OrgFile) Insert(index int, render Render) (err error) {
	of.children, err = insertAt(of.children, index, render)
	if err == nil {
		reindexChildren(of)
	}
	return err
}

func (h *Header) Insert(index int, render Render) (err error) {
	h.children, err = insertAt(h.children, index, render)
	if err == nil {
		reindexChildren(h)
	}
	return err
}

func (b *Bullet) Insert(index int, render Render) (err error) {
	b.children, err = insertAt(b.children, index, render)
	if err == nil {
		reindexChildren(b)
	}
	return err
}

func (p *PlainText) Insert(index int, render Render) (err error) {
	return errors.New("PlainText cannot have children")
}
