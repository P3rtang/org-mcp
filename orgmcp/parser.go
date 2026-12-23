package orgmcp

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/reader"
	"github.com/p3rtang/org-mcp/utils/result"
)

// ParsedItem is one item emitted by a syntax front-end together with its
// already-resolved parent in the shared document tree. A nil Parent attaches
// the item to the document root.
//
// Language front-ends own all grouping and nesting rules (Org header levels
// and body indentation, Markdown heading levels, lists, blockquotes, lazy
// continuations, ...). The shared document builder below only attaches items
// and registers their UIDs/order; it never inspects syntax-specific placement
// metadata.
type ParsedItem struct {
	Item   Render
	Parent Render
	// Line is the 1-based source line where the item begins (0 when unknown).
	Line int
}

// Parser is a syntax front-end (Org, Markdown, ...). Implementations consume
// their own syntax from a shared reader, resolve their own document structure,
// and emit items in document order using the shared Render model.
type Parser interface {
	// Items yields logical items in document order. An error is yielded as
	// the second value and ends iteration.
	Items(r *reader.PeekReader) iter.Seq2[ParsedItem, error]
}

// FileTyper is optionally implemented by parser front-ends so the parsed
// OrgFile carries its source format and can pick the matching renderer.
type FileTyper interface {
	FileType() FileType
}

// FileTypeForPath selects the source format from the file extension.
func FileTypeForPath(path string) FileType {
	if IsMarkdownPath(path) {
		return MarkdownFileType
	}
	return OrgFileType
}

// IsMarkdownPath reports whether path names a Markdown file by extension.
func IsMarkdownPath(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return true
	default:
		return false
	}
}

// IsOrgPath reports whether path names an Org file by extension.
func IsOrgPath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".org")
}

// IsSupportedPath reports whether path has a supported Org/Markdown extension.
func IsSupportedPath(path string) bool {
	return IsOrgPath(path) || IsMarkdownPath(path)
}

// ParserForPath selects the syntax front-end from the file extension.
func ParserForPath(path string) Parser {
	if IsMarkdownPath(path) {
		return NewMarkdownParser()
	}
	return NewOrgParser()
}

// OrgFileFromReaderForPath parses r with the front-end selected by path.
func OrgFileFromReaderForPath(ctx context.Context, path string, r io.Reader) result.Result[*OrgFile] {
	return OrgFileFromParser(ctx, ParserForPath(path), r)
}

// rebuildIndex builds the UID index from the final item tree. Building it
// after parsing completes means metadata comments that assign an ID after
// earlier children were yielded (for example a standalone ID comment in
// Markdown) are reflected in every item's final UID. It also rejects duplicate
// UIDs across the whole file instead of silently dropping or shadowing items.
func (of *OrgFile) rebuildIndex() error {
	of.items = map[Uid]Render{NewUid(0): of}

	var walk func(parent Render) error
	walk = func(parent Render) error {
		if header, ok := parent.(*Header); ok {
			header.childrenUids = make(map[Uid]bool, len(header.children))
		}
		for _, child := range parent.Children() {
			uid := child.Uid()
			if existing, exists := of.items[uid]; exists {
				return fmt.Errorf(DUPLICATE_FILE_UID, of, uid.String(), existing)
			}
			of.items[uid] = child
			if header, ok := parent.(*Header); ok {
				header.childrenUids[uid] = true
			}
			if err := walk(child); err != nil {
				return err
			}
		}
		return nil
	}

	return walk(of)
}

// OrgFileFromParser assembles an OrgFile from items emitted by the given
// syntax front-end. It handles only shared document scaffolding (attaching
// items to their resolved parents, UIDs, location table and ordering), so
// supporting another input language requires a new Parser implementation
// rather than changes here.
func OrgFileFromParser(ctx context.Context, parser Parser, r io.Reader) result.Result[*OrgFile] {
	startTime := time.Now()

	// The OrgFile is built and returned as a single pointer instance:
	// items' parent chains reference this root, so returning a copy
	// would let later mutations (SetName, AddChildren) diverge from
	// the root the items actually point to.
	fileType := OrgFileType
	if typed, ok := parser.(FileTyper); ok {
		fileType = typed.FileType()
	}

	org_file := &OrgFile{
		fileType: fileType,
		lines:    map[Render]int{},
	}

	peek_reader := reader.NewPeekReader(bufio.NewReader(r))

	for parsed, err := range parser.Items(peek_reader) {
		if err != nil {
			return result.Err[*OrgFile](err)
		}

		item := parsed.Item
		if item == nil {
			continue
		}
		if parsed.Line > 0 {
			org_file.lines[item] = parsed.Line
		}

		parent := parsed.Parent
		if parent == nil {
			parent = org_file
		}

		if err := parent.AddChildren(item); err != nil {
			return result.Err[*OrgFile](err)
		}
	}

	if err := org_file.rebuildIndex(); err != nil {
		return result.Err[*OrgFile](err)
	}

	org_file.BuildLocationTable()

	peek_reader.Discard()

	elapsed := time.Since(startTime)

	if logger, ok := ctx.Value("logger").(*slog.Logger); ok {
		logger.Info(fmt.Sprintf("Finished parsing org file with %d items in %d.%dms", len(org_file.items), elapsed.Milliseconds(), elapsed.Microseconds()))
	}

	ordered := slices.Collect(maps.Values(org_file.items))

	slices.SortFunc(ordered, func(i Render, j Render) int {
		return org_file.locationMap[i.Uid()] - org_file.locationMap[j.Uid()]
	})

	return result.Ok(org_file)
}
