package orgmcp

import (
	"context"
	"fmt"
	"hash/fnv"
	"io"
	"iter"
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
		var pending []string
		firstLine := true
		readLine := func() (string, bool, error) {
			if len(pending) > 0 {
				line := pending[0]
				pending = pending[1:]
				return line, true, nil
			}

			bytes, err := r.ReadBytes('\n')
			if len(bytes) > 0 {
				line := strings.TrimRight(string(bytes), "\r\n")
				if firstLine {
					line = strings.TrimPrefix(line, "\ufeff")
					firstLine = false
				}
				return line, true, nil
			}
			if err == io.EOF {
				return "", false, nil
			}
			if err != nil {
				return "", false, err
			}
			return "", false, nil
		}
		unreadLine := func(line string) {
			pending = append([]string{line}, pending...)
		}

		// YAML front matter is a file preamble, not Markdown content. Keep it
		// as one opaque verbatim block so list/heading lines inside it do not
		// become root items, and write it back with its original delimiters.
		if first, more, err := readLine(); err != nil {
			yield(ParsedItem{}, err)
			return
		} else if more {
			if strings.TrimSpace(first) == "---" {
				frontMatter := []string{first}
				closed := false
				for {
					next, nextMore, err := readLine()
					if err != nil {
						yield(ParsedItem{}, err)
						return
					}
					if !nextMore {
						break
					}
					frontMatter = append(frontMatter, next)
					delimiter := strings.TrimSpace(next)
					if delimiter == "---" || delimiter == "..." {
						closed = true
						break
					}
				}
				if closed {
					preamble := &PlainText{content: strings.Join(frontMatter, "\n"), indent: 0}
					if !yield(ParsedItem{Item: preamble, Parent: nil}, nil) {
						return
					}
				} else {
					pending = append(pending, frontMatter...)
				}
			} else {
				pending = append(pending, first)
			}
		}

		headersByLevel := map[int]*Header{}
		var currentHeader *Header
		var bulletStack []markdownBulletFrame
		lastListLine := false

		var pendingBlockName string
		var hasPendingBlockName bool
		var pendingBlockType string
		var hasPendingBlockType bool
		resetBlockMetadata := func() {
			pendingBlockName = ""
			hasPendingBlockName = false
			pendingBlockType = ""
			hasPendingBlockType = false
		}
		applyBlockOrHeaderComment := func(comment string) {
			var headerEntries []markdownMetadataEntry
			for _, entry := range parseMarkdownMetadataEntries(comment) {
				switch strings.ToUpper(entry.key) {
				case "#+NAME":
					pendingBlockName = unescapeMarkdownPropertyValue(entry.value)
					hasPendingBlockName = true
				case "#+TYPE":
					pendingBlockType = unescapeMarkdownPropertyValue(entry.value)
					hasPendingBlockType = true
				default:
					headerEntries = append(headerEntries, entry)
				}
			}
			if currentHeader != nil && len(headerEntries) > 0 {
				applyMarkdownHeaderEntries(currentHeader, headerEntries)
			}
		}

		tableNameCounts := map[string]int{}
		headerIDCounts := map[string]int{}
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
				unreadLine(next)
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
					unreadLine(next)
					break
				}
				rows = append(rows, normalizeMarkdownRow(parseMarkdownTableRow(next), len(headerCells)))
			}
			tbl, ok := newMarkdownTable(rows)
			if !ok {
				return nil, false, nil
			}
			if hasPendingBlockName && pendingBlockName != "" {
				tbl.SetName(pendingBlockName)
			} else {
				base := tbl.Uid().String()
				count := tableNameCounts[base]
				tableNameCounts[base] = count + 1
				if count > 0 {
					tbl.SetName(fmt.Sprintf("%s_%d", base, count+1))
				}
			}
			if hasPendingBlockType {
				tbl.SetTypes(pendingBlockType)
			}
			resetBlockMetadata()
			return tbl, true, nil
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
				lastListLine = false
				continue
			}

			indent := markdownIndent(line)
			topLevelIndentedCode := len(bulletStack) == 0 && indent >= 4
			insideListIndent := len(bulletStack) > 0 && indent > bulletStack[0].indent

			if level, title, ok := parseMarkdownHeading(trimmed); ok && indent <= 3 && !topLevelIndentedCode && !insideListIndent {
				resetBlockMetadata()
				lastListLine = false
				clear, comments := extractMarkdownMetadataComments(title)
				clear = stripMarkdownATXClosingHashes(clear)
				header := parseMarkdownHeader(level, clear)
				baseID := markdownHeaderFallbackID(level, clear)
				count := headerIDCounts[baseID]
				headerIDCounts[baseID] = count + 1
				defaultID := baseID
				if count > 0 {
					defaultID = fmt.Sprintf("%s_%d", baseID, count+1)
				}
				header.SetProperty("ID", defaultID)
				header.properties.parent = &header
				if commentsHaveMarkdownProperties(comments) {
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

			if marker, language, ok := parseMarkdownFenceOpen(trimmed); ok && !topLevelIndentedCode {
				lastListLine = false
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
				name := option.None[string]()
				if hasPendingBlockName && pendingBlockName != "" {
					name = option.Some(pendingBlockName)
				}
				resetBlockMetadata()
				lang := option.None[string]()
				if language != "" {
					lang = option.Some(language)
				}
				block := codeblock.NewCodeBlock(content.String(), name, lang)
				if !yield(ParsedItem{Item: &block, Parent: parent}, nil) {
					return
				}
				continue
			}

			if strings.Contains(line, "<!--") {
				for markdownCommentBalance(line) > 0 {
					next, more, err := readLine()
					if err != nil {
						yield(ParsedItem{}, err)
						return
					}
					if !more {
						break
					}
					line += "\n" + next
				}
				cleaned, comments := extractMarkdownMetadataComments(line)
				if len(comments) > 0 {
					for _, comment := range comments {
						applyBlockOrHeaderComment(comment)
					}
					if strings.TrimSpace(cleaned) == "" {
						continue
					}
					line = cleaned
				}
				trimmed = strings.TrimSpace(line)
				indent = markdownIndent(line)
				topLevelIndentedCode = len(bulletStack) == 0 && indent >= 4
				insideListIndent = len(bulletStack) > 0 && indent > bulletStack[0].indent
			}

			if key, value, ok := parseMarkdownBlockMetadataLine(trimmed); ok {
				lastListLine = false
				switch strings.ToUpper(key) {
				case "#+NAME":
					pendingBlockName = unescapeMarkdownPropertyValue(value)
					hasPendingBlockName = true
				case "#+TYPE":
					pendingBlockType = unescapeMarkdownPropertyValue(value)
					hasPendingBlockType = true
				}
				continue
			}

			if bullet, ok := parseMarkdownBulletLine(trimmed); ok && !topLevelIndentedCode {
				resetBlockMetadata()
				parent := containerFor(indent)
				bulletStack = append(bulletStack, markdownBulletFrame{indent: indent, bullet: bullet})
				lastListLine = true
				if !yield(ParsedItem{Item: bullet, Parent: parent}, nil) {
					return
				}
				continue
			}

			if !topLevelIndentedCode && !strings.HasPrefix(trimmed, ">") {
				if tbl, ok, err := tryReadTable(line); err != nil {
					yield(ParsedItem{}, err)
					return
				} else if ok {
					lastListLine = false
					parent := containerFor(indent)
					if !yield(ParsedItem{Item: tbl, Parent: parent}, nil) {
						return
					}
					continue
				}
			}

			resetBlockMetadata()
			var parent Render
			if len(bulletStack) > 0 && lastListLine && indent == 0 {
				parent = bulletStack[len(bulletStack)-1].bullet
			} else {
				parent = containerFor(indent)
			}
			_, parentIsBullet := parent.(*Bullet)
			lastListLine = parentIsBullet
			text := &PlainText{content: trimmed, indent: indent}
			if !yield(ParsedItem{Item: text, Parent: parent}, nil) {
				return
			}
		}
	}
}

func markdownIndent(line string) int {
	columns := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			columns++
		case '\t':
			columns += 4 - (columns % 4)
		default:
			return columns
		}
	}
	return columns
}

func stripMarkdownIndent(line string, indent int) string {
	trimmed := strings.TrimRight(line, "\r\n")
	if indent <= 0 {
		return trimmed
	}
	columns := 0
	i := 0
	for i < len(trimmed) && columns < indent {
		switch trimmed[i] {
		case ' ':
			columns++
			i++
		case '\t':
			width := 4 - (columns % 4)
			if columns+width > indent {
				extra := columns + width - indent
				return strings.Repeat(" ", extra) + trimmed[i+1:]
			}
			columns += width
			i++
		default:
			return trimmed[i:]
		}
	}
	return trimmed[i:]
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

	title = stripMarkdownATXClosingHashes(strings.TrimSpace(line[level:]))
	return level, title, true
}

func stripMarkdownATXClosingHashes(title string) string {
	// CommonMark ATX headings allow an optional closing run of #s preceded by
	// whitespace. A trailing # without a preceding space is part of the title.
	if !strings.HasSuffix(title, "#") {
		return title
	}
	start := len(title)
	for start > 0 && title[start-1] == '#' {
		start--
	}
	if start == 0 {
		return ""
	}
	if title[start-1] == ' ' || title[start-1] == '\t' {
		return strings.TrimRight(title[:start], " \t")
	}
	return title
}

func markdownHeaderFallbackID(level int, title string) string {
	hash := fnv.New32a()
	fmt.Fprintf(hash, "%d:%s", level, title)
	id := hash.Sum32()
	if id == 0 {
		id = 1
	}
	return fmt.Sprintf("%d", id)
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

type markdownMetadataEntry struct {
	key   string
	value string
}

func parseMarkdownMetadataEntries(comment string) []markdownMetadataEntry {
	entries := []markdownMetadataEntry{}
	for _, entry := range splitMarkdownMetadataEntries(comment) {
		key, value, ok := strings.Cut(entry, ":")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		entries = append(entries, markdownMetadataEntry{
			key:   key,
			value: strings.TrimSpace(value),
		})
	}
	return entries
}

func isMarkdownMetadataComment(comment string) bool {
	return len(parseMarkdownMetadataEntries(comment)) > 0
}

func commentsHaveMarkdownProperty(comments []string, property string) bool {
	for _, comment := range comments {
		for _, entry := range parseMarkdownMetadataEntries(comment) {
			if strings.EqualFold(entry.key, property) {
				return true
			}
		}
	}
	return false
}

func commentsHaveMarkdownProperties(comments []string) bool {
	for _, comment := range comments {
		for _, entry := range parseMarkdownMetadataEntries(comment) {
			switch strings.ToUpper(entry.key) {
			case "", "#+NAME", "#+TYPE", "SCHEDULED", "DEADLINE", "CLOSED":
				continue
			default:
				return true
			}
		}
	}
	return false
}

func extractMarkdownMetadataComments(text string) (string, []string) {
	var metadata []string
	var cleaned strings.Builder
	pos := 0
	for {
		startRel := strings.Index(text[pos:], "<!--")
		if startRel < 0 {
			cleaned.WriteString(text[pos:])
			break
		}
		start := pos + startRel
		endRel := strings.Index(text[start+4:], "-->")
		if endRel < 0 {
			cleaned.WriteString(text[pos:])
			break
		}
		end := start + 4 + endRel + 3
		comment := strings.TrimSpace(text[start+4 : end-3])
		cleaned.WriteString(text[pos:start])
		if isMarkdownMetadataComment(comment) {
			metadata = append(metadata, comment)
		} else {
			cleaned.WriteString(text[start:end])
		}
		pos = end
	}
	if len(metadata) == 0 {
		return text, nil
	}
	return strings.TrimSpace(cleaned.String()), metadata
}

func markdownCommentBalance(text string) int {
	return strings.Count(text, "<!--") - strings.Count(text, "-->")
}

func parseMarkdownBlockMetadataLine(trimmed string) (key, value string, ok bool) {
	upper := strings.ToUpper(trimmed)
	for _, prefix := range []string{"#+NAME:", "#+TYPE:"} {
		if strings.HasPrefix(upper, prefix) {
			return prefix[:len(prefix)-1], strings.TrimSpace(trimmed[len(prefix):]), true
		}
	}
	return "", "", false
}

func applyMarkdownMetadataComment(header *Header, comment string) {
	applyMarkdownHeaderEntries(header, parseMarkdownMetadataEntries(comment))
}

func applyMarkdownHeaderEntries(header *Header, entries []markdownMetadataEntry) {
	var scheduleParts []string
	for _, entry := range entries {
		switch strings.ToUpper(entry.key) {
		case "SCHEDULED", "DEADLINE", "CLOSED":
			scheduleParts = append(scheduleParts, strings.ToUpper(entry.key)+": "+entry.value)
		default:
			header.SetProperty(entry.key, unescapeMarkdownPropertyValue(entry.value))
		}
	}
	if len(scheduleParts) == 0 {
		return
	}
	scheduleReader := reader.NewFromString(strings.Join(scheduleParts, " ") + "\n")
	if parsed, ok := NewScheduleFromReader(scheduleReader).Split(); ok {
		mergeSchedule(header, parsed)
	}
}

func mergeSchedule(header *Header, parsed Schedule) {
	if existing, ok := header.schedule.Split(); ok {
		for status, value := range parsed.Values {
			existing.Values[status] = value
		}
		existing.parent = header
		header.schedule = option.Some(existing)
		return
	}
	parsed.parent = header
	header.schedule = option.Some(parsed)
}

type markdownFenceMarker struct {
	character byte
	length    int
}

func parseMarkdownFenceOpen(trimmed string) (markdownFenceMarker, string, bool) {
	if len(trimmed) < 3 {
		return markdownFenceMarker{}, "", false
	}
	character := trimmed[0]
	if character != '`' && character != '~' {
		return markdownFenceMarker{}, "", false
	}
	length := 0
	for length < len(trimmed) && trimmed[length] == character {
		length++
	}
	if length < 3 {
		return markdownFenceMarker{}, "", false
	}
	info := trimmed[length:]
	// A backtick fence's info string cannot contain another backtick;
	// otherwise this is inline triple-backtick prose, not a fence.
	if character == '`' && strings.ContainsRune(info, '`') {
		return markdownFenceMarker{}, "", false
	}
	return markdownFenceMarker{character: character, length: length}, strings.TrimSpace(info), true
}

func isMarkdownFenceClose(trimmed string, marker markdownFenceMarker) bool {
	length := 0
	for length < len(trimmed) && trimmed[length] == marker.character {
		length++
	}
	if length < marker.length {
		return false
	}
	return strings.TrimSpace(trimmed[length:]) == ""
}

func parseMarkdownListMarker(trimmed string) (bulletPrefix, int, bool) {
	if trimmed == "" {
		return "", 0, false
	}
	switch trimmed[0] {
	case '-', '*', '+':
		prefix := bulletPrefix(trimmed[:1])
		if len(trimmed) == 1 {
			return prefix, 1, true
		}
		if trimmed[1] != ' ' && trimmed[1] != '\t' {
			return "", 0, false
		}
		return prefix, 2, true
	}

	if trimmed[0] < '0' || trimmed[0] > '9' {
		return "", 0, false
	}
	digits := 0
	for digits < len(trimmed) && trimmed[digits] >= '0' && trimmed[digits] <= '9' {
		digits++
	}
	if digits == 0 || digits > 9 || digits >= len(trimmed) {
		return "", 0, false
	}
	delimiter := trimmed[digits]
	if delimiter != '.' && delimiter != ')' {
		return "", 0, false
	}
	markerEnd := digits + 1
	if markerEnd == len(trimmed) {
		return bulletPrefix(trimmed[:markerEnd]), markerEnd, true
	}
	if trimmed[markerEnd] != ' ' && trimmed[markerEnd] != '\t' {
		return "", 0, false
	}
	return bulletPrefix(trimmed[:markerEnd]), markerEnd + 1, true
}

func parseMarkdownBulletLine(trimmed string) (*Bullet, bool) {
	prefix, restStart, ok := parseMarkdownListMarker(trimmed)
	if !ok {
		return nil, false
	}

	rest := strings.TrimSpace(trimmed[restStart:])
	checkbox := NoCheck
	if len(rest) >= 3 && rest[0] == '[' && rest[2] == ']' && (len(rest) == 3 || rest[3] == ' ' || rest[3] == '\t') {
		if status, valid := bulletCheckboxStatus(rest[1]); valid {
			checkbox = status
			rest = strings.TrimSpace(rest[3:])
		}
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

	hash := fnv.New32a()
	for _, row := range rows {
		for _, cell := range row {
			hash.Write([]byte(cell))
			hash.Write([]byte{0})
		}
		hash.Write([]byte{1})
	}

	tbl := table.NewTable(fmt.Sprintf("table_%d", hash.Sum32()), rows[0])
	for _, cells := range rows[1:] {
		row := table.NewContentRow(cells)
		tbl.AddRow(tbl.Len(false), &row)
	}
	return tbl, true
}
