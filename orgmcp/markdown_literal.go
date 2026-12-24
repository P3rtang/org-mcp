package orgmcp

import (
	"strings"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

func isMarkdownSpace(c byte) bool {
	return c == ' ' || c == '\t'
}

func isMarkdownPunctuation(c byte) bool {
	return strings.ContainsRune("#>-+*`~|<![]():.", rune(c))
}

func escapeMarkdownLiteralLine(line string) string {
	if line == "" {
		return line
	}
	digits := 0
	for digits < len(line) && line[digits] >= '0' && line[digits] <= '9' {
		digits++
	}
	if digits > 0 && digits < len(line) && (line[digits] == '.' || line[digits] == ')') &&
		(digits+1 == len(line) || isMarkdownSpace(line[digits+1])) {
		return line[:digits] + `\` + line[digits:]
	}
	prefix := ""
	body := line
	if strings.HasPrefix(line, "<!--") {
		prefix = `\`
	} else if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
		prefix = `\`
	} else if strings.HasPrefix(line, "|") {
		var out strings.Builder
		for i := 0; i < len(line); i++ {
			if line[i] == '|' && (i == 0 || line[i-1] != '\\') {
				out.WriteByte('\\')
			}
			out.WriteByte(line[i])
		}
		return out.String()
	}
	if prefix != "" {
		return prefix + body
	}
	if strings.ContainsRune("#>-+*", rune(line[0])) {
		return `\` + line
	}
	return line
}

func unescapeMarkdownLiteralLine(line string) (string, bool) {
	changed := false
	if strings.HasPrefix(line, `\|`) {
		line = strings.ReplaceAll(line, `\|`, "|")
		changed = true
	}
	if strings.HasPrefix(line, `\`) && len(line) > 1 && isMarkdownPunctuation(line[1]) {
		line = line[1:]
		changed = true
	}
	digits := 0
	for digits < len(line) && line[digits] >= '0' && line[digits] <= '9' {
		digits++
	}
	if digits > 0 && digits+1 < len(line) && line[digits] == '\\' &&
		(line[digits+1] == '.' || line[digits+1] == ')') {
		line = line[:digits] + line[digits+1:]
		changed = true
	}
	return line, changed
}

func escapeMarkdownLiteralBlock(content string) string {
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		lines[i] = escapeMarkdownLiteralLine(line)
	}
	return strings.Join(lines, "\n")
}

func escapeMarkdownBulletLiteral(content string) string {
	if len(content) >= 3 && content[0] == '[' && content[2] == ']' &&
		(len(content) == 3 || isMarkdownSpace(content[3])) {
		switch content[1] {
		case ' ', 'x', 'X', '-', 'o', 'O':
			return `\` + content
		}
	}
	return content
}

func unescapeMarkdownBulletLiteral(content string) (string, bool) {
	if strings.HasPrefix(content, `\[`) && len(content) >= 4 {
		return content[1:], true
	}
	return content, false
}

func markdownHeaderTokenIsMetadata(token string) bool {
	if _, ok := ProgressFromString(token).Split(); ok {
		return true
	}
	return TagListFromString(token).IsSome()
}

func escapeMarkdownHeaderLiteral(content string, allowStatus bool) string {
	var out strings.Builder
	tokenIndex := 0
	for i := 0; i < len(content); {
		start := i
		for i < len(content) && !isMarkdownSpace(content[i]) {
			i++
		}
		wsStart := i
		for i < len(content) && isMarkdownSpace(content[i]) {
			i++
		}
		if start == wsStart {
			break
		}
		token := content[start:wsStart]
		escape := markdownHeaderTokenIsMetadata(token)
		if allowStatus && tokenIndex == 0 && StatusFromString(token) != None {
			escape = true
		}
		if escape && !strings.HasPrefix(token, `\`) {
			out.WriteByte('\\')
		}
		out.WriteString(token)
		out.WriteString(content[wsStart:i])
		tokenIndex++
	}
	return out.String()
}

func unescapeMarkdownHeaderLiteral(content string) (string, bool) {
	var out strings.Builder
	changed := false
	tokenIndex := 0
	for i := 0; i < len(content); {
		start := i
		for i < len(content) && !isMarkdownSpace(content[i]) {
			i++
		}
		wsStart := i
		for i < len(content) && isMarkdownSpace(content[i]) {
			i++
		}
		token := content[start:wsStart]
		if strings.HasPrefix(token, `\`) && len(token) > 1 {
			rest := token[1:]
			if (tokenIndex == 0 && StatusFromString(rest) != None) || markdownHeaderTokenIsMetadata(rest) {
				out.WriteString(rest)
				out.WriteString(content[wsStart:i])
				changed = true
				tokenIndex++
				continue
			}
		}
		out.WriteString(token)
		out.WriteString(content[wsStart:i])
		if start != wsStart {
			tokenIndex++
		}
	}
	return out.String(), changed
}
