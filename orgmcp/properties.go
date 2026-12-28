package orgmcp

import (
	"fmt"
	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/reader"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"time"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

type PropValue interface {
	Date() option.Option[time.Time]
	String() string
	Int() option.Option[int]
}

type dateProperty struct {
	time time.Time
}

func (d *dateProperty) Date() option.Option[time.Time] {
	return option.Some(d.time)
}

func (d *dateProperty) String() string {
	return d.time.String()
}

func (d *dateProperty) Int() option.Option[int] {
	return option.Some(int(d.time.UnixMilli()))
}

type stringProperty struct {
	str string
}

func (s *stringProperty) Date() option.Option[time.Time] {
	return option.None[time.Time]()
}

func (s *stringProperty) String() string {
	return s.str
}

func (s *stringProperty) Int() option.Option[int] {
	if num, err := strconv.Atoi(s.str); err == nil {
		return option.Some(num)
	}

	return option.None[int]()
}

type intProperty struct {
	num int
}

func (i *intProperty) Date() option.Option[time.Time] {
	return option.None[time.Time]()
}

func (i *intProperty) String() string {
	return strconv.Itoa(i.num)
}

func (i *intProperty) Int() option.Option[int] {
	return option.Some(i.num)
}

type Properties struct {
	parent  Render
	content map[string]PropValue
	order   []string
}

func (p *Properties) set(key string, value PropValue) {
	// The ID key is canonicalized: a lowercase :id: in a drawer is
	// recognized as the header ID (Uid() already matches
	// case-insensitively) and rendered back as :ID:, so identity
	// checks and collision detection see one canonical key.
	if strings.EqualFold(key, "ID") {
		key = "ID"
	}
	if p.content == nil {
		p.content = make(map[string]PropValue)
	}
	if _, exists := p.content[key]; !exists {
		p.order = append(p.order, key)
	}
	p.content[key] = value
}

func (p *Properties) orderedKeys() []string {
	keys := make([]string, 0, len(p.content))
	seen := make(map[string]bool, len(p.content))
	for _, key := range p.order {
		if _, exists := p.content[key]; !exists || seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}
	if len(keys) < len(p.content) {
		extras := make([]string, 0, len(p.content)-len(keys))
		for key := range p.content {
			if !seen[key] {
				extras = append(extras, key)
			}
		}
		sort.Strings(extras)
		keys = append(keys, extras...)
	}
	return keys
}

// generateUID returns an 8-digit pseudo-random identifier as a string.
func NewPropertiesWithUID(parent *Header) Properties {
	p := Properties{parent: parent}
	p.set("ID", &intProperty{num: rand.Intn(100000000)})
	return p
}

func NewPropertiesFromReader(reader *reader.PeekReader) (p Properties) {
	p.content = make(map[string]PropValue)

	// Tolerate blank lines between the heading (or its planning
	// line) and the drawer: otherwise the drawer is orphaned as
	// plain text while we render a second, generated drawer.
	for {
		peeked, peekErr := reader.PeekBytes('\n')
		if peekErr != nil || strings.TrimSpace(string(peeked)) != "" {
			break
		}
		reader.Discard()
	}

	bytes, err := reader.PeekBytes('\n')

	// newline not found return a default generation
	if err != nil {
		p.set("ID", &intProperty{num: rand.Intn(100000000)})
		return
	}

	// properties not found return None
	if !strings.Contains(string(bytes), ":PROPERTIES:") {
		p.set("ID", &intProperty{num: rand.Intn(100000000)})
		return
	}

	// advance the reader
	reader.Discard()

	// TODO: should also parse dates between [...]
	for bytes, err := reader.ReadBytes('\n'); err == nil && !strings.Contains(string(bytes), ":END:"); bytes, err = reader.ReadBytes('\n') {
		mapping := strings.SplitN(string(bytes), ":", 3)
		if len(mapping) >= 3 {
			p.set(strings.TrimSpace(mapping[1]), &stringProperty{str: strings.TrimSpace(mapping[2])})
		}
	}

	// Assign a UID if missing
	if _, hasUID := p.content["ID"]; !hasUID {
		p.set("ID", &intProperty{num: rand.Intn(100000000)})
	}

	return
}

func (p *Properties) IndentLevel() int {
	return p.parent.ChildIndentLevel()
}

func (p *Properties) ChildIndentLevel() int {
	return p.IndentLevel()
}

// Render writes the properties drawer to the given strings.Builder in org-mode format.
// Example output:
// :PROPERTIES:
// :KEY1: value1
// :KEY2: value2
// :END:
func (p *Properties) Render(sb *strings.Builder) {
	if p == nil || len(p.content) == 0 {
		return
	}

	sb.WriteString(strings.Repeat(" ", p.IndentLevel()))
	sb.WriteString(":PROPERTIES:\n")

	for _, k := range p.orderedKeys() {
		sb.WriteString(strings.Repeat(" ", p.IndentLevel()))
		fmt.Fprintf(sb, ":%s: %s\n", k, p.content[k].String())
	}

	sb.WriteString(strings.Repeat(" ", p.IndentLevel()))
	sb.WriteString(":END:\n")
}

func (p *Properties) RenderMarkdown(builder *strings.Builder) {
	keys := p.orderedKeys()
	if len(keys) == 0 {
		return
	}

	builder.WriteString("<!-- ")
	for index, k := range keys {
		if index > 0 {
			builder.WriteString("; ")
		}
		fmt.Fprintf(builder, "%s: %s", k, escapeMarkdownPropertyValue(p.content[k].String()))
	}
	builder.WriteString("-->\n")
}

func escapeMarkdownPropertyValue(value string) string {
	var builder strings.Builder
	for i := 0; i < len(value); i++ {
		if strings.HasPrefix(value[i:], "-->") {
			builder.WriteString(`--\>`)
			i += 2
			continue
		}
		switch value[i] {
		case '\\':
			builder.WriteString(`\\`)
		case ';':
			builder.WriteString(`\;`)
		default:
			builder.WriteByte(value[i])
		}
	}
	return builder.String()
}

func unescapeMarkdownPropertyValue(value string) string {
	var builder strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] == '\\' && i+1 < len(value) {
			switch value[i+1] {
			case '\\', ';', '>':
				builder.WriteByte(value[i+1])
				i++
				continue
			}
		}
		builder.WriteByte(value[i])
	}
	return builder.String()
}

func splitMarkdownMetadataEntries(value string) []string {
	parts := []string{}
	start := 0
	for i := 0; i < len(value); i++ {
		if value[i] == '\\' && i+1 < len(value) {
			i++
			continue
		}
		if value[i] == ';' || value[i] == '\n' || value[i] == '\r' {
			parts = append(parts, strings.TrimSpace(value[start:i]))
			start = i + 1
		}
	}
	parts = append(parts, strings.TrimSpace(value[start:]))
	return parts
}
