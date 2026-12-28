package orgmcp

import (
	"errors"
	"fmt"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
	o "github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/reader"
	"github.com/p3rtang/org-mcp/utils/slice"

	"os"
	"slices"
	"strings"
)

type BulletStatus int

const (
	NoCheck BulletStatus = iota
	Unchecked
	Checked
	Indeterminate
	IndeterminateCircle
)

func NewBulletStatus(str string) BulletStatus {
	switch strings.ToLower(str) {
	case "unchecked":
		return Unchecked
	case "checked":
		fallthrough
	case "check":
		return Checked
	case "indeterminate":
		return Indeterminate
	case "indeterminatecircle":
		return IndeterminateCircle
	default:
		return NoCheck
	}
}

func bulletCheckboxStatus(marker byte) (BulletStatus, bool) {
	switch marker {
	case ' ':
		return Unchecked, true
	case 'x', 'X':
		return Checked, true
	case '-':
		return Indeterminate, true
	case 'o', 'O':
		return IndeterminateCircle, true
	default:
		return NoCheck, false
	}
}

func bulletCheckboxMarker(status BulletStatus) string {
	switch status {
	case Unchecked:
		return "[ ]"
	case Checked:
		return "[x]"
	case Indeterminate:
		return "[-]"
	case IndeterminateCircle:
		return "[o]"
	default:
		return ""
	}
}

type bulletPrefix string

const (
	Star bulletPrefix = "*"
	Dash bulletPrefix = "-"
	Plus bulletPrefix = "+"
)

// configuredBulletPrefix resolves a bullet-marker env var:
// "star"/"*" and "dash"/"-" force that marker, "keep" keeps the
// marker a bullet already has (the caller decides the fallback
// for brand-new bullets), and unset/unknown values fall back to
// the category default. Bullets parsed from a file always keep
// their source marker regardless — these settings only affect
// bullets the tools create or convert.
func configuredBulletPrefix(envVar string, fallback bulletPrefix) (bulletPrefix, bool) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(envVar))) {
	case "dash", "-":
		return Dash, false
	case "star", "*":
		return Star, false
	case "keep":
		return fallback, true
	default:
		return fallback, false
	}
}

// plainBulletPrefix is the marker for newly created plain
// (checkbox=None) bullets. The default Star marker is
// deliberate: it visually distinguishes plain bullets from
// checkbox bullets. ORG_MCP_PLAIN_BULLET_MARKER=dash gives
// uniform Dash markers instead.
func plainBulletPrefix() bulletPrefix {
	prefix, _ := configuredBulletPrefix("ORG_MCP_PLAIN_BULLET_MARKER", Star)
	return prefix
}

// checkboxBulletPrefix is the marker for newly created or newly
// checked bullets, from ORG_MCP_CHECKBOX_BULLET_MARKER (default
// Dash).
func checkboxBulletPrefix() bulletPrefix {
	prefix, _ := configuredBulletPrefix("ORG_MCP_CHECKBOX_BULLET_MARKER", Dash)
	return prefix
}

type Bullet struct {
	checkbox BulletStatus
	content  string
	prefix   bulletPrefix
	index    int
	location int
	literal  bool

	parent   o.Option[Render]
	children []Render
}

// Enforce that Bullet implements the Render interface at compile time
var _ Render = (*Bullet)(nil)

func NewBulletFromReader(r *reader.PeekReader) o.Option[*Bullet] {
	bullet := Bullet{}

	line, err := r.ReadBytes('\n')

	// Unterminated final line: io.EOF arrives with the line's bytes;
	// only an empty read means "no bullet".
	if err != nil && len(line) == 0 {
		return o.None[*Bullet]()
	}

	str := strings.TrimLeft(string(line), " \t")

	if len(str) < 2 {
		return o.None[*Bullet]()
	}

	switch str[0] {
	case '*':
		bullet.prefix = Star
	case '-':
		bullet.prefix = Dash
	default:
		return o.None[*Bullet]()
	}

	if len(str) > 4 && str[2] == '[' && str[4] == ']' {
		if status, ok := bulletCheckboxStatus(str[3]); ok {
			bullet.checkbox = status
			bullet.content = strings.TrimSpace(str[5:])
		} else {
			bullet.content = strings.TrimSpace(str[2:])
		}
	} else {
		bullet.content = strings.TrimSpace(str[2:])
	}

	return option.Some(&bullet)
}

func NewBullet(parent Render, status BulletStatus) *Bullet {
	prefix := checkboxBulletPrefix()
	if status == NoCheck {
		prefix = plainBulletPrefix()
	}

	bullet := &Bullet{
		index:    CountPositionalSiblings(parent),
		parent:   o.Some(parent),
		prefix:   prefix,
		checkbox: status,
		literal:  true,
	}
	bullet.guardRootMarker(parent)

	parent.AddChildren(bullet)

	return bullet
}

func (b *Bullet) SetIndex(idx int) {
	b.index = idx
}

func (b *Bullet) SetContent(content string) {
	b.content = content
	b.literal = true
}

func (b *Bullet) CheckProgress() o.Option[Progress] {
	switch b.checkbox {
	case NoCheck:
		return o.None[Progress]()
	case Checked:
		return o.Some(NewProgress(o.Some(true)))
	case Unchecked, Indeterminate, IndeterminateCircle:
		return o.Some(NewProgress(o.Some(false)))
	default:
		panic("unreachable")
	}
}

func (b *Bullet) Render(builder *strings.Builder, depth int) {
	builder.WriteString(strings.Repeat(" ", b.IndentLevel()))

	// Render checkbox status
	if b.checkbox == NoCheck {
		fmt.Fprintf(builder, "%s ", string(b.prefix))
	} else {
		fmt.Fprintf(builder, "%s %s ", string(b.prefix), bulletCheckboxMarker(b.checkbox))
	}

	// Render content
	OrgWriter{}.WriteContent(builder, b.content)
	builder.WriteRune('\n')

	if depth == 0 {
		return
	}

	for _, child := range b.children {
		child.Render(builder, depth-1)
	}
}

func (b *Bullet) IndentLevel() int {
	return b.parent.Map(func(r Render) int {
		return r.ChildIndentLevel()
	}).UnwrapOr(0)
}

func (b *Bullet) ChildIndentLevel() int {
	return b.IndentLevel() + 2
}

func (b *Bullet) Level() int {
	return b.parent.Map(func(r Render) int { return r.Level() }).UnwrapOr(0)
}

func (b *Bullet) BulletLevel() int {
	level := 1

	if parent, ok := b.parent.Split(); ok {
		if parentBullet, ok := parent.(*Bullet); ok {
			level += parentBullet.BulletLevel()
		}
	}

	return level
}

func (p *Bullet) Location(table map[Uid]int) (loc int) {
	if val, ok := table[p.Uid()]; ok {
		return val
	}

	if parent, ok := p.parent.Split(); ok {
		loc += parent.Location(table)

		for i, child := range parent.ChildrenRec(-1) {
			if child.Uid() == p.Uid() {
				loc += i + 1
				break
			}
		}
	}

	return
}

func (b *Bullet) AddChildren(r ...Render) error {
	for _, child := range r {
		if !child.CanBeChildOf(b) {
			return errors.New("only bullets and plain text can be added as children to a bullet")
		}

		child.SetParent(b)
	}

	b.children = append(b.children, r...)

	return nil
}

// guardRootMarker forces the Dash marker at the file root: root
// parentage renders at column 0, the one position where `*` would
// reparse as a headline (a created bullet under the root, or a move
// to the root, would otherwise round-trip into a header with a
// generated ID drawer instead of staying a bullet). No other marker
// or checkbox state is representable at column 0 in org syntax
// either, so the dash is forced unconditionally.
func (b *Bullet) guardRootMarker(parent Render) {
	if _, isRoot := parent.(*OrgFile); isRoot {
		b.prefix = Dash
	}
}

func (b *Bullet) SetParent(render Render) error {
	// Identity, not UID equality: a detached fragment's root and the
	// destination file's root share UID `0` but are different parents,
	// and reparenting across them must actually take effect.
	if existing, ok := b.parent.Split(); ok && existing == render {
		return nil
	}

	b.SetIndex(CountPositionalSiblings(render))
	b.parent = option.Some(render)
	b.guardRootMarker(render)

	return nil
}

func (b *Bullet) RemoveChildren(uids ...Uid) error {
	b.children = slice.Filter(b.children, func(r Render) bool {
		return !slices.Contains(uids, r.Uid())
	})

	return nil
}

func (b *Bullet) Children() []Render {
	return b.children
}

func (b *Bullet) ChildrenRec(depth int) (children []Render) {
	if depth == 0 {
		return
	}

	for _, child := range b.Children() {
		children = append(children, child)
		children = append(children, child.ChildrenRec(depth-1)...)
	}

	return children
}

func (b *Bullet) Uid() Uid {
	return b.parent.Map(func(r Render) Uid {
		return NewUid(fmt.Sprintf("%s.b%d", r.Uid(), b.index))
	}).UnwrapOr(NewUid(-1))
}

func (b *Bullet) ParentUid() Uid {
	return b.parent.Map(func(r Render) Uid {
		return r.Uid()
	}).UnwrapOr(NewUid(0))
}

// ParentRender returns the parent item for embedding breadcrumb traversal.
func (b *Bullet) ParentRender() Render {
	if parent, ok := b.parent.Split(); ok {
		return parent
	}
	return nil
}

func (b *Bullet) FileType() FileType {
	if parent, ok := b.parent.Split(); ok {
		return parent.FileType()
	}
	return OrgFileType
}

func (b *Bullet) Project() string {
	if parent, ok := b.parent.Split(); ok {
		return parent.Project()
	}
	return ""
}

func (b *Bullet) MarkdownChildIndent() int {
	if parent, ok := b.parent.Split(); ok {
		return parent.MarkdownChildIndent() + 2
	}
	return 2
}

func (b *Bullet) SetCheckbox(s BulletStatus) {
	if s == NoCheck {
		b.checkbox = NoCheck
		if prefix, keep := configuredBulletPrefix("ORG_MCP_PLAIN_BULLET_MARKER", Star); !keep {
			b.prefix = prefix
		}
		if parent, ok := b.parent.Split(); ok {
			b.guardRootMarker(parent)
		}
	} else {
		b.checkbox = s
		if prefix, keep := configuredBulletPrefix("ORG_MCP_CHECKBOX_BULLET_MARKER", Dash); !keep {
			b.prefix = prefix
		}
	}
}

// ToggleCheckbox toggles the checkbox state between Unchecked and Checked.
// Indeterminate variants become Checked when explicitly toggled.
func (b *Bullet) ToggleCheckbox() {
	switch b.checkbox {
	case Unchecked, Indeterminate, IndeterminateCircle:
		b.checkbox = Checked
	case Checked:
		b.checkbox = Unchecked
	}
}

// CompleteCheckbox marks the checkbox as completed (checked)
// Only works for bullets that already have a checkbox (not NoCheck)
func (b *Bullet) CompleteCheckbox() {
	if b.checkbox != NoCheck {
		b.checkbox = Checked
	}
}

// HasCheckbox returns true if the bullet has a checkbox
func (b *Bullet) HasCheckbox() bool {
	return b.checkbox != NoCheck
}

func (b *Bullet) Status() RenderStatus {
	switch b.checkbox {
	case Unchecked:
		return "UNCHECKED"
	case Checked:
		return "CHECKED"
	case Indeterminate, IndeterminateCircle:
		return "INDETERMINATE"
	default:
		return ""
	}
}

func (b *Bullet) TagList() (list TagList) {
	if parent, ok := b.parent.Split(); ok {
		list = parent.TagList()
	}

	return
}

func (b *Bullet) Preview(length int) string {
	return truncatePreview(b.content, length)
}

func (b *Bullet) Path() string {
	if parent, ok := b.parent.Split(); ok {
		return parent.Path() + "/" + b.Uid().String()
	}

	return b.Uid().String()
}

func (b *Bullet) TypeName() string { return "bullet" }

// Bullets nest under the root, headers, and other bullets.
func (b *Bullet) CanBeChildOf(parent Render) bool {
	switch parent.(type) {
	case *OrgFile, *Header, *Bullet:
		return true
	}
	return false
}

func (b *Bullet) CanAcceptChildren() bool { return true }

func (b *Bullet) File() string {
	if parent, ok := b.parent.Split(); ok {
		return parent.File()
	}

	return ""
}
