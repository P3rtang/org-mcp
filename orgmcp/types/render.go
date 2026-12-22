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

type RenderMarkdown interface {
	RenderBase
	RenderMarkdown(builder *strings.Builder, depth int)
}

type Render interface {
	Printable
	RenderMarkdown
	WithChildren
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
