package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/table"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

type QueryTableInput struct {
	Queries   []mcp.GenericOneOf[*QueryTableUnion, TableApplicableTool] `json:"queries" jsonschema:"description=Table queries to execute."`
	ShowDiff  bool                                                      `json:"show_diff,omitempty" jsonschema:"description=Return the diff of changes made.,default=false"`
	HideTypes bool                                                      `json:"hide_types,omitempty" jsonschema:"description=Hide the table's #+TYPE: hint row."`
	Path      string                                                    `json:"path,omitempty" jsonschema:"description=Org or Markdown file containing the tables (default ./.tasks.org)."`
}

type TableApplyResult struct {
	rows    []table.TableRow
	types   string
	raw     string
	err     error
	mutated bool
}

type QueryTableUnion struct {
	tag string

	Sql    QueryTableSql
	Simple QueryTableSimple
}

func NewQueryTableUnion[T QueryTableSimple | QueryTableSql](t T) *QueryTableUnion {
	switch any(t).(type) {
	case QueryTableSimple:
		return &QueryTableUnion{
			tag:    "simple",
			Simple: any(t).(QueryTableSimple),
		}
	case QueryTableSql:
		return &QueryTableUnion{
			tag: "sql",
			Sql: any(t).(QueryTableSql),
		}
	}

	panic(fmt.Sprintf("unsupported type for QueryTableUnion: %s", reflect.TypeOf(t)))
}

func (q *QueryTableUnion) Tag() string {
	return q.tag
}

func (q *QueryTableUnion) Value() TableApplicableTool {
	switch q.tag {
	case "sql":
		return &q.Sql
	case "simple":
		return &q.Simple
	default:
		panic(fmt.Sprintf("invalid tag for QueryTableEntry: %s", q.tag))
	}
}

func (q *QueryTableUnion) FromJSON(data []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	switch raw["method"] {
	case "sql":
		var sql QueryTableSql
		if err := json.Unmarshal(data, &sql); err != nil {
			return err
		}
		q.tag = "sql"
		q.Sql = sql
	case "simple":
		var simple QueryTableSimple
		if err := json.Unmarshal(data, &simple); err != nil {
			return err
		}
		q.tag = "simple"
		q.Simple = simple
	default:
		return fmt.Errorf("invalid method: %s", raw["method"])
	}

	return nil
}

type QueryTableSql struct {
	Uid    Uid    `json:"uid" jsonschema:"description=The uid of the table to query."`
	Method string `json:"method" jsonschema:"description=The method to use for the query.,enum=sql"`
	Query  string `json:"query" jsonschema:"description=The SQL query to execute on the given table uid."`
}

func (q *QueryTableSql) Apply(ctx context.Context) (res TableApplyResult) {
	var t *table.Table
	t, res.err = getTable(ctx, q.Uid)
	if res.err != nil {
		return
	}

	result, mutated, err := t.Query(q.Query)
	if err != nil {
		res.err = err
		return
	}

	res.raw = result
	res.mutated = mutated

	return
}

type QueryTableSimple struct {
	Uid     Uid                    `json:"uid" jsonschema:"description=The uid of the table to query."`
	Method  string                 `json:"method" jsonschema:"description=The method to use for the query.,enum=simple"`
	Range   table.TableRange       `json:"range"` // TODO: support column selection as well
	Columns []table.ColumnSelector `json:"columns,omitempty" jsonschema:"description=Optional column selectors; supports 0-based indices ('$0'); header names ('Name' or '${Name}'); inclusive ranges ('$1:$3'). If omitted returns all columns."`
}

func (q *QueryTableSimple) Apply(ctx context.Context) (res TableApplyResult) {
	var t *table.Table
	t, res.err = getTable(ctx, q.Uid)
	if res.err != nil {
		return
	}

	t, err := t.ApplyColumnSelectors(q.Columns)
	if err != nil {
		res.err = err
		return
	}

	rows, err := t.GetRange(q.Range)
	if err != nil {
		res.err = err
		return
	}

	res.rows = rows
	res.types = t.GetTypes()

	return
}

var QueryTableTool = mcp.GenericTool[QueryTableInput]{
	Name:        "query_table",
	Description: "Query a table by uid, as CSV rows (one per element). method simple (column/range selection) for most reads; method sql (SQLite dialect) when calculations are needed: the table is available under its full uid, its short #+NAME:, and `t`; column types come from the #+TYPE: row. SELECT-like statements are read-only; INSERT/UPDATE/DELETE/ALTER execute and read back into the table, persisted to the file on write-back (later queries in the same call see the edits). A file's #+TYPE: line appears as a leading hint row unless hide_types; columns limits returned columns.",
	Callback: func(ctx context.Context, input QueryTableInput, options mcp.FuncOptions) (resp []any, err error) {
		path := options.ResolvePath(input.Path)

		orgFile, err := mcp.LoadOrgFile(ctx, path)
		if err != nil {
			return nil, err
		}

		ctx = context.WithValue(ctx, "orgfile", orgFile)

		mutated := false
		for _, q := range input.Queries {
			res := q.Value.Value().Apply(ctx)
			mutated = mutated || res.mutated
			if res.err != nil {
				// Append the message, not the error value: a raw
				// error marshals to {} over JSON, making failures
				// (e.g. unknown table uid) indistinguishable from
				// an empty successful result.
				resp = append(resp, res.err.Error())
			}

			if res.raw != "" {
				if !input.HideTypes && res.types != "" {
					resp = append(resp, "#+TYPE: "+res.types)
				}

				resp = append(resp, res.raw)
			} else if res.rows != nil {
				builder := strings.Builder{}

				if !input.HideTypes && res.types != "" {
					builder.WriteString("#+TYPE: " + res.types + "\n")
				}

				for _, row := range res.rows {
					builder.WriteString(row.String() + "\n")
				}

				resp = append(resp, builder.String())
			}
		}

		// Write-back persists load-time Org ID assignment and any
		// SQL mutations read back into tables. Read-only Markdown
		// queries still skip the write (Markdown IDs are
		// deterministic, so the source stays byte-identical), but a
		// mutating SQL statement on a Markdown table persists too.
		if orgFile.FileType() != orgmcp.MarkdownFileType || mutated {
			diff, err := mcp.WriteOrgFileToDisk(ctx, orgFile, path)
			if input.ShowDiff {
				resp = append(resp, diff)
			}
			return resp, err
		}

		return
	},
}
