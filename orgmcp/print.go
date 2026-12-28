package orgmcp

import (
	"fmt"
	"slices"
	"strings"

	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/slice"
)

type Column string

const (
	ColType          Column = "TYPE"
	ColUid           Column = "UID"
	ColPreview       Column = "PREVIEW"
	ColContent       Column = "CONTENT"
	ColStatus        Column = "STATUS"
	ColProgress      Column = "PROGRESS"
	ColParent        Column = "PARENT"
	ColChildrenCount Column = "CHILDREN_COUNT"
	ColTags          Column = "TAGS"
	ColLevel         Column = "LEVEL"
	ColPath          Column = "PATH"
	// FILE is the source org file of the item, populated only for items
	// wrapped in Located (multi-file search results); empty otherwise.
	// PATH above is the hierarchical UID path within one file, so FILE is
	// what disambiguates identical UIDs coming from different files.
	ColFile Column = "FILE"
	// PROJECT is the basename of the working directory of the server
	// process that registered the item's file in the central index
	// (e.g. "org-mcp" for files touched from that repo). Populated by
	// search_memory from the index; empty in ordinary query results.
	ColProject   Column = "PROJECT"
	ColScheduled Column = "SCHEDULED"
	ColDeadline  Column = "DEADLINE"
	ColClosed    Column = "CLOSED"
	// SCORE is only populated for scored renders (e.g. vector_search results);
	// it is empty for ordinary renders.
	ColScore Column = "SCORE"
	// used only for code blocks
	ColLanguage Column = "LANGUAGE"
)

var (
	ColTypeValue          = ColType
	ColUidValue           = ColUid
	ColPreviewValue       = ColPreview
	ColContentValue       = ColContent
	ColStatusValue        = ColStatus
	ColProgressValue      = ColProgress
	ColParentValue        = ColParent
	ColChildrenCountValue = ColChildrenCount
	ColTagsValue          = ColTags
	ColLevelValue         = ColLevel
	ColPathValue          = ColPath
	ColFileValue          = ColFile
	ColProjectValue       = ColProject
	ColScheduledValue     = ColScheduled
	ColDeadlineValue      = ColDeadline
	ColClosedValue        = ColClosed
	ColScoreValue         = ColScore
	ColLanguageValue      = ColLanguage
)

var AllColumns = []Column{
	ColType,
	ColUid,
	ColPreview,
	ColContent,
	ColStatus,
	ColProgress,
	ColParent,
	ColChildrenCount,
	ColTags,
	ColLevel,
	ColPath,
	ColFile,
	ColProject,
	ColScheduled,
	ColDeadline,
	ColClosed,
	ColScore,
	ColLanguage,
}

var AllColumnsStr = strings.Join(slice.Map(AllColumns, func(c Column) string { return c.String() }), ", ")

func (c Column) Value(r Printable, quoteChars string) (val string) {
	switch c {
	case ColType:
		val = r.TypeName()
	case ColUid:
		val = string(r.Uid().String())
	case ColPreview:
		val = r.Preview(60)
		val = strings.ReplaceAll(val, "\n", "\\n")
	case ColContent:
		var contentBuilder strings.Builder
		if r.FileType() == MarkdownFileType {
			if markdown, ok := r.(interface {
				RenderMarkdown(*strings.Builder, int)
			}); ok {
				markdown.RenderMarkdown(&contentBuilder, 0)
			} else {
				r.Render(&contentBuilder, 0)
			}
		} else {
			r.Render(&contentBuilder, 0)
		}
		val = strings.TrimRight(contentBuilder.String(), "\n")
		val = strings.ReplaceAll(val, "\n", "\\n")
		if strings.ContainsAny(val, quoteChars) {
			val = fmt.Sprintf("\"%s\"", val)
		}
	case ColStatus:
		// Header status is DERIVED from progress (CheckProgress
		// recomputes the cookie from checkbox children and flips
		// the status word to DONE/PROG accordingly). Recompute
		// before reading so STATUS never lags the derivation that
		// CONTENT/PROGRESS columns (evaluated later) would show —
		// previously a response could read STATUS=TODO while its
		// own CONTENT already rendered DONE.
		r.CheckProgress()
		val = r.Status().String()
	case ColProgress:
		if p, ok := r.CheckProgress().Split(); ok && p.Total > 0 {
			val = fmt.Sprintf("%d/%d", p.Complete, p.Total)
		}
	case ColParent:
		val = r.ParentUid().String()
	case ColChildrenCount:
		val = fmt.Sprint(len(r.Children()))
	case ColTags:
		// No manual quoting here: PrintCsv applies proper CSV quoting
		// once; quoting here too produced double-quoted fields.
		val = strings.Join(r.TagList(), ",")
	case ColLevel:
		val = fmt.Sprintf("%d", r.Level())
	case ColPath:
		val = r.Path()
	case ColFile:
		val = r.File()
	case ColScheduled:
		if header, ok := r.(*Header); ok && header.Schedule().IsSome() {
			date := header.Schedule().Unwrap().Values[Scheduled]
			if !date.T.IsZero() {
				if date.withTime {
					val = date.T.Format("2006-01-02 15:04")
				} else {
					val = date.T.Format("2006-01-02")
				}
			}
		}
	case ColDeadline:
		if header, ok := r.(*Header); ok && header.Schedule().IsSome() {
			date := header.Schedule().Unwrap().Values[Deadline]
			if !date.T.IsZero() {
				if date.withTime {
					val = date.T.Format("2006-01-02 15:04")
				} else {
					val = date.T.Format("2006-01-02")
				}
			}
		}
	case ColClosed:
		if header, ok := r.(*Header); ok && header.Schedule().IsSome() {
			date := header.Schedule().Unwrap().Values[Closed]
			if !date.T.IsZero() {
				if date.withTime {
					val = date.T.Format("2006-01-02 15:04")
				} else {
					val = date.T.Format("2006-01-02")
				}
			}
		}

	case ColProject:
		val = r.Project()
	case ColScore:
		if scored, ok := r.(interface{ Score() float64 }); ok {
			val = fmt.Sprintf("%.4f", scored.Score())
		}
	case ColLanguage:
		if code_block, ok := r.(*CodeBlock); ok && code_block.Language().IsSome() {
			val = code_block.Language().Unwrap()
		}
	}

	return
}

func (c *Column) String() string {
	return string(*c)
}

func (c *Column) UnmarshalJSON(input []byte) error {
	col := strings.Trim(strings.ToUpper(string(input)), "\"")

	switch col {
	case "TYPE":
		*c = ColType
	case "UID":
		*c = ColUid
	case "PREVIEW":
		*c = ColPreview
	case "CONTENT":
		*c = ColContent
	case "STATUS":
		*c = ColStatus
	case "PROGRESS":
		*c = ColProgress
	case "PARENT":
		*c = ColParent
	case "CHILDREN_COUNT":
		*c = ColChildrenCount
	case "TAGS":
		*c = ColTags
	case "PATH":
		*c = ColPath
	case "FILE":
		*c = ColFile
	case "LEVEL":
		*c = ColLevel
	case "SCHEDULED":
		*c = ColScheduled
	case "DEADLINE":
		*c = ColDeadline
	case "CLOSED":
		*c = ColClosed
	case "PROJECT":
		*c = ColProject
	case "LANGUAGE":
		*c = ColLanguage
	case "SCORE":
		*c = ColScore
	default:
		return fmt.Errorf("Unknown column type %s, potential values are: %s", col, AllColumnsStr)
	}

	return nil
}

type ColumnContent struct {
	content []string
	size    int
}

func PrintTable[T Printable](r []T, cols []Column) string {
	builder := strings.Builder{}

	columnContent := make([]ColumnContent, len(cols))

	for i, col := range cols {
		columnContent[i].size = len(string(col))

		for _, item := range r {
			val := col.Value(item, "")

			columnContent[i].content = append(columnContent[i].content, val)
			columnContent[i].size = max(columnContent[i].size, len(val))
		}
	}

	for i, col := range cols {
		builder.WriteString("| ")
		builder.WriteString(string(col))
		builder.WriteString(strings.Repeat(" ", columnContent[i].size-len(string(col))))
		builder.WriteString(" ")
	}
	builder.WriteString("|\n")

	for _, c := range columnContent {
		builder.WriteString("+")
		builder.WriteString(strings.Repeat("-", c.size+2))
	}
	builder.WriteString("+\n")

	for row := range r {
		for colIdx := range cols {
			builder.WriteString("| ")
			content := columnContent[colIdx].content[row]
			builder.WriteString(content)
			builder.WriteString(strings.Repeat(" ", columnContent[colIdx].size-len(content)))
			builder.WriteString(" ")
		}
		builder.WriteString("|\n")
	}

	builder.WriteString("\n")

	return builder.String()
}

// Row is one output row: the item itself (concrete type intact, whatever
// its source — parser, SQLite reconstruction, ...) plus the annotation
// that belongs to the hit rather than the item: its relevance score for
// scored searches (None for ordinary rows). The source file needs no row
// field because it is a property of the item (Printable.File). Keeping
// the score here instead of wrapping the item preserves every type-based
// column (TYPE, SCHEDULED, LANGUAGE, ...) for all sources.
type Row struct {
	Item  Printable
	Score option.Option[float64]
}

// OrderedRows deduplicates items by (file, uid) — UIDs are only unique
// within one file — and sorts them into document order within the file,
// as unscored rows for PrintCsv. This is the shared output ordering for
// tools that emit items from one loaded OrgFile; multi-file callers
// concatenate per-file results in their own input order.
func OrderedRows(of *OrgFile, items []Render) []Row {
	seen := map[string]bool{}
	unique := make([]Render, 0, len(items))
	for _, item := range items {
		key := item.File() + "\x00" + item.Uid().String()
		if !seen[key] {
			seen[key] = true
			unique = append(unique, item)
		}
	}

	locationTable := of.GetLocationTable()
	slices.SortStableFunc(unique, func(a, b Render) int {
		return (*locationTable)[a.Uid()] - (*locationTable)[b.Uid()]
	})

	return RowsOf(unique)
}

// RowsOf wraps plain items as unscored rows for PrintCsv.
func RowsOf[T Printable](items []T) []Row {
	rows := make([]Row, len(items))
	for i, item := range items {
		rows[i] = Row{Item: item, Score: option.None[float64]()}
	}
	return rows
}

// PrintCsv renders rows as CSV. SCORE comes from the row; every other
// column (including FILE, PROJECT and CONTENT) reads from the item.
func PrintCsv(rows []Row, cols []*Column) string {
	builder := strings.Builder{}

	for i, col := range cols {
		builder.WriteString(string(*col))
		if i < len(cols)-1 {
			builder.WriteString(",")
		}
	}

	builder.WriteString("\n")

	for _, row := range rows {
		for i, col := range cols {
			var val string
			if *col == ColScore {
				if score, ok := row.Score.Split(); ok {
					val = fmt.Sprintf("%.4f", score)
				}
			} else {
				val = col.Value(row.Item, "")
			}

			// Proper CSV quoting, applied exactly once: quote when the
			// field contains a comma, quote or newline, doubling any
			// embedded quotes.
			if strings.ContainsAny(val, ",\"\n") {
				val = `"` + strings.ReplaceAll(val, `"`, `""`) + `"`
			}

			builder.WriteString(val)
			if i < len(cols)-1 {
				builder.WriteString(",")
			}
		}
		builder.WriteString("\n")
	}

	return builder.String()
}
