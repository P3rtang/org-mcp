package tools

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/table"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/result"
)

var (
	COLUMN_ADDED   = "Column with name %s added. New header row: %s."
	COLUMN_UPDATED = "Column %s renamed to %s. New header row: %s."
	COLUMN_REMOVED = "Column %s removed. New header row: %s."
)

func getTable(ctx context.Context, uid Uid) (*table.Table, error) {
	of, ok := ctx.Value("orgfile").(*orgmcp.OrgFile)
	if !ok {
		return nil, fmt.Errorf("Could not find the org file in testing context")
	}

	var t *table.Table
	if t, ok = of.GetUid(uid).Cast[*table.Table]().Split(); !ok {
		return nil, fmt.Errorf("Could not find table with uid `%s`.", uid)
	}

	return t, nil
}

type TaggedUnion = mcp.GenericOneOf[*ManageTableInputUnion, TableApplicableTool]

type ManageTableInput struct {
	Items        []TaggedUnion       `json:"items" jsonschema:"description=Table operations; several per call (applied sequentially)."`
	Path         string              `json:"path,omitempty" jsonschema:"description=Org or Markdown file to modify (default ./.tasks.org).,required=false"`
	ShowDiff     bool                `json:"show_diff,omitempty" jsonschema:"description=Return the diff of changes made.,required=false"`
	ShowAffected option.Option[bool] `json:"show_affected,omitempty" jsonschema:"description=Include affected items (and neighbors) in response.,default=true,required=false"`
}

type ManageTableInputUnion struct {
	tag string

	Add       AddTableRow
	Update    UpdateTableRow
	Remove    RemoveTableRow
	AddCol    AddTableColumn
	UpdateCol UpdateTableColumn
	RemoveCol RemoveTableColumn
	Create    CreateTable
}

func NewManageTableInputUnion[T AddTableRow | UpdateTableRow | RemoveTableRow | AddTableColumn | UpdateTableColumn | RemoveTableColumn | CreateTable](input T) *ManageTableInputUnion {
	switch any(input).(type) {
	case CreateTable:
		return &ManageTableInputUnion{
			tag:    "create",
			Create: any(input).(CreateTable),
		}
	case AddTableRow:
		return &ManageTableInputUnion{
			tag: "add",
			Add: any(input).(AddTableRow),
		}
	case UpdateTableRow:
		return &ManageTableInputUnion{
			tag:    "update",
			Update: any(input).(UpdateTableRow),
		}
	case RemoveTableRow:
		return &ManageTableInputUnion{
			tag:    "remove",
			Remove: any(input).(RemoveTableRow),
		}
	case AddTableColumn:
		return &ManageTableInputUnion{
			tag:    "add_col",
			AddCol: any(input).(AddTableColumn),
		}
	case UpdateTableColumn:
		return &ManageTableInputUnion{
			tag:       "update_col",
			UpdateCol: any(input).(UpdateTableColumn),
		}
	case RemoveTableColumn:
		return &ManageTableInputUnion{
			tag:       "remove_col",
			RemoveCol: any(input).(RemoveTableColumn),
		}
	default:
		panic(fmt.Sprintf("unsupported type for ManageTableInputUnion: %s", fmt.Sprintf("%T", input)))
	}
}

func (u ManageTableInputUnion) Uid() Uid {
	switch u.tag {
	case "add":
		return u.Add.Uid
	case "update":
		return u.Update.Uid
	case "remove":
		return u.Remove.Uid
	case "add_col":
		return u.AddCol.Uid
	case "update_col":
		return u.UpdateCol.Uid
	case "remove_col":
		return u.RemoveCol.Uid
	case "create":
		return u.Create.Uid
	default:
		panic("unreachable")
	}
}

func (u ManageTableInputUnion) Apply(ctx context.Context) (res TableApplyResult) {
	switch u.tag {
	case "add":
		return u.Add.Apply(ctx)
	case "update":
		return u.Update.Apply(ctx)
	case "remove":
		return u.Remove.Apply(ctx)
	case "add_col":
		return u.AddCol.Apply(ctx)
	case "update_col":
		return u.UpdateCol.Apply(ctx)
	case "remove_col":
		return u.RemoveCol.Apply(ctx)
	case "create":
		return u.Create.Apply(ctx)
	default:
		panic("unreachable")
	}
}

func (u ManageTableInputUnion) Tag() string {
	return u.tag
}

func (u ManageTableInputUnion) Value() TableApplicableTool {
	switch u.tag {
	case "add":
		return &u.Add
	case "update":
		return &u.Update
	case "remove":
		return &u.Remove
	case "add_col":
		return &u.AddCol
	case "update_col":
		return &u.UpdateCol
	case "remove_col":
		return &u.RemoveCol
	case "create":
		return &u.Create
	default:
		return nil
	}
}

func (u *ManageTableInputUnion) FromJSON(data []byte) error {
	var temp struct {
		Method string `json:"method"`
	}

	if err := json.Unmarshal(data, &temp); err != nil {
		return err
	}

	switch temp.Method {
	case "add":
		u.tag = "add"
		return json.Unmarshal(data, &u.Add)
	case "update":
		u.tag = "update"
		return json.Unmarshal(data, &u.Update)
	case "remove":
		u.tag = "remove"
		return json.Unmarshal(data, &u.Remove)
	case "add_col":
		u.tag = "add_col"
		return json.Unmarshal(data, &u.AddCol)
	case "update_col":
		u.tag = "update_col"
		return json.Unmarshal(data, &u.UpdateCol)
	case "remove_col":
		u.tag = "remove_col"
		return json.Unmarshal(data, &u.RemoveCol)
	case "create":
		u.tag = "create"
		return json.Unmarshal(data, &u.Create)
	default:
		return fmt.Errorf("invalid method for table operation: %s", temp.Method)
	}
}

type CreateTable struct {
	Method string   `json:"method" jsonschema:"enum=create"`
	Uid    Uid      `json:"uid" jsonschema:"description=Header uid to create the table under."`
	Name   string   `json:"name" jsonschema:"description=Table name; becomes #+NAME: and completes the table uid."`
	Header []string `json:"cells" jsonschema:"description=Header-row cell values."`
}

// validateCells rejects cell values that would corrupt the table
// on disk: a newline is written verbatim by the renderer and then
// re-parses as a separate line, silently losing data. (`|` is fine:
// the renderer escapes it as \vert{} and the parser unescapes it.)
func validateCells(cells []string) error {
	for _, cell := range cells {
		if strings.Contains(cell, "\n") {
			return fmt.Errorf(INVALID_TABLE_CELL, cell)
		}
	}
	return nil
}

// validateCellCount rejects rows carrying more cells than the
// table has columns: the extras cannot render (the header row
// defines the width) and would be silently lost on write-back.
func validateCellCount(uid Uid, cells []string, t *table.Table) error {
	if n := len(t.GetHeader().Items()); len(cells) > n {
		return fmt.Errorf(TOO_MANY_CELLS, len(cells), uid, n)
	}

	return nil
}

func (c *CreateTable) Apply(ctx context.Context) (res TableApplyResult) {
	if res.err = validateCells(c.Header); res.err != nil {
		return
	}
	// An empty/all-blank header renders as stray pipe lines
	// that do not re-parse as a table.
	if len(c.Header) == 0 || !slices.ContainsFunc(c.Header, func(cell string) bool { return strings.TrimSpace(cell) != "" }) {
		res.err = fmt.Errorf(EMPTY_TABLE_HEADER)
		return
	}
	var parent Render
	parent, res.err = orgmcp.OrgFileFromContext(ctx).Try(func(of *orgmcp.OrgFile) result.Result[Render] {
		return of.GetUid(c.Uid).OkOr(fmt.Errorf("Could not find %s in the specified org file.", c.Uid))
	}).Split()

	if res.err != nil {
		return
	}

	t := table.NewTable(c.Name, c.Header)

	res.err = parent.AddChildren(t)
	if res.err != nil {
		return
	}

	res.rows, res.err = t.GetRange(table.NewTableRangeAll())

	return
}

type AddTableRow struct {
	Method string   `json:"method" jsonschema:"enum=add"`
	Uid    Uid      `json:"uid" jsonschema:"description=Table uid."`
	Row    int      `json:"row" jsonschema:"description=Insert row index (0 = first below header); bumps later rows."`
	Cells  []string `json:"cells" jsonschema:"description=New row cell values."`
}

type UpdateTableRow struct {
	Method string   `json:"method" jsonschema:"enum=update"`
	Uid    Uid      `json:"uid" jsonschema:"description=Table uid."`
	Row    int      `json:"row" jsonschema:"description=Row index to edit."`
	Cells  []string `json:"cells" jsonschema:"description=Replacement cell values."`
}

type RemoveTableRow struct {
	Method string `json:"method" jsonschema:"enum=remove"`
	Uid    Uid    `json:"uid" jsonschema:"description=Table uid."`
	Row    int    `json:"row" jsonschema:"description=Row index to remove; bumps later rows up."`
}

type AddTableColumn struct {
	Method  string `json:"method" jsonschema:"enum=add_col"`
	Uid     Uid    `json:"uid" jsonschema:"description=Table uid."`
	Col     int    `json:"col" jsonschema:"description=The column number to add the new column at."`
	Name    string `json:"name" jsonschema:"description=The header name for the new column."`
	Default string `json:"default,omitempty" jsonschema:"description=Default for existing rows only (not future rows)."`
}

type UpdateTableColumn struct {
	Method string `json:"method" jsonschema:"enum=update_col"`
	Uid    Uid    `json:"uid" jsonschema:"description=Table uid."`
	Col    int    `json:"col" jsonschema:"description=The column number to update."`
	Name   string `json:"name" jsonschema:"description=The new header name for the column."`
}

type RemoveTableColumn struct {
	Method string `json:"method" jsonschema:"enum=remove_col"`
	Uid    Uid    `json:"uid" jsonschema:"description=Table uid."`
	Col    int    `json:"col" jsonschema:"description=The column number to remove."`
}

func (a *AddTableRow) Apply(ctx context.Context) (res TableApplyResult) {
	if res.err = validateCells(a.Cells); res.err != nil {
		return
	}
	if a.Row < 0 {
		res.err = fmt.Errorf(ROW_NEGATIVE, a.Row)
		return
	}

	var t *table.Table

	t, res.err = getTable(ctx, a.Uid)
	if res.err != nil {
		return
	}

	if res.err = validateCellCount(a.Uid, a.Cells, t); res.err != nil {
		return
	}

	// Inserting at row == content-row count appends; anything
	// beyond would silently clamp to the end in AddRow.
	if contentLen := len(t.ContentRows(false)); a.Row > contentLen {
		res.err = fmt.Errorf(ROW_INSERT_OUT_OF_RANGE, a.Row, a.Uid, contentLen, contentLen)
		return
	}

	row := table.NewContentRow(a.Cells)
	t.AddRow(a.Row, &row)

	mod := len(t.ContentRows(false)) + 1
	// make sure to modulo the negative indices to a positive from 0 to len(t.rows)
	// normal % does keep negatives which we do not want
	idx := ((a.Row)%mod + mod) % mod

	res.rows, res.err = t.GetRange(table.NewTableRangeFull(max(idx-2, 0), min(idx+2, t.Len(false))))

	return
}

func (u *UpdateTableRow) Apply(ctx context.Context) (res TableApplyResult) {
	if res.err = validateCells(u.Cells); res.err != nil {
		return
	}
	if u.Row < 0 {
		res.err = fmt.Errorf(ROW_NEGATIVE, u.Row)
		return
	}

	var t *table.Table

	t, res.err = getTable(ctx, u.Uid)
	if res.err != nil {
		return
	}

	if res.err = validateCellCount(u.Uid, u.Cells, t); res.err != nil {
		return
	}

	row := table.NewContentRow(u.Cells)
	res.err = t.UpdateRow(u.Row, &row)
	if res.err != nil {
		return
	}

	mod := len(t.ContentRows(false)) + 1
	// make sure to modulo the negative indices to a positive from 0 to len(t.rows)
	// normal % does keep negatives which we do not want
	idx := ((u.Row)%mod + mod) % mod

	res.rows, res.err = t.GetRange(table.NewTableRangeFull(max(idx-2, 0), min(idx+2, t.Len(false))))

	return
}

func (r *RemoveTableRow) Apply(ctx context.Context) (res TableApplyResult) {
	if r.Row < 0 {
		res.err = fmt.Errorf(ROW_NEGATIVE, r.Row)
		return
	}

	var t *table.Table

	t, res.err = getTable(ctx, r.Uid)
	if res.err != nil {
		return
	}

	res.err = t.RemoveRow(r.Row)
	if res.err != nil {
		return
	}

	mod := len(t.ContentRows(false)) + 1
	// make sure to modulo the negative indices to a positive from 0 to len(t.rows)
	// normal % does keep negatives which we do not want
	idx := ((r.Row)%mod + mod) % mod

	res.rows, res.err = t.GetRange(table.NewTableRangeFull(max(idx-2, 0), min(idx+2, t.Len(false))))

	return
}

func (r *AddTableColumn) Apply(ctx context.Context) (res TableApplyResult) {
	var t *table.Table

	t, res.err = getTable(ctx, r.Uid)
	if res.err != nil {
		return
	}

	res.err = t.AddColumn(r.Col, r.Name, r.Default)
	res.raw = fmt.Sprintf(COLUMN_ADDED, r.Name, t.GetHeader())

	return
}

func (r *UpdateTableColumn) Apply(ctx context.Context) (res TableApplyResult) {
	var t *table.Table

	t, res.err = getTable(ctx, r.Uid)
	if res.err != nil {
		return
	}

	var u string
	u, res.err = t.UpdateColumn(r.Col, r.Name)

	res.raw = fmt.Sprintf(COLUMN_UPDATED, u, r.Name, t.GetHeader())

	return
}

func (r *RemoveTableColumn) Apply(ctx context.Context) (res TableApplyResult) {
	var t *table.Table

	t, res.err = getTable(ctx, r.Uid)
	if res.err != nil {
		return
	}

	var rem string
	rem, res.err = t.RemoveColumn(r.Col)
	if res.err != nil {
		return
	}

	res.raw = fmt.Sprintf(COLUMN_REMOVED, rem, t.GetHeader())

	return
}

var ManageTableTool = mcp.GenericTool[ManageTableInput]{
	Name:        "manage_table",
	Description: "Add/update/remove table rows (add/update/remove), columns (add_col/update_col/remove_col), or create a table (create). uid is the TABLE uid except for create, which takes the HEADER uid plus name (#+NAME: line; table uid = parent_uid.name; duplicate name under that header errors) and cells (new header row). Row 0 is the first content row below the header; negative rows error. add inserts at row (row equal to the content-row count appends; beyond errors); add_col inserts at col (col equal to the column count appends; beyond errors); update/remove/update_col out-of-range errors. Column names must be non-empty and unique; a row may carry at most as many cells as the table has columns. Ops run sequentially in one call, one result chunk each." + batchBestEffortNote + " Check per-op errors, don't assume all succeeded. Row indices are live within the call (inserting or removing rows re-numbers later rows immediately), so address removals bottom-up.",
	Callback: func(ctx context.Context, input ManageTableInput, options mcp.FuncOptions) (resp []any, err error) {
		path := options.ResolvePath(input.Path)

		orgFile, err := mcp.LoadOrgFile(ctx, path)
		ctx = orgFile.OrgFileToContext(ctx)
		if err != nil {
			return
		}

		for _, i := range input.Items {
			res := i.Value.Apply(ctx)

			if res.err != nil {
				// Append the message, not the error value: a raw error
				// marshals to {} over JSON (unexported fields only).
				resp = append(resp, res.err.Error())
			} else if res.raw != "" {
				resp = append(resp, res.raw)
			} else if res.rows != nil {
				b := strings.Builder{}
				w := csv.NewWriter(&b)
				l := len(res.rows[0].Items())

				for _, row := range res.rows {
					if row == nil {
						continue
					}

					items := make([]string, l)
					copy(items, row.Items())

					// Proper CSV quoting, matching query_table:
					// cells containing commas/quotes must not
					// look like extra columns.
					_ = w.Write(items)
				}
				w.Flush()
				resp = append(resp, b.String())
			}
		}

		diff, err := mcp.WriteOrgFileToDisk(ctx, orgFile, path)

		if err != nil {
			return nil, err
		}

		if input.ShowDiff {
			resp = append(resp, diff)
		}

		return
	},
}

// intoManageTableOneOfArray helper for tests
func intoManageTableOneOfArray[T AddTableRow | UpdateTableRow | RemoveTableRow](t ...T) []mcp.GenericOneOf[*ManageTableInputUnion, TableApplicableTool] {
	entries := []mcp.GenericOneOf[*ManageTableInputUnion, TableApplicableTool]{}
	for _, input := range t {
		entries = append(entries, mcp.GenericOneOf[*ManageTableInputUnion, TableApplicableTool]{
			Value: NewManageTableInputUnion(input),
		})
	}
	return entries
}

func renderTableRows(rows []table.TableRow) string {
	return ""
}
