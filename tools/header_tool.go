package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/itertools"
	"github.com/p3rtang/org-mcp/utils/option"
)

type HeaderInput struct {
	Headers      []mcp.OneOf[*HeaderInputUnion] `json:"headers" jsonschema:"description=Header operations; several per call."`
	Path         string                         `json:"path,omitempty" jsonschema:"description=Org or Markdown file to modify (default ./.tasks.org).,required=false"`
	ShowDiff     bool                           `json:"show_diff,omitempty" jsonschema:"description=Return the diff of changes made.,required=false"`
	ShowAffected option.Option[bool]            `json:"show_affected,omitempty" jsonschema:"description=Include affected items (and children) in response.,default=true,required=false"`
	Columns      []*orgmcp.Column               `json:"columns,omitempty" jsonschema:"description=Output columns; default [UID; PREVIEW]."`
}

type HeaderInputUnion struct {
	tag string

	Add    HeaderInputAdd
	Update HeaderInputUpdate
	Remove HeaderInputRemove
}

func NewHeaderInputUnion[T HeaderInputAdd | HeaderInputUpdate | HeaderInputRemove](input T) *HeaderInputUnion {
	switch any(input).(type) {
	case HeaderInputAdd:
		return &HeaderInputUnion{
			tag: "add",
			Add: any(input).(HeaderInputAdd),
		}
	case HeaderInputUpdate:
		return &HeaderInputUnion{
			tag:    "update",
			Update: any(input).(HeaderInputUpdate),
		}
	case HeaderInputRemove:
		return &HeaderInputUnion{
			tag:    "remove",
			Remove: any(input).(HeaderInputRemove),
		}
	default:
		panic(fmt.Sprintf("unsupported type for HeaderInputUnion: %s", fmt.Sprintf("%T", input)))
	}
}

func (u HeaderInputUnion) Tag() string {
	return u.tag
}

func (u HeaderInputUnion) Value() any {
	switch u.tag {
	case "add":
		return u.Add
	case "update":
		return u.Update
	case "remove":
		return u.Remove
	default:
		return nil
	}
}

func (u *HeaderInputUnion) FromJSON(data []byte) error {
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
	default:
		return errors.New("invalid method for header operation")
	}
}

type HeaderInputAdd struct {
	Method  string   `json:"method" jsonschema:"description=Add a new header.,enum=add"`
	Parent  string   `json:"parent" jsonschema:"description=UID of the parent header under which to add the new header."`
	Content string   `json:"content" jsonschema:"description=The content of the new header."`
	Status  string   `json:"status,omitempty" jsonschema:"description=New header status; NONE or omit = no status.,enum=TODO;NEXT;PROG;REVW;DONE;DELG;NONE"`
	Tags    []string `json:"tags,omitempty" jsonschema:"description=Tags for the new header (empty/omit = none)."`
}

// normalizeHeaderStatus upper-cases a caller-supplied status and
// validates it against the known keyword set. The schema enum is
// advisory only (clients may not enforce it), so bogus values like
// "BOGUS" or lowercase "todo" were previously stored verbatim.
func normalizeHeaderStatus(s string) (string, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	switch s {
	case "", "TODO", "NEXT", "PROG", "REVW", "DONE", "DELG", "NONE":
		return s, nil
	default:
		return "", fmt.Errorf(INVALID_HEADER_STATUS, s)
	}
}

func validateTags(tags []string) error {
	for _, t := range tags {
		if t == "" || strings.ContainsAny(t, " \t\n,:") {
			return fmt.Errorf(INVALID_TAG, t)
		}
	}
	return nil
}

func (h HeaderInputAdd) Apply(ctx context.Context, of *orgmcp.OrgFile) (res ApplyResult) {
	res.affectedItems = make(map[Uid]Render)

	if h.Content == "" {
		res.err = fmt.Errorf(EMPTY_CONTENT, "header")
		return
	}
	if strings.Contains(h.Content, "\n") {
		res.err = fmt.Errorf(MULTILINE_CONTENT, "Header")
		return
	}
	status, err := normalizeHeaderStatus(h.Status)
	if err != nil {
		res.err = err
		return
	}
	if err := validateTags(h.Tags); err != nil {
		res.err = err
		return
	}

	parent, ok := of.GetUid(NewUid(h.Parent)).Split()
	if !ok {
		res.err = fmt.Errorf("Parent UID %s not found.", h.Parent)
		return
	}

	header := orgmcp.NewHeader(
		orgmcp.HeaderStatus(status),
		h.Content,
	)

	if len(h.Tags) != 0 {
		header.Tags = option.Some(TagList(h.Tags))
	}

	// Propagate: ignoring this reported a phantom success when the
	// parent cannot hold headers (bullet, table, plain text).
	res.err = parent.AddChildren(&header)
	if res.err != nil {
		return
	}

	// Key by the new header's own UID, not the parent's: keying by
	// parent made batched adds under one parent overwrite each
	// other in the callback's map, so only the last row returned.
	res.affectedItems[header.Uid()] = &header

	return
}

type HeaderInputUpdate struct {
	Method string `json:"method" jsonschema:"description=Update an existing header.,enum=update"`
	Uid    string `json:"uid" jsonschema:"description=UID of the header to update."`
	// Content is Option so omitted (None, keep unchanged) is
	// distinguishable from an explicit "" (Some, an error).
	Content option.Option[string] `json:"content,omitempty" jsonschema:"description=New header content; omit to keep unchanged; explicit empty string is an error."`
	Status  string                `json:"status,omitempty" jsonschema:"description=New status; NONE clears, empty/omit leaves unchanged.,enum=TODO;NEXT;PROG;REVW;DONE;DELG;NONE"`
	Tags    []string              `json:"tags,omitempty" jsonschema:"description=New tags; empty/omit leaves unchanged."`
}

func (h HeaderInputUpdate) Apply(ctx context.Context, of *orgmcp.OrgFile) (res ApplyResult) {
	res.affectedItems = make(map[Uid]Render)

	header, ok := of.GetUid(NewUid(h.Uid)).Cast[*orgmcp.Header]().Split()
	if !ok {
		res.err = fmt.Errorf("Header with UID %s not found.", h.Uid)
		return
	}

	if content, ok := h.Content.Split(); ok {
		if content == "" {
			res.err = fmt.Errorf(EMPTY_UPDATE_CONTENT, "header")
			return
		}
		if strings.Contains(content, "\n") {
			res.err = fmt.Errorf(MULTILINE_CONTENT, "Header")
			return
		}
	}
	status, err := normalizeHeaderStatus(h.Status)
	if err != nil {
		res.err = err
		return
	}
	if err := validateTags(h.Tags); err != nil {
		res.err = err
		return
	}

	h.Content.Then(func(content string) {
		header.SetContent(content)
	})

	if h.Status != "" {
		header.SetStatus(orgmcp.HeaderStatus(status))
	}

	if len(h.Tags) != 0 {
		header.Tags = option.Some(TagList(h.Tags))
	}

	res.affectedItems[header.Uid()] = header

	return
}

type HeaderInputRemove struct {
	Method string `json:"method" jsonschema:"description=Remove an existing header.,enum=remove"`
	Uid    string `json:"uid" jsonschema:"description=UID of the header to remove."`
}

func (h HeaderInputRemove) Apply(ctx context.Context, of *orgmcp.OrgFile) (res ApplyResult) {
	res.affectedItems = make(map[Uid]Render)

	// Type-check like update does: removing by a bullet/text/table
	// UID previously deleted that item instead of erroring.
	item, ok := of.GetUid(NewUid(h.Uid)).Split()
	if !ok {
		res.err = fmt.Errorf("Header with UID %s not found.", h.Uid)
		return
	}
	header, ok := item.(*orgmcp.Header)
	if !ok {
		res.err = fmt.Errorf(ITEM_NOT_OF_TYPE, h.Uid, "header")
		return
	}

	parent, ok := of.GetUid(header.ParentUid()).Split()
	if !ok {
		res.err = fmt.Errorf("Parent of header with UID %s not found.", h.Uid)
		return
	}

	err := parent.RemoveChildren(header.Uid())
	if err != nil {
		res.err = err
		return
	}

	res.affectedItems[parent.Uid()] = parent

	return
}

var HeaderTool = mcp.GenericTool[HeaderInput]{
	Name:        "manage_header",
	Description: "Add, remove or update headers (method: add under parent — '0' = file root, requires content; remove by uid; update content/status/tags). Use columns/show_affected to control the response." + batchBestEffortNote + " Check per-op errors and affected_count, don't assume every op succeeded. IMPORTANT: add's content must NOT include the status prefix — pass status separately (content 'TODO X' + status TODO yields 'TODO TODO X'). Headers get a persisted :ID: uid on first appearance; address them by that uid (pass uids as strings).",
	Callback: func(ctx context.Context, input HeaderInput, options mcp.FuncOptions) (resp []any, err error) {
		path := options.ResolvePath(input.Path)

		orgFile, err := mcp.LoadOrgFile(ctx, path)
		if err != nil {
			return
		}

		affectedCount := 0
		affectedItems := map[Uid]Render{}

		for _, mt := range input.Headers {
			var res ApplyResult

			switch mt.Value.Tag() {
			case "add":
				res = mt.Value.Add.Apply(ctx, orgFile)
			case "update":
				res = mt.Value.Update.Apply(ctx, orgFile)
			case "remove":
				res = mt.Value.Remove.Apply(ctx, orgFile)
			}

			if res.err != nil {
				resp = append(resp, res.err.Error())
			}

			maps.Copy(affectedItems, res.affectedItems)
			affectedCount += len(res.affectedItems)
		}

		ordered := []Render{}

		if input.ShowAffected.UnwrapOr(true) {
			locationTable := orgFile.BuildLocationTable()
			ordered = append(ordered, itertools.Collect(maps.Values(affectedItems))...)

			slices.SortFunc(ordered, func(a, b Render) int {
				return (*locationTable)[a.Uid()] - (*locationTable)[b.Uid()]
			})

			if len(input.Columns) == 0 {
				input.Columns = append(input.Columns, &orgmcp.ColUidValue, &orgmcp.ColPreviewValue)
			}

			resp = append(resp, orgmcp.PrintCsv(orgmcp.RowsOf(ordered), input.Columns))
			resp = append(resp, map[string]any{
				"affected_count": affectedCount,
			})
		}

		diff, err := mcp.WriteOrgFileToDisk(ctx, orgFile, path)
		if input.ShowDiff {
			resp = append(resp, diff)
		}

		return
	},
}
