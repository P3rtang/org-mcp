package orgmcp

import (
	"context"
	"fmt"
	"io"
	"iter"
	"math/rand"
	"strings"

	codeblock "github.com/p3rtang/org-mcp/orgmcp/code-block"
	"github.com/p3rtang/org-mcp/orgmcp/table"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/reader"
	"github.com/p3rtang/org-mcp/utils/result"
)

// MarkdownParser is the Markdown front-end. It accepts plain Markdown as the
// baseline and layers the org-mcp markdown superset (statuses, progress,
// tags, properties comments, schedules, checkboxes, tables and fenced code)
// on top when present.
type MarkdownParser struct{}

func NewMarkdownParser() *MarkdownParser {
	return &MarkdownParser{}
}

var _ Parser = (*MarkdownParser)(nil)

func (MarkdownParser) FileType() FileType {
	return MarkdownFileType
}

func OrgFileFromMarkdown(ctx context.Context, r io.Reader) result.Result[*OrgFile] {
	return OrgFileFromParser(ctx, NewMarkdownParser(), r)
}

type markdownBulletFrame struct {
	indent int
	bullet *Bullet
}

func (p *MarkdownParser) Items(r *reader.PeekReader) iter.Seq2[ParsedItem, error] {
	return func(yield func(ParsedItem, error) bool) {
		var pending *string
		readLine := func() (string, bool, error) {
			if pending != nil {
				line := *pending
				pending = nil
				return line, true, nil
			}

			bytes, err := r.ReadBytes('\n')
			if len(bytes) > 0 {
				return strings.TrimRight(string(bytes), "\r\n"), true, nil
			}
			if err == io.EOF {
				return "", false, nil
			}
			if err != nil {
				return "", false, err
			}
			return "", false, nil
		}

		headersByLevel := map[int]*Header{}
		var currentHeader *Header
		var bulletStack []markdownBulletFrame

		containerFor := func(indent int) Render {
			for len(bulletStack) > 0 && bulletStack[len(bulletStack)-1].indent >= indent {
				bulletStack = bulletStack[:len(bulletStack)-1]
			}
			if len(bulletStack) > 0 {
				return bulletStack[len(bulletStack)-1].bullet
			}
			if currentHeader == nil {
				return nil
			}
			return currentHeader
		}

		tryReadTable := func(firstLine string) (*table.Table, bool, error) {
			if !hasUnescapedMarkdownPipe(firstLine) {
				return nil, false, nil
			}
			headerCells := parseMarkdownTableRow(firstLine)
			next, more, err := readLine()
			if err != nil {
				return nil, false, err
			}
			if !more {
				return nil, false, nil
			}
			delimiterCells := parseMarkdownTableRow(next)
			if len(delimiterCells) != len(headerCells) || !isMarkdownTableSeparator(delimiterCells) {
				pending = &next
				return nil, false, nil
			}

			rows := [][]string{headerCells}
			for {
				next, more, err := readLine()
				if err != nil {
					return nil, false, err
				}
				if !more {
					break
				}
				if !hasUnescapedMarkdownPipe(next) || strings.TrimSpace(next) == "" {
					pending = &next
					break
				}
				rows = append(rows, normalizeMarkdownRow(parseMarkdownTableRow(next), len(headerCells)))
			}
			tbl, ok := newMarkdownTable(rows)
			return tbl, ok, nil
		}

		for {
			line, ok, err := readLine()
			if err != nil {
				yield(ParsedItem{}, err)
				return
			}
			if !ok {
				return
			}

			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}

			indent := markdownIndent(line)

			if strings.HasPrefix(trimmed, "<!--") {
				if currentHeader != nil {
					_, comments := extractMarkdownComments(trimmed)
					for _, comment := range comments {
						applyMarkdownMetadataComment(currentHeader, comment)
					}
				}
				continue
			}

			if level, title, ok := parseMarkdownHeading(trimmed); ok {
				clear, comments := extractMarkdownComments(title)
				header := parseMarkdownHeader(level, clear)
				header.properties.parent = &header
				if commentsHaveMarkdownProperties(comments) {
					defaultID := header.Uid().String()
					header.properties = Properties{parent: &header}
					if !commentsHaveMarkdownProperty(comments, "ID") {
						header.SetProperty("ID", defaultID)
					}
				}
				for _, comment := range comments {
					applyMarkdownMetadataComment(&header, comment)
				}

				for deeper := range headersByLevel {
					if deeper > level {
						delete(headersByLevel, deeper)
					}
				}
				var parent Render
				for parentLevel := level - 1; parentLevel >= 1; parentLevel-- {
					if candidate, exists := headersByLevel[parentLevel]; exists {
						parent = candidate
						break
					}
				}
				headersByLevel[level] = &header
				currentHeader = &header
				bulletStack = nil

				if !yield(ParsedItem{Item: &header, Parent: parent}, nil) {
					return
				}
				continue
			}

			if marker, language, ok := parseMarkdownFenceOpen(trimmed); ok {
				parent := containerFor(indent)
				var content strings.Builder
				for {
					next, more, err := readLine()
					if err != nil {
						yield(ParsedItem{}, err)
						return
					}
					if !more {
						break
					}
					if isMarkdownFenceClose(strings.TrimSpace(next), marker) {
						break
					}
					contentLine := stripMarkdownIndent(next, indent)
					content.WriteString(contentLine)
					content.WriteRune('\n')
				}
				lang := option.None[string]()
				if language != "" {
					lang = option.Some(language)
				}
				block := codeblock.NewCodeBlock(content.String(), option.None[string](), lang)
				if !yield(ParsedItem{Item: &block, Parent: parent}, nil) {
					return
				}
				continue
			}

			if bullet, ok := parseMarkdownBulletLine(trimmed); ok {
				parent := containerFor(indent)
				bulletStack = append(bulletStack, markdownBulletFrame{indent: indent, bullet: bullet})
				if !yield(ParsedItem{Item: bullet, Parent: parent}, nil) {
					return
				}
				continue
			}

			if tbl, ok, err := tryReadTable(line); err != nil {
				yield(ParsedItem{}, err)
				return
			} else if ok {
				parent := containerFor(indent)
				if !yield(ParsedItem{Item: tbl, Parent: parent}, nil) {
					return
				}
				continue
			}

			parent := containerFor(indent)
			text := &PlainText{content: trimmed, indent: indent}
			if !yield(ParsedItem{Item: text, Parent: parent}, nil) {
				return
			}
		}
	}
}

func markdownIndent(line string) int {
	return len(line) - len(strings.TrimLeft(line, " "))
}

func stripMarkdownIndent(line string, indent int) string {
	trimmed := strings.TrimPrefix(line, strings.Repeat(" ", indent))
	return strings.TrimRight(trimmed, "\r\n")
}

func parseMarkdownHeading(line string) (level int, title string, ok bool) {
	if !strings.HasPrefix(line, "#") {
		return 0, "", false
	}
	for level < len(line) && line[level] == '#' {
		level++
	}
	if level == 0 || level > 6 {
		return 0, "", false
	}
	if level < len(line) && line[level] != ' ' && line[level] != '\t' {
		return 0, "", false
	}
	return level, strings.TrimSpace(line[level:]), true
}

func parseMarkdownHeader(level int, title string) Header {
	tokens := strings.Fields(title)
	status := None
	if len(tokens) > 0 {
		if parsed := StatusFromString(tokens[0]); parsed != None {
			status = parsed
			tokens = tokens[1:]
		}
	}

	var contentParts []string
	var tags TagList
	progress := option.None[Progress]()
	for _, token := range tokens {
		if p, ok := ProgressFromString(token).Split(); ok {
			progress = option.Some(p)
			continue
		}
		if parsedTags, ok := TagListFromString(token).Split(); ok {
			tags = append(tags, parsedTags...)
			continue
		}
		contentParts = append(contentParts, token)
	}

	header := NewHeader(status, strings.Join(contentParts, " "))
	header.SetLevel(level)
	header.Progress = progress
	if len(tags) > 0 {
		header.Tags = option.Some(tags)
	}
	return header
}

func commentsHaveMarkdownProperty(comments []string, property string) bool {
	for _, comment := range comments {
		for _, entry := range splitEscapedSemicolons(comment) {
			key, _, ok := strings.Cut(entry, ":")
			if ok && strings.EqualFold(strings.TrimSpace(key), property) {
				return true
			}
		}
	}
	return false
}

func commentsHaveMarkdownProperties(comments []string) bool {
	for _, comment := range comments {
		for _, entry := range splitEscapedSemicolons(comment) {
			key, _, ok := strings.Cut(entry, ":")
			if !ok {
				continue
			}
			switch strings.ToUpper(strings.TrimSpace(key)) {
			case "", "SCHEDULED", "DEADLINE", "CLOSED":
				continue
			default:
				return true
			}
		}
	}
	return false
}

func extractMarkdownComments(text string) (string, []string) {
	var comments []string
	for {
		start := strings.Index(text, "<!--")
		if start < 0 {
			break
		}
		end := strings.Index(text[start+4:], "-->")
		if end < 0 {
			break
		}
		end += start + 4
		comments = append(comments, strings.TrimSpace(text[start+4:end]))
		text = strings.TrimSpace(text[:start] + " " + text[end+3:])
	}
	return strings.TrimSpace(text), comments
}

func applyMarkdownMetadataComment(header *Header, comment string) {
	var scheduleParts []string
	for _, entry := range splitEscapedSemicolons(comment) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		key, value, ok := strings.Cut(entry, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		switch strings.ToUpper(key) {
		case "SCHEDULED", "DEADLINE", "CLOSED":
			scheduleParts = append(scheduleParts, key+": "+value)
		default:
			if key != "" {
				header.SetProperty(key, unescapeMarkdownPropertyValue(value))
			}
		}
	}
	if len(scheduleParts) == 0 {
		return
	}
	scheduleReader := reader.NewFromString(strings.Join(scheduleParts, "\n") + "\n")
	if schedule, ok := NewScheduleFromReader(scheduleReader).Split(); ok {
		schedule.parent = header
		header.schedule = option.Some(schedule)
	}
}

func parseMarkdownFenceOpen(trimmed string) (marker string, language string, ok bool) {
	switch {
	case strings.HasPrefix(trimmed, "```"):
		marker = "```"
	case strings.HasPrefix(trimmed, "~~~"):
		marker = "~~~"
	default:
		return "", "", false
	}
	return marker, strings.TrimSpace(trimmed[len(marker):]), true
}

func isMarkdownFenceClose(trimmed, marker string) bool {
	return strings.HasPrefix(trimmed, marker)
}

func parseMarkdownBulletLine(trimmed string) (*Bullet, bool) {
	if len(trimmed) < 2 {
		return nil, false
	}
	var prefix bulletPrefix
	switch trimmed[0] {
	case '-':
		prefix = Dash
	case '*':
		prefix = Star
	default:
		return nil, false
	}
	if trimmed[1] != ' ' {
		return nil, false
	}

	rest := strings.TrimSpace(trimmed[2:])
	checkbox := NoCheck
	if len(rest) > 3 && rest[0] == '[' && rest[2] == ']' && rest[3] == ' ' {
		checkbox = Unchecked
		switch rest[1] {
		case 'x', 'X':
			checkbox = Checked
		}
		rest = strings.TrimSpace(rest[4:])
	}

	return &Bullet{
		prefix:   prefix,
		checkbox: checkbox,
		content:  rest,
	}, true
}

func hasUnescapedMarkdownPipe(line string) bool {
	for i := 0; i < len(line); i++ {
		if line[i] == '\\' && i+1 < len(line) {
			i++
			continue
		}
		if line[i] == '|' {
			return true
		}
	}
	return false
}

func parseMarkdownTableRow(line string) []string {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "|") {
		trimmed = trimmed[1:]
	}
	if strings.HasSuffix(trimmed, "|") && !strings.HasSuffix(trimmed, `\|`) {
		trimmed = trimmed[:len(trimmed)-1]
	}

	cells := []string{}
	var cell strings.Builder
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] == '\\' && i+1 < len(trimmed) && trimmed[i+1] == '|' {
			cell.WriteByte('|')
			i++
			continue
		}
		if trimmed[i] == '|' {
			cells = append(cells, strings.TrimSpace(cell.String()))
			cell.Reset()
			continue
		}
		cell.WriteByte(trimmed[i])
	}
	cells = append(cells, strings.TrimSpace(cell.String()))
	return cells
}

func normalizeMarkdownRow(cells []string, columns int) []string {
	if len(cells) < columns {
		cells = append(cells, make([]string, columns-len(cells))...)
	}
	if len(cells) > columns {
		cells = cells[:columns]
	}
	return cells
}

func isMarkdownTableSeparator(cells []string) bool {
	if len(cells) == 0 {
		return false
	}
	for _, cell := range cells {
		cell = strings.TrimSpace(cell)
		if cell == "" || !strings.Contains(cell, "-") || strings.Trim(cell, "-: ") != "" {
			return false
		}
	}
	return true
}

func newMarkdownTable(rows [][]string) (*table.Table, bool) {
	if len(rows) == 0 || len(rows[0]) == 0 {
		return nil, false
	}

	tbl := table.NewTable(fmt.Sprintf("table_%d", rand.Intn(100000000)), rows[0])
	for _, cells := range rows[1:] {
		row := table.NewContentRow(cells)
		tbl.AddRow(tbl.Len(false), &row)
	}
	return tbl, true
}
