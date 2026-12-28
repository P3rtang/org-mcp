package orgmcp

import (
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"time"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/orgmcp/table"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/reader"
	"github.com/p3rtang/org-mcp/utils/slice"
)

type HeaderStatus string

func StatusFromString(str string) HeaderStatus {
	switch strings.ToLower(str) {
	case "todo":
		return Todo
	case "next":
		return Next
	case "prog":
		return Prog
	case "revw":
		return Revw
	case "done":
		return Done
	case "delg":
		return Delg
	}

	return None
}

func (h *HeaderStatus) UnmarshalJSON(input []byte) error {
	switch strings.Trim(strings.ToLower(string(input)), "\"") {
	case "todo":
		*h = Todo
	case "next":
		*h = Next
	case "prog":
		*h = Prog
	case "revw":
		*h = Revw
	case "done":
		*h = Done
	case "delg":
		*h = Delg
	case "none":
	case "":
		*h = None
	default:
		return errors.New("invalid HeaderStatus value")
	}

	return nil
}

func (s HeaderStatus) String() string {
	if s == None || s == "" {
		return ""
	}

	return string(s)
}

func (s HeaderStatus) GetNext() HeaderStatus {
	switch s {
	case None:
		return Todo
	case Todo:
		return Next
	case Next:
		return Prog
	case Prog:
		return Done
	case Done:
		return None
	default:
		panic("unreachable")
	}
}

const (
	None HeaderStatus = "NONE"
	Todo HeaderStatus = "TODO"
	Next HeaderStatus = "NEXT"
	Prog HeaderStatus = "PROG"
	Revw HeaderStatus = "REVW"
	Done HeaderStatus = "DONE"
	Delg HeaderStatus = "DELG"
)

var DoneStatuses = []HeaderStatus{Revw, Done, Delg}

var SPECIAL_TOKENS = []string{"[", ":"}

// Enforce that Header implements the Render interface at compile time
var _ Render = (*Header)(nil)

type Header struct {
	status   HeaderStatus
	level    int
	Progress option.Option[Progress]
	Tags     option.Option[TagList]
	location int
	literal  bool
	// Setext marks a header parsed from a Markdown setext heading
	// (title underlined with === for level 1, --- for level 2).
	// Markdown rendering reproduces the underline form while the
	// property is set; org rendering ignores it (org has no setext
	// syntax), so the style does not survive a trip through an .org
	// file — by design, it is not expressible there. No separate
	// underline field is needed: in CommonMark === is always level
	// 1 and --- always level 2, so Level alone encodes the glyph.
	Setext bool

	Parent     option.Option[Render]
	children   []Render
	schedule   option.Option[Schedule]
	properties Properties
	embedding  option.Option[embeddings.Embedding]

	// A general set to store every uid obtained by its children.
	// This set is checked when adding children to avoid duplication of names
	childrenUids map[Uid]bool

	Content string
}

func NewHeader(status HeaderStatus, content string) Header {
	header := Header{
		status:   status,
		Progress: option.None[Progress](),
		Tags:     option.None[TagList](),
		literal:  true,

		Parent:    option.None[Render](),
		children:  []Render{},
		schedule:  option.None[Schedule](),
		embedding: option.None[embeddings.Embedding](),

		childrenUids: map[Uid]bool{},

		Content: content,
	}

	header.properties = NewPropertiesWithUID(&header)

	return header
}

// NewHeaderFromReader parses one Org header line and its optional trailing
// schedule/properties drawer directly from the shared reader. No pre-read raw
// string is threaded in by the caller.
func NewHeaderFromReader(r *reader.PeekReader) option.Option[*Header] {
	// An unterminated final line arrives with io.EOF alongside its
	// bytes; only a read with no bytes at all means "no header".
	line, err := r.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return option.None[*Header]()
	}

	str := strings.TrimSpace(string(line))
	if !strings.HasPrefix(str, "*") {
		return option.None[*Header]()
	}

	header := &Header{
		childrenUids: map[Uid]bool{},
	}

	next, stop := iter.Pull(strings.SplitSeq(str, " "))
	defer stop()

	level, _ := next()
	header.level = strings.Count(level, "*")

	part, end := next()

	header.status = StatusFromString(part)

	if header.status != None {
		part, end = next()
	}

	for end {
		handled := false
		if slice.Any(SPECIAL_TOKENS, func(char string) bool { return strings.HasPrefix(part, char) }) {
			switch part[0] {
			case '[':
				if parsed, ok := ProgressFromString(part).Split(); ok {
					header.Progress = option.Some(parsed)
					handled = true
				}
			case ':':
				if parsed, ok := TagListFromString(part).Split(); ok {
					header.Tags = option.Some(parsed)
					handled = true
				}
			}
		}
		if !handled {
			header.Content += part
			header.Content += " "
		}

		part, end = next()
		continue
	}

	header.Content = strings.TrimSpace(header.Content)

	header.schedule = NewScheduleFromReader(r).Map(func(s Schedule) Schedule {
		s.parent = header
		return s
	})

	header.properties = NewPropertiesFromReader(r)
	header.properties.parent = header

	return option.Some(header)
}

func (h *Header) AddChildren(render ...Render) error {
	// Check first for a mistaken uid that is duplicated.
	// Only then modification is allowed on this header.
	for _, r := range render {
		r.SetParent(h)

		if h.childrenUids[r.Uid()] {
			return fmt.Errorf(DUPLICATE_UID, h, h.Uid(), r.Uid())
		}
	}

	for _, r := range render {
		h.childrenUids[r.Uid()] = true
	}

	h.children = append(h.children, render...)

	return nil
}

func (h *Header) SetParent(render Render) error {
	h.Parent = option.Some(render)
	// Keep an explicitly parsed/assigned level (Org stars, Markdown heading
	// depth, SetLevel, ...) and only derive one for newly created headers
	// that do not have a level yet.
	if h.level == 0 {
		h.level = render.Level() + 1
	}
	h.location = len(render.Children())

	return nil
}

func (h *Header) RemoveChildren(uids ...Uid) error {
	h.children = slice.Filter(h.children, func(r Render) bool {
		return !slices.Contains(uids, r.Uid())
	})

	return nil
}

func (h *Header) Schedule() option.Option[*Schedule] {
	return option.Ref(&h.schedule)
}

func (h *Header) SetContent(c string) {
	h.Content = c
	h.literal = true
}

func (h *Header) Render(builder *strings.Builder, depth int) {
	// The progress cookie is 100% derived from checkbox children
	// (and the status word from the cookie): refresh it here so a
	// save never writes a stale cookie after children changed.
	// Previously only print paths (STATUS/PROGRESS columns) called
	// CheckProgress, so writes could persist outdated cookies.
	h.CheckProgress()
	builder.WriteString(strings.Repeat("*", h.Level()))
	builder.WriteString(" ")
	if h.status != None && h.status != "" {
		builder.WriteString(h.status.String())
		builder.WriteString(" ")
	}
	OrgWriter{}.WriteContent(builder, h.Content)

	h.Progress.Then(func(p Progress) {
		builder.WriteRune(' ')
		p.Render(builder)
	})

	h.Tags.Then(func(tl TagList) {
		builder.WriteRune(' ')
		tl.Render(builder)
	})

	if depth == 0 {
		builder.WriteRune('\n')
		return
	}

	builder.WriteRune('\n')

	h.schedule.Then(func(s Schedule) {
		s.Render(builder)
	})

	h.properties.Render(builder)

	var body []Render
	var subheaders []Render

	for _, child := range h.children {
		if _, ok := child.(*Header); ok {
			subheaders = append(subheaders, child)
		} else {
			body = append(body, child)
		}
	}

	// Adjacent table blocks must be separated by a blank line: org-mode
	// treats contiguous | rows as a single table, so two sibling tables
	// written without one would merge back into one on the next parse.
	previousWasTable := false
	for _, child := range body {
		_, isTable := child.(*table.Table)
		if isTable && previousWasTable {
			builder.WriteRune('\n')
		}
		child.Render(builder, depth-1)
		previousWasTable = isTable
	}

	for _, child := range subheaders {
		child.Render(builder, depth-1)
	}
}

func (h *Header) CheckProgress() option.Option[Progress] {
	if h.Progress.IsNone() && h.status != None && h.status != "" {
		return option.Some(NewProgress(option.Some(h.status == Done)))
	}

	return h.Progress.Map(func(_ Progress) Progress {
		progress := Progress{}

		for _, child := range h.children {
			child_progress := child.CheckProgress()

			if child_progress.IsNone() {
				continue
			}

			if child_progress.UnwrapPtr().Done() {
				progress.Complete += 1
			}

			progress.Total += 1
		}

		h.Progress = option.Some(progress)

		if h.Progress.AndThen(func(p Progress) bool { return p.Done() }) && h.status != None {
			h.status = Done
		} else if h.Progress.AndThen(func(p Progress) bool { return p.Prog() }) && h.status != None && h.status != Done {
			h.status = Prog
		}

		return progress
	})
}

func (p *Header) Location(table map[Uid]int) (loc int) {
	if val, ok := table[p.Uid()]; ok {
		return val
	}

	if parent, ok := p.Parent.Split(); ok {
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

func (h *Header) IndentLevel() int {
	return 0
}

func (h *Header) ChildIndentLevel() int {
	return h.level + 1
}

func (h *Header) Level() int {
	return h.level
}

func (h *Header) SetLevel(level int) {
	delta := level - h.level
	h.level = level

	if delta == 0 {
		return
	}

	shiftDescendantLevels(h, delta)
}

// shiftDescendantLevels applies a level delta to every descendant in
// one traversal: child headers shift their level, and plain text
// shifts its stored indent. PlainText stores its indent absolutely
// at parse time and renders it verbatim, unlike bullets/properties/
// tables whose rendering indent derives from the (new) level;
// leaving it stale makes a demoted org subtree unreadable on reparse
// (text less indented than the bullets around it). SetLevel derives
// the delta from the current level, so re-setting the same level is
// a no-op and the shift is idempotent per call.
func shiftDescendantLevels(parent Render, delta int) {
	for _, child := range parent.Children() {
		switch c := child.(type) {
		case *Header:
			c.level += delta
			shiftDescendantLevels(c, delta)
		case *PlainText:
			c.indent = max(0, c.indent+delta)
		default:
			shiftDescendantLevels(child, delta)
		}
	}
}

func (h *Header) AddChild(r Render) error {
	h.children = append(h.children, r)

	return nil
}

func (h *Header) Children() []Render {
	return h.children
}

func (b *Header) ChildrenRec(depth int) (children []Render) {
	if depth == 0 {
		return
	}

	for _, child := range b.Children() {
		children = append(children, child)
		children = append(children, child.ChildrenRec(depth-1)...)
	}

	return
}

func (b *Header) Uid() Uid {
	if prop, ok := b.properties.content["ID"]; ok && prop != nil {
		return NewUid(prop.String())
	}
	for key, prop := range b.properties.content {
		if strings.EqualFold(key, "ID") && prop != nil {
			return NewUid(prop.String())
		}
	}
	return NewUid("")
}

// GetParentUid returns the UID of the parent header, if it exists
func (h *Header) ParentUid() Uid {
	return h.Parent.Map(func(r Render) Uid {
		return r.Uid()
	}).UnwrapOr(NewUid(0))
}

// ParentRender returns the parent item for embedding breadcrumb traversal.
func (h *Header) ParentRender() Render {
	if parent, ok := h.Parent.Split(); ok {
		return parent
	}
	return nil
}

// FileType inherits the source format of the owning OrgFile root.
func (h *Header) FileType() FileType {
	if parent, ok := h.Parent.Split(); ok {
		return parent.FileType()
	}
	return OrgFileType
}

// Project inherits the project label attached to the owning OrgFile root.
func (h *Header) Project() string {
	if parent, ok := h.Parent.Split(); ok {
		return parent.Project()
	}
	return ""
}

func (h *Header) MarkdownChildIndent() int { return 0 }

// CreateSubheader creates a new header as a child of the current header
// The new header's level will be one more than the parent's level
// A unique UID will be generated and assigned using NewPropertiesWithUID
func (h *Header) CreateSubheader(title string, status HeaderStatus) *Header {
	newHeader := &Header{
		level:    h.Level() + 1,
		status:   status,
		Content:  title,
		Parent:   option.Some(Render(h)),
		children: []Render{},
	}

	newHeader.properties = NewPropertiesWithUID(newHeader)
	h.children = append(h.children, newHeader)

	return newHeader
}

// ToggleCheckboxByIndex finds a bullet at the given index within this header's children
// and toggles its checkbox state. Returns the updated bullet or an error.
func (h *Header) ToggleCheckboxByIndex(index int) (*Bullet, error) {
	if index < 0 || index >= len(h.children) {
		return nil, fmt.Errorf("index %d out of range", index)
	}

	bullet, ok := h.children[index].(*Bullet)
	if !ok {
		return nil, fmt.Errorf("child at index %d is not a bullet", index)
	}

	if !bullet.HasCheckbox() {
		return nil, fmt.Errorf("bullet at index %d does not have a checkbox", index)
	}

	bullet.ToggleCheckbox()
	return bullet, nil
}

// CompleteCheckboxByIndex finds a bullet at the given index within this header's children
// and marks it as completed. Returns the updated bullet or an error.
func (h *Header) CompleteCheckboxByIndex(index int) (*Bullet, error) {
	if index < 0 || index >= len(h.children) {
		return nil, fmt.Errorf("index %d out of range", index)
	}

	bullet, ok := h.children[index].(*Bullet)
	if !ok {
		return nil, fmt.Errorf("child at index %d is not a bullet", index)
	}

	if !bullet.HasCheckbox() {
		return nil, fmt.Errorf("bullet at index %d does not have a checkbox", index)
	}

	bullet.CompleteCheckbox()
	return bullet, nil
}

func (h *Header) Status() RenderStatus {
	return RenderStatus(h.status)
}

func (h *Header) SetStatus(status HeaderStatus) {
	if slices.Contains(DoneStatuses, status) && !slices.Contains(DoneStatuses, h.status) {
		h.schedule = option.Some(h.schedule.UnwrapOr(NewSchedule(h)).AppendSchedule(Closed, time.Now(), true))
	}

	h.status = status
}

func (h *Header) TagList() (list TagList) {
	if parent, ok := h.Parent.Split(); ok {
		list = parent.TagList()
	}

	if tags, ok := h.Tags.Split(); ok {
		// Tags inherit down the tree (org-mode default), but the
		// union must not repeat a tag the parent already contributed
		// (or one repeated in this header's own tag list).
		seen := make(map[string]bool, len(list)+len(tags))
		for _, tag := range list {
			seen[tag] = true
		}
		for _, tag := range tags {
			if !seen[tag] {
				seen[tag] = true
				list = append(list, tag)
			}
		}
	}

	return
}

func (h *Header) Preview(length int) string {
	return truncatePreview(h.Content, length)
}

func (h *Header) Path() string {
	if parent, ok := h.Parent.Split(); ok {
		return parent.Path() + "/" + h.Uid().String()
	}

	return h.Uid().String()
}

func (h *Header) TypeName() string { return "header" }

// IsHeader is a capability marker for packages that cannot import
// this concrete type (orgmcp/types, leaf packages): code that must
// distinguish headers from other Render items asserts this instead
// of comparing TypeName() strings (TypeName is output text).
func (h *Header) IsHeader() bool { return true }

// Headers nest under the file root and other headers — never under
// bullets (or any other content).
func (h *Header) CanBeChildOf(parent Render) bool {
	switch parent.(type) {
	case *OrgFile, *Header:
		return true
	}
	return false
}

func (h *Header) CanAcceptChildren() bool { return true }

func (h *Header) File() string {
	if parent, ok := h.Parent.Split(); ok {
		return parent.File()
	}

	return ""
}

func (h *Header) SetProperty(key string, value string) {
	h.properties.set(key, &stringProperty{
		str: value,
	})
}

func (h *Header) GetProperty(key string) option.Option[string] {
	if prop, ok := h.properties.content[key]; ok && prop != nil {
		return option.Some(prop.String())
	}
	for candidate, prop := range h.properties.content {
		if strings.EqualFold(candidate, key) && prop != nil {
			return option.Some(prop.String())
		}
	}

	return option.None[string]()
}
