package orgmcp

import . "github.com/p3rtang/org-mcp/orgmcp/types"

// CanAcceptChildren reports whether items may be moved under item
// (move target parents: the file root, headers, bullets).
//
// These predicates live as central functions with an explicit
// allow-list and a default-deny fallback, rather than as methods on
// each type or inline type switches at call sites: adding a new
// Render type means coming here and making a conscious decision for
// it, and forgetting defaults to the safe answer (cannot accept /
// cannot be a bullet child) instead of silently changing behavior
// at some call site. See .opencode/skills/render-type-decisions.
func CanAcceptChildren(item Render) bool {
	switch item.(type) {
	case *OrgFile, *Header, *Bullet:
		return true
	}
	return false
}

// Child-legality (may this type live under that parent?) is NOT
// decided here: it is the per-type Render.CanBeChildOf(parent)
// method, so every Render type must answer it explicitly.
