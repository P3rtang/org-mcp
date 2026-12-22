package tools

import (
	"context"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/itertools"
)

type ViewItem struct {
	Uid     string        `json:"uid,omitempty" jsonschema:"description=UID of the header to view. If not provided, all headers are considered."`
	Status  *RenderStatus `json:"status,omitempty" jsonschema:"description=Filter headers by status (e.g. TODO ; DONE). Case insensitive. As well as bullets by their checkbox status (e.g. CHECKED ; UNCHECKED)."`
	Content string        `json:"content,omitempty" jsonschema:"description=Filter headers with a case-sensitive regex match on content (prefix with (?i) for case-insensitive). It will only consider the preview of the header content and not any metadata; children; status or other information."`
	Tags    []string      `json:"tags,omitempty" jsonschema:"description=Filter headers by tags. Only headers containing all specified tags will be returned."`
	Depth   *int          `json:"depth,omitempty" jsonschema:"description=How many levels of children to include under each matching item. Default is 1 (direct children included EVEN IF they do not match the filters). Set 0 to return only matching items."`
	Date    *DateFilter   `json:"date,omitempty" jsonschema:"description=Filter headers by date criteria. Any text containing dates is not yet supported."`
}

type ViewInput struct {
	Items   []ViewItem `json:"items" jsonschema:"description=List of items to view based on their UIDs and filters.,required=true"`
	Limit   *int       `json:"limit,omitempty" jsonschema:"description=Maximum number of rows to return. Defaults to 100 when omitted; set to 0 for no limit. When rows are cut, a warning names the total and the offset to continue from."`
	Offset  int        `json:"offset,omitempty" jsonschema:"description=Number of matching rows to skip before returning results (with limit, for paging). Defaults to 0."`
	Columns ColumnList `json:"columns,omitempty"`
	Path    string     `json:"path,omitempty" jsonschema:"description=An optional org file or directory path; a directory is searched recursively for *.org files. Will default to ./.tasks.org"`
	Paths   []string   `json:"paths,omitempty" jsonschema:"description=Optional list of org file and/or directory paths to search across (directories recursively, *.org only). Takes precedence over path. Results carry a FILE column so rows from different files stay unambiguous."`
}

type ColumnList []*orgmcp.Column

func (cl ColumnList) GetSchema() map[string]any {
	return map[string]any{
		"description": `
## Description
List of columns to include in the output. If not specified defaults to [UID ; PREVIEW].

## Available columns
  - TYPE: The type of the item: header, bullet, text, table, codeblock, or file (the OrgFile root).
  - UID: The unique identifier of the item.
  - PREVIEW: A short preview of the item's content (first 100 characters).
  - CONTENT: The full content of the item, including all text and metadata.
  - STATUS: The status of the item (e.g. TODO, DONE, CHECKED, UNCHECKED).
  - PROGRESS: X/Y progress, computed ONLY for headers whose title carries an [x/y] progress cookie. The cookie numbers are not echoed; the value is recomputed from child items (sub-headers by DONE status, bullets by checkbox). Empty for everything else, including headers without a cookie regardless of their children.
  - PARENT: The UID of the parent item, if any.
  - CHILDREN_COUNT: The number of direct children this item has.
  - LEVEL: The level of the item in the hierarchy (1 for top-level headers, 2 for their children, etc.)
  - PATH: The hierarchical UID path of the item within its file (e.g. /parent/child).
  - FILE: The org file the item came from. Auto-added as the first column when searching multiple files.
  - SCHEDULED: The scheduled date of the item, if any.
  - DEADLINE: The deadline date of the item, if any.
  - CLOSED: The closed date of the item, if any.
`,
		"type": "array",
		"items": map[string]any{
			"type": "string",
		},
	}
}

type DateFilter struct {
	Match      string  `json:"match,omitempty" jsonschema:"description=The type of date match to perform.,enum=SCHEDULED;DEADLINE;CLOSED,required=true"`
	ShowClosed bool    `json:"show_closed,omitempty" jsonschema:"description=Whether to include closed dates in the filter. Handy when using DEADLINE or SCHEDULED match types to show overdue and current tasks."`
	Date       *string `json:"date,omitempty" jsonschema:"description=The date to match against in YYYY-MM-DD format. Will default to today."`
	Range      *int    `json:"range,omitempty" jsonschema:"description=The range in days to consider. For example you could request all deadlines this week by setting date to today and range to 7. Range can be negative and can be used in combination with the ommited date to get the week ahead or behind. For example, setting range to -7 will get all deadlines in the past week. When a negative range is used, the date will be considered the end date of the range and not included but up to."`
}

// filterOrgItems applies the view filters to one loaded file. The
// matching items are deduplicated and put in document order by
// orgmcp.OrderedRows, the shared output ordering for tools.
func filterOrgItems(orgFile *orgmcp.OrgFile, items []ViewItem) ([]orgmcp.Row, error) {
	results := map[Uid]Render{}

	for _, item := range items {
		depth := 1
		if item.Depth != nil {
			depth = *item.Depth
		}

		for _, render := range orgFile.ChildrenRec(-1) {
			if item.Uid != "" && render.Uid().String() != item.Uid {
				continue
			}

			if item.Status != nil && !strings.EqualFold(strings.TrimSpace(render.Status().String()), strings.TrimSpace(item.Status.String())) {
				continue
			}

			if item.Content != "" {
				reg, err := regexp.Compile(item.Content)
				if err != nil {
					return nil, err
				}

				preview := render.Preview(-1)
				if !reg.MatchString(preview) {
					continue
				}
			}

			if item.Date != nil {
				match, err := FilterDate(render, item.Date)
				if err != nil {
					return nil, err
				}

				if !match {
					continue
				}
			}

			if len(item.Tags) > 0 {
				foundAll := true
				for _, tag := range item.Tags {
					if !slices.Contains(render.TagList(), tag) {
						foundAll = false
						break
					}
				}

				if !foundAll {
					continue
				}
			}

			results[render.Uid()] = render
			for _, child := range render.ChildrenRec(depth) {
				results[child.Uid()] = child
			}
		}
	}

	return orgmcp.OrderedRows(orgFile, slices.Collect(maps.Values(results))), nil
}

var ViewTool = mcp.GenericTool[ViewInput]{
	Name: "query_items",
	Description: `
# query_items
  View and filter Org items.

## Arguments
  - items: Array of filters (OR logic between items).
    - uid: string (optional)
    - status: "TODO" | "DONE" | "CHECKED" | ...
    - content: string (regex match)
    - tags: Array<string> (all tags must be present)
    - date:
      - match: "SCHEDULED" | "DEADLINE" | "CLOSED"
      - range: number (days, negative for past)
      - show_closed: boolean
    - depth: number (optional, defaults to 1), determines how many levels of children to include in the CSV. NOTE: children are included even when they do NOT match the filters above; set depth: 0 to return only the matching items themselves.
  - path: string (defaults to ./.tasks.org), unless you encounter errors about file not found or otherwise specified leave this empty. May be a file or a directory; a directory is searched recursively for *.org files.
  - paths: Array<string> (optional) — search across multiple files and/or directories at once. Takes precedence over path. Multi-file results get a leading FILE column (the source org file per row), because UIDs are only unique within one file; pass that file as path to the manage_* tools to act on a row.
  - columns: Array of column names to include in the output CSV. Defaults to [UID ; PREVIEW]. See the columns section below for available columns.
  - limit: number (optional, defaults to 100) - maximum rows to return. 0 means no limit. When cut, a warning reports the total and the offset to continue from.
  - offset: number (optional, defaults to 0) - rows to skip before returning results, for paging with limit.

## Summary
  Returns a CSV of matching items. See the columns section in the common instructions for what columns you can specify.
`,
	Callback: func(ctx context.Context, input ViewInput, options mcp.FuncOptions) (resp []any, err error) {
		if len(input.Items) == 0 {
			return nil, fmt.Errorf("items must contain at least one filter (e.g. a uid, status, tag or content pattern); an empty items list matches nothing and is almost certainly a mistake")
		}
		if input.Limit != nil && *input.Limit < 0 {
			return nil, fmt.Errorf("limit must not be negative (got %d); omit it for the default of 100, or set 0 for no limit", *input.Limit)
		}
		if input.Offset < 0 {
			return nil, fmt.Errorf("offset must not be negative (got %d)", input.Offset)
		}
		limit := 100
		if input.Limit != nil {
			limit = *input.Limit // 0 means no limit
		}

		var rows []orgmcp.Row
		files, warnings, err := eachOrgFile(ctx, searchEntries(input.Paths, input.Path, options.DefaultPath), func(orgFile *orgmcp.OrgFile, file string) error {
			matched, err := filterOrgItems(orgFile, input.Items)
			if err != nil {
				return err
			}
			rows = append(rows, matched...)

			_, err = mcp.WriteOrgFileToDisk(ctx, orgFile, file)
			return err
		})
		if err != nil {
			return nil, err
		}

		// Pagination over the globally ordered rows (per-file document
		// order, files in input order): stable across calls with the
		// same inputs, so offset paging neither repeats nor skips.
		total := len(rows)
		if input.Offset > 0 {
			if input.Offset >= total {
				rows = nil
			} else {
				rows = rows[input.Offset:]
			}
		}
		truncated := limit > 0 && len(rows) > limit
		if truncated {
			rows = rows[:limit]
		}

		cols := input.Columns
		if len(cols) == 0 {
			cols = []*orgmcp.Column{&orgmcp.ColUidValue, &orgmcp.ColPreviewValue}
		}
		if len(files) > 1 {
			cols = ensureColumn(cols, &orgmcp.ColFileValue, true)
		}

		resp = append(resp, orgmcp.PrintCsv(rows, cols))
		for _, warning := range warnings {
			resp = append(resp, warning)
		}
		if truncated {
			resp = append(resp, fmt.Sprintf("Warning: showing rows %d-%d of %d total (limit %d); pass offset=%d to continue.", input.Offset+1, input.Offset+len(rows), total, limit, input.Offset+len(rows)))
		} else if input.Offset > 0 && input.Offset >= total && total > 0 {
			resp = append(resp, fmt.Sprintf("Warning: offset %d is beyond the %d matching rows.", input.Offset, total))
		}

		return resp, nil
	},
}

func FilterDate(r Render, dateFilter *DateFilter) (match bool, err error) {
	if dateFilter == nil {
		return true, err
	}

	var header *orgmcp.Header
	var ok bool

	if header, ok = r.(*orgmcp.Header); !ok {
		return
	}

	var schedule *orgmcp.Schedule
	if schedule, ok = header.Schedule().Split(); !ok {
		return
	}

	var filterDate = time.Now()
	if dateFilter.Date != nil {
		var parsed time.Time
		if parsed, err = time.Parse("2006-01-02", *dateFilter.Date); err != nil {
			return
		}

		filterDate = parsed
	}

	var startDate, endDate time.Time
	if dateFilter.Range != nil {
		if *dateFilter.Range < 0 {
			startDate = filterDate.AddDate(0, 0, *dateFilter.Range)
			endDate = filterDate
		} else {
			startDate = filterDate
			endDate = filterDate.AddDate(0, 0, *dateFilter.Range)
		}
	} else {
		startDate = filterDate
	}

	scheduleStatus, err := orgmcp.NewScheduleStatus(dateFilter.Match)
	if err != nil {
		return
	}
	date := schedule.Values[scheduleStatus]

	fmt.Fprintf(os.Stderr, "Filtering date %v between %v and %v\n", date.T, startDate, endDate)

	if !dateFilter.ShowClosed && slices.Contains(itertools.Collect(maps.Keys(schedule.Values)), orgmcp.Closed) {
		return
	}

	if endDate.IsZero() && date.T.Before(startDate) {
		return true, nil
	}

	if date.T.Equal(startDate) || date.T.Before(startDate) || date.T.After(endDate) {
		return false, nil
	}

	return true, nil
}
