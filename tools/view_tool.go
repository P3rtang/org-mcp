package tools

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/itertools"
	"github.com/p3rtang/org-mcp/utils/option"
)

type ViewItem struct {
	Uid     string                      `json:"uid,omitempty" jsonschema:"description=Item UID to view; omit to consider all items."`
	Status  option.Option[RenderStatus] `json:"status,omitempty" jsonschema:"description=Status filter (case-insensitive); e.g. TODO or DONE; bullets match CHECKED/UNCHECKED."`
	Content string                      `json:"content,omitempty" jsonschema:"description=Case-sensitive regex on the header preview only (metadata/children/bullet text not searched); prefix (?i) for insensitive."`
	Tags    []string                    `json:"tags,omitempty" jsonschema:"description=All must be present on the item (inherited tags count)."`
	Depth   option.Option[int]          `json:"depth,omitempty" jsonschema:"description=Child levels to include; default 1 (children included even if unmatched). 0 = matches only."`
	Date    option.Option[DateFilter]   `json:"date,omitempty" jsonschema:"description=Date filter on SCHEDULED/DEADLINE/CLOSED properties only."`
}

type ViewInput struct {
	Items   []ViewItem         `json:"items" jsonschema:"description=List of items to view based on their UIDs and filters.,required=true"`
	Limit   option.Option[int] `json:"limit,omitempty" jsonschema:"description=Max rows (default 100; 0 = unlimited; truncation warns with total+offset)."`
	Offset  int                `json:"offset,omitempty" jsonschema:"description=Rows to skip before results (paging with limit; default 0)."`
	Columns ColumnList         `json:"columns,omitempty"`
	Path    string             `json:"path,omitempty" jsonschema:"description=Org/Markdown file, or directory (recursive *.org, *.md, *.markdown); default ./.tasks.org."`
	Paths   []string           `json:"paths,omitempty" jsonschema:"description=Files/directories to search across (wins over path); adds FILE column."`
}

type ColumnList []*orgmcp.Column

func (cl ColumnList) GetSchema() map[string]any {
	return map[string]any{
		"description": "Columns to include; defaults to [UID, PREVIEW]. Names: TYPE, UID, PREVIEW, CONTENT, STATUS, PROGRESS, PARENT, CHILDREN_COUNT, TAGS, LEVEL, PATH, FILE, PROJECT, SCHEDULED, DEADLINE, CLOSED, SCORE, LANGUAGE. Meanings: see the server instructions' Columns section.",
		"type":        "array",
		"items": map[string]any{
			"type": "string",
		},
	}
}

type DateFilter struct {
	Match      string                `json:"match,omitempty" jsonschema:"description=The type of date match to perform.,enum=SCHEDULED;DEADLINE;CLOSED,required=true"`
	ShowClosed bool                  `json:"show_closed,omitempty" jsonschema:"description=Include closed items in date matching."`
	Date       option.Option[string] `json:"date,omitempty" jsonschema:"description=Reference date YYYY-MM-DD (default today)."`
	Range      option.Option[int]    `json:"range,omitempty" jsonschema:"description=Days from the reference date: positive = [date..date+range]; negative = [date+range..date]; both ends inclusive; 0 = the day itself. Omit range for overdue items (up to the reference date)."`
}

// filterOrgItems applies the view filters to one loaded file. The
// matching items are deduplicated and put in document order by
// orgmcp.OrderedRows, the shared output ordering for tools.
func filterOrgItems(orgFile *orgmcp.OrgFile, items []ViewItem) ([]orgmcp.Row, error) {
	results := map[Uid]Render{}

	for _, item := range items {
		depth := item.Depth.UnwrapOr(1)

		for _, render := range orgFile.ChildrenRec(-1) {
			if item.Uid != "" && render.Uid().String() != item.Uid {
				continue
			}

			if status, ok := item.Status.Split(); ok && !strings.EqualFold(strings.TrimSpace(render.Status().String()), strings.TrimSpace(status.String())) {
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

			if dateFilter, ok := item.Date.Split(); ok {
				match, err := FilterDate(render, dateFilter)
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
	Name:        "query_items",
	Description: "Query org items by filters and return CSV. items: array of filters (OR between them): uid, status (case-insensitive; also bullet CHECKED/UNCHECKED), content (case-SENSITIVE regex on header preview only — use (?i) for insensitive; bullet text is not searched), tags (all required; inherited tags match), date {match: SCHEDULED|DEADLINE|CLOSED, range days (negative=past), show_closed, date}. depth defaults to 1: direct children are included EVEN IF they don't match the filters — set depth:0 for strictly-matching rows only. path (default ./.tasks.org) or paths (wins): file or directory (recursive *.org, *.md, *.markdown); relative paths resolve against the server workspace. results get a leading FILE column (UIDs are only unique per file — pass FILE as path to manage_* tools). limit defaults to 100 (0 = unlimited; truncation warns with total + offset to continue), offset pages. columns defaults to [UID, PREVIEW]; names/meanings in server instructions.",
	Callback: func(ctx context.Context, input ViewInput, options mcp.FuncOptions) (resp []any, err error) {
		if len(input.Items) == 0 {
			return nil, fmt.Errorf("items must contain at least one filter (e.g. a uid, status, tag or content pattern); an empty items list matches nothing and is almost certainly a mistake")
		}
		for _, it := range input.Items {
			if depth, ok := it.Depth.Split(); ok && depth < 0 {
				return nil, fmt.Errorf(DEPTH_NEGATIVE, depth)
			}
		}
		if limit, ok := input.Limit.Split(); ok && limit < 0 {
			return nil, fmt.Errorf(LIMIT_NEGATIVE, limit)
		}
		if input.Offset < 0 {
			return nil, fmt.Errorf(OFFSET_NEGATIVE, input.Offset)
		}
		limit := input.Limit.UnwrapOr(100) // explicit 0 means no limit

		var rows []orgmcp.Row
		files, warnings, err := eachOrgFile(ctx, searchEntries(input.Paths, input.Path, options), func(orgFile *orgmcp.OrgFile, file string) error {
			matched, err := filterOrgItems(orgFile, input.Items)
			if err != nil {
				return err
			}
			rows = append(rows, matched...)

			if orgFile.FileType() == orgmcp.MarkdownFileType {
				return nil
			}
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

func FilterDate(r Render, dateFilter DateFilter) (match bool, err error) {

	// Validate the keyword up front so a bogus/missing match is a
	// hard error instead of silently matching nothing.
	scheduleStatus, err := orgmcp.NewScheduleStatus(dateFilter.Match)
	if err != nil {
		return false, err
	}

	var header *orgmcp.Header
	var ok bool

	if header, ok = r.(*orgmcp.Header); !ok {
		return false, nil
	}

	var schedule *orgmcp.Schedule
	if schedule, ok = header.Schedule().Split(); !ok {
		return false, nil
	}

	var filterDate = time.Now()
	if dateStr, ok := dateFilter.Date.Split(); ok {
		var parsed time.Time
		if parsed, err = time.Parse("2006-01-02", dateStr); err != nil {
			return false, err
		}

		filterDate = parsed
	}

	// Inclusive window on both ends. Range omitted = overdue:
	// everything up to and including the reference date. Explicit
	// range: positive = [date, date+range], negative =
	// [date+range, date], 0 = exactly that day. (Previously the
	// start boundary was excluded, so exact-day queries and
	// start-of-window items could never match.)
	startDate := time.Time{}
	endDate := filterDate
	if days, ok := dateFilter.Range.Split(); ok {
		startDate = filterDate
		endDate = filterDate
		if days < 0 {
			startDate = filterDate.AddDate(0, 0, days)
		} else {
			endDate = filterDate.AddDate(0, 0, days)
		}
	}

	date := schedule.Values[scheduleStatus]

	if !dateFilter.ShowClosed && slices.Contains(itertools.Collect(maps.Keys(schedule.Values)), orgmcp.Closed) {
		return false, nil
	}

	if date.T.IsZero() || date.T.Before(startDate) || date.T.After(endDate) {
		return false, nil
	}

	return true, nil
}
