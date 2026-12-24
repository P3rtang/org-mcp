package tools

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
)

// searchEntries picks the entries a search tool should look at: the
// explicit paths list wins over the single path, which wins over the
// configured default file. Relative entries resolve against the client
// workspace when one is known.
func searchEntries(paths []string, path string, options mcp.FuncOptions) []string {
	var raw []string
	switch {
	case len(paths) > 0:
		raw = slices.Clone(paths)
	case path != "":
		raw = []string{path}
	default:
		raw = []string{options.DefaultPath}
	}
	entries := make([]string, len(raw))
	for i, entry := range raw {
		if entry == "" || options.Workspace == "" || filepath.IsAbs(entry) {
			entries[i] = entry
			continue
		}
		entries[i] = filepath.Join(options.Workspace, entry)
	}
	return entries
}

func isSupportedOrgPath(path string) bool {
	return orgmcp.IsSupportedPath(path)
}

// resolveOrgFiles expands search entries into concrete Org/Markdown files.
// An entry may be a file (any extension, searched as given) or a
// directory, which is walked recursively for *.org, *.md and *.markdown
// files; hidden directories and node_modules are skipped. Results keep the
// path as given (walked paths join onto the given directory entry) so FILE
// values read as the caller specified them, while deduplication keys on the
// absolute path. Order is first-seen (directories walk in lexical order).
// Entries that cannot be used are reported in skipped as "entry: reason" so
// callers can warn per entry instead of failing the whole multi-file search.
func resolveOrgFiles(entries []string) (files []string, skipped []string) {
	seen := map[string]bool{}
	add := func(display string) {
		abs, err := filepath.Abs(display)
		if err != nil {
			abs = display
		}
		if !seen[abs] {
			seen[abs] = true
			files = append(files, display)
		}
	}

	for _, entry := range entries {
		info, err := os.Stat(entry)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("%s: %v", entry, err))
			continue
		}

		if !info.IsDir() {
			if !isSupportedOrgPath(entry) {
				skipped = append(skipped, fmt.Sprintf("%s: unsupported file extension (expected .org, .md, or .markdown)", entry))
				continue
			}
			add(entry)
			continue
		}

		walkErr := filepath.WalkDir(entry, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if p == entry {
					return err
				}
				return fs.SkipDir
			}
			if d.IsDir() {
				name := d.Name()
				if p != entry && (strings.HasPrefix(name, ".") || name == "node_modules") {
					return fs.SkipDir
				}
				return nil
			}
			if isSupportedOrgPath(p) {
				add(p)
			}
			return nil
		})
		if walkErr != nil {
			skipped = append(skipped, fmt.Sprintf("%s: %v", entry, walkErr))
		}
	}

	return files, skipped
}

// eachOrgFile resolves entries to org files, loads each one, and calls
// fn with it — the common delegation point that makes callers agnostic
// to whether the input was a single path, a paths list, or directories.
// Failure policy lives here only: with a sole resolved file (and no
// skipped entries) load and fn errors are hard errors; in multi-file
// searches a failing file is skipped with a named warning, and if every
// file fails the joined warnings come back as an error. It returns the
// resolved files (for column decisions and per-file follow-ups) and the
// warnings collected along the way.
func eachOrgFile(ctx context.Context, entries []string, fn func(of *orgmcp.OrgFile, file string) error) (files []string, warnings []string, err error) {
	files, skipped := resolveOrgFiles(entries)
	for _, skippedEntry := range skipped {
		warnings = append(warnings, fmt.Sprintf("Warning: skipped %s", skippedEntry))
	}
	if len(files) == 0 {
		return files, warnings, fmt.Errorf("no org or markdown files found (skipped: %s)", strings.Join(skipped, "; "))
	}

	single := len(files) == 1 && len(skipped) == 0
	failures := 0
	for _, file := range files {
		of, loadErr := mcp.LoadOrgFile(ctx, file)
		if loadErr == nil {
			loadErr = fn(of, file)
		}
		if loadErr != nil {
			if single {
				return files, warnings, loadErr
			}
			warnings = append(warnings, fmt.Sprintf("Warning: skipped %s: %v", file, loadErr))
			failures++
		}
	}
	if failures == len(files) {
		// Warnings already carry their "Warning: " prefix for
		// return-as-content use; strip it inside error text so
		// messages don't read "Warning: Warning: skipped ...".
		msgs := make([]string, len(warnings))
		for i, w := range warnings {
			msgs[i] = strings.TrimPrefix(w, "Warning: ")
		}
		return files, warnings, fmt.Errorf("no org or markdown files could be processed: %s", strings.Join(msgs, "; "))
	}

	return files, warnings, nil
}

// insertColumnAfter returns cols with col inserted directly after
// the after column, or unchanged (a clone) when col is already
// present. When after is absent, col is prepended.
func insertColumnAfter(cols []*orgmcp.Column, after orgmcp.Column, col *orgmcp.Column) []*orgmcp.Column {
	for _, c := range cols {
		if *c == *col {
			return slices.Clone(cols)
		}
	}
	for i, c := range cols {
		if *c == after {
			return slices.Insert(slices.Clone(cols), i+1, col)
		}
	}
	return append([]*orgmcp.Column{col}, slices.Clone(cols)...)
}

// ensureColumn returns cols with col present: prepended or appended,
// or unchanged (a clone) when already there.
func ensureColumn(cols []*orgmcp.Column, col *orgmcp.Column, prepend bool) []*orgmcp.Column {
	for _, c := range cols {
		if *c == *col {
			return slices.Clone(cols)
		}
	}
	if prepend {
		return append([]*orgmcp.Column{col}, slices.Clone(cols)...)
	}
	return append(slices.Clone(cols), col)
}
