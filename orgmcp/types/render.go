package orgmcp_types

import (
	"strings"

	"github.com/p3rtang/org-mcp/utils/option"
)

type RenderStatus string

func (r RenderStatus) String() string {
	return string(r)
}

type WithChildren interface {
	AddChildren(...Render) error
	SetParent(Render) error
	RemoveChildren(...Uid) error
	Children() []Render
	ChildrenRec(depth int) []Render
	ChildIndentLevel() int
	Insert(int, Render) error
	Move(MoveOperation) error
}

type RenderBase interface {
	Uid() Uid
	ParentUid() Uid
	// TypeName is the item's stable, consumer-facing type name
	// ("header", "bullet", "text", "table", "codeblock", "file") —
	// never a Go type string. The SQLite index category set mirrors
	// these names (minus "file" for the root).
	TypeName() string
	// CanBeChildOf reports whether this item type may live under the
	// given parent. Every Render type implements it explicitly, so
	// adding a new type forces a conscious decision about every
	// parent kind (and the compiler rejects the type until it does).
	// This replaces central allow-list switches for child legality
	// (e.g. only bullets/text/codeblocks/tables under a bullet,
	// never headers).
	CanBeChildOf(parent Render) bool
	// CanAcceptChildren reports whether items may be moved under
	// this item (move target parents). Also a per-type method:
	// every new Render type must explicitly answer whether it can
	// have children at all, and the compiler rejects it until it
	// does. (Child-side legality is CanBeChildOf above.)
	CanAcceptChildren() bool
	Level() int
	IndentLevel() int
	Location(table map[Uid]int) int
	Path() string
	// File is the path of the org file this item belongs to ("" when the
	// item is detached from any file). Implementations walk the parent
	// chain to the OrgFile root, mirroring Path().
	File() string
	// FileType is the source format of the owning OrgFile root. Leaf
	// implementations walk the parent chain like File() and fall back to
	// OrgSourceFormat when detached.
	FileType() SourceFormat
	// Project is the index project label attached to the owning OrgFile
	// root (empty unless populated by search_memory); leaf implementations
	// walk the parent chain like File().
	Project() string
	// MarkdownChildIndent is the indentation for child blocks in Markdown
	// output. Root/header bodies render flush-left (0); each bullet level
	// adds two spaces. Implementations walk the parent chain like File().
	MarkdownChildIndent() int

	Status() RenderStatus
	CheckProgress() option.Option[Progress]
	TagList() TagList
}

type RenderOrg interface {
	RenderBase
	Render(builder *strings.Builder, depth int)
}

// MarkdownContentWriter writes item text content for Markdown
// output and carries the render's tracking detail. The concrete
// writer lives with the Org renderer (orgmcp.MarkdownWriter);
// leaf packages (table, codeblock) depend only on this interface.
// KeepTracking reports whether tracking comments (IDs, block
// names, schedules) are emitted at the writer's detail level.
type MarkdownContentWriter interface {
	WriteContent(builder *strings.Builder, content string)
	KeepTracking() bool
	Detail() MarkdownDetail
}

// FullMarkdownWriter is the verbatim, full-detail writer used by
// leaf items' plain RenderMarkdown entry points.
type FullMarkdownWriter struct{}

func (FullMarkdownWriter) WriteContent(builder *strings.Builder, content string) {
	builder.WriteString(content)
}

func (FullMarkdownWriter) KeepTracking() bool { return true }

func (FullMarkdownWriter) Detail() MarkdownDetail { return MarkdownDetailFull }

type RenderMarkdown interface {
	RenderBase
	RenderMarkdown(builder *strings.Builder, depth int)
	// RenderMarkdownWithWriter renders the item as Markdown through
	// the given writer. Parent renderers dispatch through this
	// method polymorphically — each item type handles its own
	// content conversion and tracking detail — instead of callers
	// type-asserting on concrete items.
	RenderMarkdownWithWriter(builder *strings.Builder, depth int, writer MarkdownContentWriter)
}

type Render interface {
	Printable
	RenderMarkdown
	WithChildren
}

// IsBlank reports whether r is a BlankLine, asserted via the
// IsBlank capability marker. This package cannot import the
// concrete BlankLine/Header types (they live in orgmcp, which
// imports this package), and TypeName() is output text — logic
// branches on the type assertion, never on the name string.
func IsBlank(r Render) bool {
	_, ok := r.(interface{ IsBlank() bool })
	return ok
}

// IsHeader reports whether r is a Header (see IsBlank).
func IsHeader(r Render) bool {
	_, ok := r.(interface{ IsHeader() bool })
	return ok
}

// CountNonBlankSiblings counts a parent's non-blank children.
// Positional UIDs (bullets .b<n>, text .t<n>, codeblocks .c<n>)
// index among these, so BlankLine items — tracked under their own
// .n<n> counter — never shift the UIDs of real content items.
func CountNonBlankSiblings(parent Render) int {
	n := 0
	for _, child := range parent.Children() {
		if !IsBlank(child) {
			n++
		}
	}
	return n
}

// CountPositionalSiblings counts a parent's positional (non-blank,
// non-header) children. Positional indexes must follow RENDER
// order, not slice order: OrgFile/Header rendering emits body
// children before headers (root preamble first, header body before
// subheaders), and headers carry persisted IDs rather than
// positional indexes — so an item appended after a header in the
// slice renders, and reparses, at the positional index it holds
// among positional siblings only. Counting headers (or slice
// position) made response UIDs for root/header appends diverge
// from the UIDs the saved file reparses to.
func CountPositionalSiblings(parent Render) int {
	n := 0
	for _, child := range parent.Children() {
		if !IsBlank(child) && !IsHeader(child) {
			n++
		}
	}
	return n
}

// CountBlankSiblings counts a parent's BlankLine children.
func CountBlankSiblings(parent Render) int {
	n := 0
	for _, child := range parent.Children() {
		if IsBlank(child) {
			n++
		}
	}
	return n
}

// Printable is the subset of Render that column printing reads, composed
// from the parts above: RenderOrg supplies RenderBase plus the org-mode
// Render method used for CONTENT, Preview covers PREVIEW, and Children()
// (the one WithChildren method printing needs, for CHILDREN_COUNT) is
// declared directly instead of pulling in the child mutators.
type Printable interface {
	RenderOrg
	Preview(length int) string
	Children() []Render
}
