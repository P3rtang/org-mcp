package codeblock

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/p3rtang/org-mcp/utils/itertools"
	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/reader"
	"github.com/p3rtang/org-mcp/utils/slice"
)

const (
	CODE_BLOCK_BEGIN = "#+BEGIN_SRC"
	CODE_BLOCK_END   = "#+END_SRC"
	UNEXPECTED_END   = "Unexpected end of tokens while parsing a `%s`"
	INVALID_PREFIX   = "The prefix `%s` is not valid for a `%s`"
)

type CodeBlockBegin struct {
	indent int
	lang   string
	// TODO: add <switches>
	// TODO: add <header arguments>
}

func parseBeginSrc(r *reader.PeekReader) (*CodeBlockBegin, error) {
	bytes, err := r.ReadBytes('\n')
	line := strings.TrimSpace(string(bytes))

	indent := len(strings.TrimRight(string(bytes), "\n")) - len(line)

	// An unterminated final line arrives with io.EOF alongside its
	// bytes; only a read with no bytes is a genuine unexpected end.
	if err != nil && len(bytes) == 0 {
		return nil, fmt.Errorf(UNEXPECTED_END, "CodeBlock")
	}

	line = strings.TrimSpace(string(line))

	parts := slice.Extend(
		slices.Collect(
			itertools.Filter(
				strings.SplitSeq(line, " "),
				func(str string) bool { return str != "" },
			),
		),
		4,
	)

	if CODE_BLOCK_BEGIN != strings.ToUpper(parts[0]) {
		// A truncated begin line at EOF is an unexpected end, not
		// an invalid prefix (the line never finished arriving).
		if err != nil {
			return nil, fmt.Errorf(UNEXPECTED_END, "CodeBlock")
		}
		return nil, fmt.Errorf(INVALID_PREFIX, parts[0], "CodeBlock")
	}

	return &CodeBlockBegin{indent: indent, lang: parts[1]}, nil
}

func NewCodeBlockFromReader(r *reader.PeekReader) (cb CodeBlock, err error) {
	var begin *CodeBlockBegin
	begin, err = parseBeginSrc(r)

	if err != nil {
		return
	}

	indent_prefix := strings.Repeat(" ", begin.indent)

	builder := strings.Builder{}

	var line []byte
	for line, err = r.ReadBytes('\n'); ; line, err = r.ReadBytes('\n') {
		if strings.ToUpper(strings.TrimSpace(string(line))) == CODE_BLOCK_END {
			var lang option.Option[string]
			if begin.lang == "" {
				lang = option.None[string]()
			} else {
				lang = option.Some(begin.lang)
			}

			return NewCodeBlock(builder.String(), option.None[string](), lang), nil
		}

		if err == io.EOF {
			// Unterminated block at EOF: org-mode tolerates a
			// missing #+END_SRC (the block runs to end of input and
			// does nothing special). Preserve the collected content
			// as the block instead of silently dropping it — the
			// round-2 battle test found accepted inserts losing
			// unterminated blocks entirely. The final line arrives
			// with the EOF, so flush it first.
			if len(line) > 0 {
				builder.Write([]byte(strings.TrimPrefix(string(line), indent_prefix)))
			}
			var lang option.Option[string]
			if begin.lang == "" {
				lang = option.None[string]()
			} else {
				lang = option.Some(begin.lang)
			}
			return NewCodeBlock(builder.String(), option.None[string](), lang), nil
		}

		builder.Write([]byte(strings.TrimPrefix(string(line), indent_prefix)))
	}
}
