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

type markdownSourceLine struct {
	text   string
	number int
}

func (p *MarkdownParser) Items(r *reader.PeekReader) iter.Seq2[ParsedItem, error] {
	return func(yield func(ParsedItem, error) bool) {
		var pending []markdownSourceLine
		firstLine := true
		readLine := func() (markdownSourceLine, bool, error) {
			if len(pending) > 0 {
				line := pending[0]
				pending = pending[1:]
				return line, true, nil
			}

			currentNumber := r.LineNumber()
			bytes, err := r.ReadBytes('\n')
			if len(bytes) > 0 {
				raw := strings.TrimRight(string(bytes), "\r\n")
				parts := strings.Split(raw, "\r")
				line := parts[0]
				if len(parts) > 1 {
					for idx, part := range parts[1:] {
						pending = append(pending, markdownSourceLine{text: part, number: currentNumber + idx + 1})
					}
				}
				if firstLine {
					line = strings.TrimPrefix(line, "\ufeff")
					firstLine = false
				}
				return markdownSourceLine{text: line, number: currentNumber}, true, nil
			}
			if err == io.EOF {
				return markdownSourceLine{}, false, nil
			}
			if err != nil {
				return markdownSourceLine{}, false, err
			}
			return markdownSourceLine{}, false, nil
		}
		unreadLine := func(line markdownSourceLine) {
			pending = append([]markdownSourceLine{line}, pending...)
		}

		// YAML front matter is a file preamble, not Markdown content. Keep it
		// as one opaque verbatim block so list/heading lines inside it do not
		// become root items, and write it back with its original delimiters.
		if first, more, err := readLine(); err != nil {
			yield(ParsedItem{}, err)
			return
		} else if more {
			if strings.TrimSpace(first.text) == "---" {
				frontMatterLines := []markdownSourceLine{first}
				frontMatterText := []string{first.text}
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
					frontMatterLines = append(frontMatterLines, next)
					frontMatterText = append(frontMatterText, next.text)
					delimiter := strings.TrimSpace(next.text)
					if delimiter == "---" || delimiter == "..." {
						closed = true
						break
					}
				}
				if closed {
					preamble := &PlainText{content: strings.Join(frontMatterText, "\n"), indent: 0}
					if !yield(ParsedItem{Item: preamble, Parent: nil, Line: first.number}, nil) {
						return
					}
				} else {
					pending = append(frontMatterLines, pending...)
				}
			} else {
				pending = append([]markdownSourceLine{first}, pending...)
			}
		}

		headersByLevel := map[int]*Header{}
		var currentHeader *Header
		var bulletStack []markdownBulletFrame
		lastListLine := false
		prevBlank := false

		var pendingBlockName string
		var hasPendingBlockName bool
		var pendingBlockType string
		var hasPendingBlockType bool
		var pendingHeaderEntries []markdownMetadataEntry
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
			if len(headerEntries) == 0 {
				return
			}
			if currentHeader != nil {
				applyMarkdownHeaderEntries(currentHeader, headerEntries)
			} else {
				pendingHeaderEntries = append(pendingHeaderEntries, headerEntries...)
			}
		}

		usedTableNames := map[string]bool{}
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

		// emitHeading builds a header from a heading title (ATX
		// `#`-form or setext underlined form) and yields it with its
		// resolved parent. Setext headings keep the Setext property
		// so Markdown rendering reproduces the underline; the level
		// alone decides === (1) vs --- (2). Returns false when the
		// consumer stops iteration.
		emitHeading := func(level int, rawTitle string, lineNo int, setext bool) bool {
			resetBlockMetadata()
			lastListLine = false

			clear, comments := extractMarkdownMetadataComments(rawTitle)
			if !setext {
				clear = stripMarkdownATXClosingHashes(clear)
			}

			header := parseMarkdownHeader(level, clear)
			header.Setext = setext

			defaultID := markdownHeadingDefaultID(headerIDCounts, level, clear)

			entries := markdownHeadingEntries(pendingHeaderEntries, comments)
			pendingHeaderEntries = nil

			prepareMarkdownHeader(&header, entries, defaultID)

			for deeper := range headersByLevel {
				if deeper > level {
					delete(headersByLevel, deeper)
				}
			}

			headingParent := markdownHeadingParent(headersByLevel, level)
			headersByLevel[level] = &header
			currentHeader = &header
			bulletStack = nil

			return yield(ParsedItem{Item: &header, Parent: headingParent, Line: lineNo}, nil)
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
			delimiterCells := parseMarkdownTableRow(next.text)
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
				if !hasUnescapedMarkdownPipe(next.text) || strings.TrimSpace(next.text) == "" {
					unreadLine(next)
					break
				}
				rows = append(rows, normalizeMarkdownRow(parseMarkdownTableRow(next.text), len(headerCells)))
			}
			tbl, ok := newMarkdownTable(rows, delimiterCells)
			if !ok {
				return nil, false, nil
			}
			if hasPendingBlockName && pendingBlockName != "" {
				tbl.SetName(pendingBlockName)
				usedTableNames[pendingBlockName] = true
			} else {
				base := tbl.Uid().String()
				candidate := base
				for suffix := 2; usedTableNames[candidate]; suffix++ {
					candidate = fmt.Sprintf("%s_%d", base, suffix)
				}
				usedTableNames[candidate] = true
				if candidate != base {
					tbl.SetName(candidate)
				}
			}
			if hasPendingBlockType {
				tbl.SetTypes(pendingBlockType)
			}
			resetBlockMetadata()
			return tbl, true, nil
		}

		for {
			sourceLine, ok, err := readLine()
			if err != nil {
				yield(ParsedItem{}, err)
				return
			}
			if !ok {
				return
			}
			line := sourceLine.text
			lineNo := sourceLine.number

			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				lastListLine = false
				// Blank lines are data (one BlankLine item per run;
				// repeats collapse — canonical layout on write is
				// intended). The parent is resolved without
				// popping the bullet stack, so a loose list keeps
				// its nesting after the blank.
				if !prevBlank {
					indent := markdownIndent(line)
					var parent Render
					for i := len(bulletStack) - 1; i >= 0; i-- {
						if bulletStack[i].indent < indent {
							parent = bulletStack[i].bullet
							break
						}
					}
					if parent == nil && currentHeader != nil {
						parent = currentHeader
					}
					if !yield(ParsedItem{Item: &BlankLine{}, Parent: parent, Line: lineNo}, nil) {
						return
					}
				}
				prevBlank = true
				continue
			}
			prevBlank = false

			indent := markdownIndent(line)
			topLevelIndentedCode := len(bulletStack) == 0 && indent >= 4
			insideListIndent := len(bulletStack) > 0 && indent > bulletStack[0].indent

			if level, title, ok := parseMarkdownHeading(trimmed); ok && indent <= 3 && !topLevelIndentedCode && !insideListIndent {
				if !emitHeading(level, title, lineNo, false) {
					return
				}
				continue
			}

			if marker, language, ok := parseMarkdownFenceOpen(trimmed); ok && !topLevelIndentedCode {
				lastListLine = false
				if strings.Contains(language, "<!--") {
					if cleanedInfo, comments := extractMarkdownMetadataComments(language); len(comments) > 0 {
						for _, comment := range comments {
							applyBlockOrHeaderComment(comment)
						}
						language = strings.TrimSpace(cleanedInfo)
						if fields := strings.Fields(language); len(language) > 0 && strings.ContainsAny(language, " \t") {
							language = fields[0]
						}
					}
				}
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
					if isMarkdownFenceClose(strings.TrimSpace(next.text), marker) {
						break
					}
					contentLine := stripMarkdownIndent(next.text, indent)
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
				if !yield(ParsedItem{Item: &block, Parent: parent, Line: lineNo}, nil) {
					return
				}
				continue
			}

			if strings.HasPrefix(trimmed, "<!--") && strings.Contains(line, "<!--") {
				for markdownCommentBalance(line) > 0 {
					next, more, err := readLine()
					if err != nil {
						yield(ParsedItem{}, err)
						return
					}
					if !more {
						break
					}
					line += "\n" + next.text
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

			// Thematic break (---, ***, ___): always a Divider item,
			// whatever the indentation (round-2 decision: inside a
			// bullet it parents to that bullet via containerFor). A
			// --- directly under a text line never reaches here —
			// the setext lookahead at the text fallthrough consumes
			// it as a heading underline first.
			if isMarkdownThematicBreak(trimmed) && !topLevelIndentedCode {
				lastListLine = false
				parent := containerFor(indent)
				if !yield(ParsedItem{Item: &Divider{}, Parent: parent, Line: lineNo}, nil) {
					return
				}
				continue
			}

			if bullet, ok := parseMarkdownBulletLine(trimmed); ok && !topLevelIndentedCode {
				resetBlockMetadata()
				parent := containerFor(indent)
				bulletStack = append(bulletStack, markdownBulletFrame{indent: indent, bullet: bullet})
				lastListLine = true
				if !yield(ParsedItem{Item: bullet, Parent: parent, Line: lineNo}, nil) {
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
					if !yield(ParsedItem{Item: tbl, Parent: parent, Line: lineNo}, nil) {
						return
					}
					continue
				}
			}

			// Setext heading: this text line directly underlined by
			// === (level 1) or --- (level 2) is a heading. Peek the
			// next line before yielding the text; only single-line
			// titles convert (earlier paragraph lines stay text).
			// Eligible only when no bullet frame survives popping at
			// this indent (the title is not list content) — frames
			// still on the stack from a preceding list at deeper
			// indents do not block it.
			setextEligible := indent <= 3

			for _, frame := range bulletStack {
				if frame.indent < indent {
					setextEligible = false
					break
				}
			}

			// A lazy continuation line of a bullet (flush-left text
			// directly after a list item) is bullet content, not a
			// setext title — the underline must not promote it out
			// of the bullet into a sibling header.
			if lastListLine && indent == 0 && len(bulletStack) > 0 {
				setextEligible = false
			}

			if setextEligible && !topLevelIndentedCode && !strings.HasPrefix(trimmed, ">") {
				next, more, err := readLine()
				if err != nil {
					yield(ParsedItem{}, err)
					return
				}
				if more {
					if lvl, isSetext := markdownSetextLevel(next.text); isSetext {
						if !emitHeading(lvl, trimmed, lineNo, true) {
							return
						}
						continue
					}
					unreadLine(next)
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
			textContent, wasLiteral := unescapeMarkdownLiteralLine(trimmed)
			text := &PlainText{content: textContent, indent: indent, literal: wasLiteral}
			if !yield(ParsedItem{Item: text, Parent: parent, Line: lineNo}, nil) {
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
	line = strings.TrimPrefix(line, "\ufeff")
	if !strings.HasPrefix(line, "#") {
		return 0, "", false
	}
	for level < len(line) && line[level] == '#' {
		level++
	}
	if level == 0 {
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
	rest := strings.TrimSpace(title)
	status := None
	if rest != "" {
		first := rest
		remainder := ""
		if idx := strings.IndexAny(rest, " \t"); idx >= 0 {
			first = rest[:idx]
			remainder = strings.TrimLeft(rest[idx:], " \t")
		}
		if parsed := StatusFromString(first); parsed != None {
			status = parsed
			rest = remainder
		}
	}

	var tags TagList
	progress := option.None[Progress]()
	for {
		trimmed := strings.TrimRight(rest, " \t")
		if trimmed == "" {
			rest = ""
			break
		}
		lastSep := strings.LastIndexAny(trimmed, " \t")
		token := trimmed
		prefix := ""
		if lastSep >= 0 {
			token = trimmed[lastSep+1:]
			prefix = strings.TrimRight(trimmed[:lastSep], " \t")
		}
		if progress.IsNone() {
			if p, ok := ProgressFromString(token).Split(); ok {
				progress = option.Some(p)
				rest = prefix
				continue
			}
		}
		if parsedTags, ok := TagListFromString(token).Split(); ok {
			tags = append(parsedTags, tags...)
			rest = prefix
			continue
		}
		rest = trimmed
		break
	}

	rest, wasLiteral := unescapeMarkdownHeaderLiteral(rest)
	header := NewHeader(status, rest)
	header.literal = wasLiteral
	header.SetLevel(level)
	header.Progress = progress
	if len(tags) > 0 {
		header.Tags = option.Some(tags)
	}
	return header
}

// markdownHeadingDefaultID returns the fallback ID for a heading
// title, uniquified against the counts seen so far this parse
// (first occurrence keeps the bare hash, repeats get _2, _3, ...).
func markdownHeadingDefaultID(counts map[string]int, level int, clear string) string {
	baseID := markdownHeaderFallbackID(level, clear)

	count := counts[baseID]
	counts[baseID] = count + 1

	if count == 0 {
		return baseID
	}

	return fmt.Sprintf("%s_%d", baseID, count+1)
}

// markdownHeadingEntries collects a heading's metadata entries:
// the pending entries carried from preceding comments plus the
// entries in comments embedded in the title line, block metadata
// (#+NAME/#+TYPE) filtered out.
func markdownHeadingEntries(pending []markdownMetadataEntry, comments []string) []markdownMetadataEntry {
	entries := append([]markdownMetadataEntry{}, pending...)

	for _, comment := range comments {
		entries = append(entries, parseMarkdownMetadataEntries(comment)...)
	}

	return filterMarkdownHeaderEntries(entries)
}

// prepareMarkdownHeader installs a heading's ID and metadata
// entries: the fallback ID is the default, an explicit ID entry
// wins, and a properties-bearing entry set resets the property
// drawer so scheduled/property comments do not inherit stale
// parse-time properties.
func prepareMarkdownHeader(header *Header, entries []markdownMetadataEntry, defaultID string) {
	header.SetProperty("ID", defaultID)
	header.properties.parent = header

	if markdownEntriesHaveHeaderProperties(entries) {
		header.properties = Properties{parent: header}
		if !markdownEntriesHaveKey(entries, "ID") {
			header.SetProperty("ID", defaultID)
		}
	}

	applyMarkdownHeaderEntries(header, entries)

	if header.GetProperty("ID").UnwrapOrDefault() == "" {
		header.SetProperty("ID", defaultID)
	}
}

// markdownHeadingParent finds the nearest surviving ancestor
// header for a heading at level (nil = file root).
func markdownHeadingParent(headersByLevel map[int]*Header, level int) Render {
	for parentLevel := level - 1; parentLevel >= 1; parentLevel-- {
		if candidate, exists := headersByLevel[parentLevel]; exists {
			return candidate
		}
	}

	return nil
}

type markdownMetadataEntry struct {
	key   string
	value string
}

func isValidMarkdownMetadataKey(key string) bool {
	if key == "" {
		return false
	}
	if key == "#+NAME" || key == "#+TYPE" {
		return true
	}
	for i, r := range key {
		isLetter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		isDigit := r >= '0' && r <= '9'
		if i == 0 && !isLetter {
			return false
		}
		if !isLetter && !isDigit && r != '_' && r != '-' {
			return false
		}
	}
	return true
}

func parseMarkdownMetadataEntries(comment string) []markdownMetadataEntry {
	entries, ok := parseStrictMarkdownMetadataEntries(comment)
	if !ok {
		return nil
	}
	return entries
}

func parseStrictMarkdownMetadataEntries(comment string) ([]markdownMetadataEntry, bool) {
	entries := []markdownMetadataEntry{}
	for _, raw := range splitMarkdownMetadataEntries(comment) {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		key, value, ok := strings.Cut(entry, ":")
		if !ok {
			return nil, false
		}
		key = strings.ToUpper(strings.TrimSpace(key))
		if !isValidMarkdownMetadataKey(key) {
			return nil, false
		}
		entries = append(entries, markdownMetadataEntry{
			key:   key,
			value: strings.TrimSpace(value),
		})
	}
	return entries, len(entries) > 0
}

func isMarkdownMetadataComment(comment string) bool {
	_, ok := parseStrictMarkdownMetadataEntries(comment)
	return ok
}

func filterMarkdownHeaderEntries(entries []markdownMetadataEntry) []markdownMetadataEntry {
	filtered := make([]markdownMetadataEntry, 0, len(entries))
	for _, entry := range entries {
		switch strings.ToUpper(entry.key) {
		case "#+NAME", "#+TYPE":
			continue
		default:
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

func markdownEntriesHaveHeaderProperties(entries []markdownMetadataEntry) bool {
	for _, entry := range entries {
		switch strings.ToUpper(entry.key) {
		case "#+NAME", "#+TYPE", "SCHEDULED", "DEADLINE", "CLOSED":
			continue
		default:
			return true
		}
	}
	return false
}

func markdownEntriesHaveKey(entries []markdownMetadataEntry, key string) bool {
	for _, entry := range entries {
		if strings.EqualFold(entry.key, key) {
			return true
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
		key := strings.ToUpper(entry.key)
		switch key {
		case "#+NAME", "#+TYPE":
			continue
		case "SCHEDULED", "DEADLINE", "CLOSED":
			scheduleParts = append(scheduleParts, key+": "+entry.value)
		default:
			header.SetProperty(key, unescapeMarkdownPropertyValue(entry.value))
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
	rest, wasLiteral := unescapeMarkdownBulletLiteral(rest)

	return &Bullet{
		prefix:   prefix,
		checkbox: checkbox,
		content:  rest,
		literal:  wasLiteral,
	}, true
}

func markdownPipeBeforeCode(line string, codeTicks int) bool {
	for i := 0; i < len(line); i++ {
		if line[i] == '`' {
			run := 1
			for i+run < len(line) && line[i+run] == '`' {
				run++
			}
			if codeTicks == 0 {
				codeTicks = run
			} else if run == codeTicks {
				codeTicks = 0
			}
			i += run - 1
			continue
		}
		if line[i] == '\\' && i+1 < len(line) {
			i++
			continue
		}
		if line[i] == '|' && codeTicks == 0 {
			return true
		}
	}
	return false
}

func hasUnescapedMarkdownPipe(line string) bool {
	return markdownPipeBeforeCode(line, 0)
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
	codeTicks := 0
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] == '`' {
			run := 1
			for i+run < len(trimmed) && trimmed[i+run] == '`' {
				run++
			}
			if codeTicks == 0 {
				codeTicks = run
			} else if run == codeTicks {
				codeTicks = 0
			}
			cell.WriteString(trimmed[i : i+run])
			i += run - 1
			continue
		}
		if trimmed[i] == '\\' && i+1 < len(trimmed) && trimmed[i+1] == '|' {
			cell.WriteByte('|')
			i++
			continue
		}
		if trimmed[i] == '|' && codeTicks == 0 {
			cells = append(cells, strings.TrimSpace(cell.String()))
			cell.Reset()
			continue
		}
		cell.WriteByte(trimmed[i])
	}
	cells = append(cells, strings.TrimSpace(cell.String()))
	return cells
}

func markdownAlignmentsFromDelimiter(cells []string) []string {
	alignments := make([]string, len(cells))
	for i, cell := range cells {
		cell = strings.TrimSpace(cell)
		left := strings.HasPrefix(cell, ":")
		right := strings.HasSuffix(cell, ":")
		switch {
		case left && right:
			alignments[i] = "center"
		case left:
			alignments[i] = "left"
		case right:
			alignments[i] = "right"
		}
	}
	return alignments
}

// markdownSetextLevel reports whether a line is a setext heading
// underline: ===… for level 1, ---… for level 2 (indent <= 3).
func markdownSetextLevel(line string) (int, bool) {
	if markdownIndent(line) > 3 {
		return 0, false
	}
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return 0, false
	}
	allSame := func(ch byte) bool {
		for i := 0; i < len(trimmed); i++ {
			if trimmed[i] != ch {
				return false
			}
		}
		return true
	}
	switch {
	case allSame('='):
		return 1, true
	case allSame('-'):
		return 2, true
	}
	return 0, false
}

// isMarkdownThematicBreak reports whether a trimmed line is a
// Markdown thematic break: 3+ of the same -, * or _ character,
// optionally spaced apart.
func isMarkdownThematicBreak(trimmed string) bool {
	compact := strings.ReplaceAll(strings.ReplaceAll(trimmed, " ", ""), "\t", "")
	if len(compact) < 3 {
		return false
	}
	ch := compact[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	for i := 0; i < len(compact); i++ {
		if compact[i] != ch {
			return false
		}
	}
	return true
}

// normalizeMarkdownRow pads short rows to the header width but
// keeps over-wide rows whole: truncating silently dropped extra
// cells (battle-test refinement). The org parser keeps ragged rows
// whole and both renderers widen for them, so the md front-end
// matches that contract instead of losing data.
func normalizeMarkdownRow(cells []string, columns int) []string {
	if len(cells) < columns {
		cells = append(cells, make([]string, columns-len(cells))...)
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

func newMarkdownTable(rows [][]string, delimiterCells []string) (*table.Table, bool) {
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
	tbl.SetMarkdownAlignments(markdownAlignmentsFromDelimiter(delimiterCells))
	for _, cells := range rows[1:] {
		row := table.NewContentRow(cells)
		tbl.AddRow(tbl.Len(false), &row)
	}
	return tbl, true
}
