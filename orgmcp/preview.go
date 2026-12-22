package orgmcp

import "unicode/utf8"

// truncatePreview returns at most length bytes of content without cutting a
// UTF-8 rune in half.
func truncatePreview(content string, length int) string {
	if length < 0 || len(content) <= length {
		return content
	}
	cut := length
	for cut > 0 && !utf8.RuneStart(content[cut]) {
		cut--
	}
	return content[:cut]
}
