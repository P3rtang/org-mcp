package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/p3rtang/org-mcp/mcp"
	"github.com/p3rtang/org-mcp/orgmcp"
	codeblock "github.com/p3rtang/org-mcp/orgmcp/code-block"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/slice"
)

type CodeBlockUnion = mcp.GenericOneOf[*ManageCodeBlockInputUnion, CodeBlockApplicableTool]

type CodeBlockApplicableTool interface {
	Apply(ctx context.Context) CodeBlockApplyResult
}

type CodeBlockApplyResult struct {
	affected []Render
	raw      string
	err      error
}

type ManageCodeBlockInputUnion struct {
	tag string

	Add    AddCodeBlock
	Update UpdateCodeBlock
	Remove RemoveCodeBlock
}

func NewManageCodeBlockInputUnion[T AddCodeBlock | UpdateCodeBlock | RemoveCodeBlock](t T) *ManageCodeBlockInputUnion {
	switch any(t).(type) {
	case AddCodeBlock:
		return &ManageCodeBlockInputUnion{tag: "add", Add: any(t).(AddCodeBlock)}
	case UpdateCodeBlock:
		return &ManageCodeBlockInputUnion{tag: "update", Update: any(t).(UpdateCodeBlock)}
	case RemoveCodeBlock:
		return &ManageCodeBlockInputUnion{tag: "remove", Remove: any(t).(RemoveCodeBlock)}
	default:
		panic("unreachable")
	}
}

func (mcb *ManageCodeBlockInputUnion) Tag() string { return mcb.tag }

func (mcb *ManageCodeBlockInputUnion) Value() CodeBlockApplicableTool {
	switch mcb.Tag() {
	case "add":
		return mcb.Add
	case "update":
		return mcb.Update
	case "remove":
		return mcb.Remove
	default:
		panic("unreachable")
	}
}

func (mcb *ManageCodeBlockInputUnion) FromJSON(data []byte) error {
	var temp struct {
		Method string `json:"method"`
	}

	if err := json.Unmarshal(data, &temp); err != nil {
		return err
	}

	switch temp.Method {
	case "add":
		mcb.tag = "add"
		return json.Unmarshal(data, &mcb.Add)
	case "update":
		mcb.tag = "update"
		return json.Unmarshal(data, &mcb.Update)
	case "remove":
		mcb.tag = "remove"
		return json.Unmarshal(data, &mcb.Remove)
	default:
		return fmt.Errorf("invalid method for codeblock operation: %s", temp.Method)
	}
}

type ManageCodeBlockInput struct {
	Items        []CodeBlockUnion `json:"items"`
	Path         string           `json:"path,omitempty" jsonschema:"description=Org or Markdown file to modify (default ./.tasks.org).,required=false"`
	ShowDiff     bool             `json:"show_diff,omitempty" jsonschema:"description=Return the diff of changes made.,required=false"`
	HideAffected bool             `json:"hide_affected,omitempty" jsonschema:"description=Hide affected items from response.,default=false"`
	Columns      []*orgmcp.Column `json:"columns,omitempty" jsonschema:"description=Output columns; default [UID; PREVIEW]."`
}

type AddCodeBlock struct {
	Method string `json:"method" jsonschema:"enum=add,required=true"`
	Parent Uid    `json:"parent" jsonschema:"description=UID of the parent header or bullet under which to add the new code block."`

	Name     string `json:"name,omitempty" jsonschema:"description=Block name (also its uid suffix); unnamed gets a positional uid. Non-unique names get a suffix."`
	Language string `json:"lang,omitempty" jsonschema:"description=Code language; empty = generic block."`
	Content  string `json:"content" jsonschema:"description=Text content of the new code block."`
}

func (a AddCodeBlock) Apply(ctx context.Context) (res CodeBlockApplyResult) {
	var of *orgmcp.OrgFile
	of, res.err = orgmcp.OrgFileFromContext(ctx).Split()
	if res.err != nil {
		return
	}

	var parent Render
	parent, res.err = of.GetUid(a.Parent).OkOr(fmt.Errorf(ITEM_NOT_FOUND, a.Parent)).Split()
	if res.err != nil {
		return
	}

	var name option.Option[string]
	if strings.TrimSpace(a.Name) == "" {
		name = option.None[string]()
	} else {
		name = option.Some(a.Name)
	}

	var lang option.Option[string]
	if strings.TrimSpace(a.Language) == "" {
		lang = option.None[string]()
	} else {
		lang = option.Some(a.Language)
	}

	code_block := codeblock.NewCodeBlock(a.Content, name, lang)

	// Propagate: ignoring this reported a phantom success when the
	// parent cannot hold codeblocks (table/plain text) or the name
	// collided with an existing sibling.
	res.err = parent.AddChildren(&code_block)
	if res.err != nil {
		return
	}

	res.affected = append(res.affected, parent, &code_block)

	return
}

type UpdateCodeBlock struct {
	Method string `json:"method" jsonschema:"description=All fields in the update method are optional and only fields explicitly set will be updated.,enum=update,required=true"`
	Uid    Uid    `json:"uid" jsonschema:"description=UID of the CodeBlock to edit."`

	Name     string `json:"name,omitempty" jsonschema:"description=New name (also changes the uid); non-unique names get a suffix."`
	Language string `json:"lang,omitempty" jsonschema:"description=Code language; empty = generic block."`
	// Content is Option so omitted (None, keep unchanged) is
	// distinguishable from an explicit "" (Some, an error).
	Content option.Option[string] `json:"content,omitempty" jsonschema:"description=Text content of the code block; omit to keep unchanged; explicit empty string is an error."`
}

func (u UpdateCodeBlock) Apply(ctx context.Context) (res CodeBlockApplyResult) {
	var of *orgmcp.OrgFile
	of, res.err = orgmcp.OrgFileFromContext(ctx).Split()
	if res.err != nil {
		return
	}

	var item Render
	item, res.err = of.GetUid(u.Uid).OkOr(fmt.Errorf(ITEM_NOT_FOUND, u.Uid)).Split()

	if res.err != nil {
		return
	}

	if u.Content.IsSomeAnd(func(c string) bool { return c == "" }) {
		res.err = fmt.Errorf(EMPTY_UPDATE_CONTENT, "code block")
		return
	}

	if code_block, ok := item.(*codeblock.CodeBlock); ok {
		// Validate the rename before mutating any field: a
		// collision previously errored after content/language
		// had already been applied (96523290.b8). Flattened
		// functionally: ContainsFunc over the siblings, with
		// Option.IsSomeAnd for the name comparison.
		if u.Name != "" {
			collided := false
			if parent, ok := of.GetUid(code_block.ParentUid()).Split(); ok {
				collided = slices.ContainsFunc(parent.Children(), func(child Render) bool {
					sibling, isCB := child.(*codeblock.CodeBlock)
					return isCB && sibling != code_block && sibling.Name().IsSomeAnd(func(n string) bool { return n == u.Name })
				})
			}
			if collided {
				res.err = fmt.Errorf(DUPLICATE_NAME, u.Name, code_block.ParentUid())
				return
			}
		}

		u.Content.Then(code_block.SetContent)

		if u.Language != "" {
			code_block.SetLanguage(u.Language)
		}

		if u.Name != "" {
			code_block.SetName(u.Name)
		}

		res.affected = append(res.affected, code_block)
	} else {
		res.err = fmt.Errorf(WRONG_TYPE, u.Uid, "CodeBlock", reflect.TypeOf(item))
	}

	return
}

type RemoveCodeBlock struct {
	Method string `json:"method" jsonschema:"enum=remove,required=true"`
	Uid    Uid    `json:"uid" jsonschema:"description=UID of the CodeBlock to remove."`
}

func (r RemoveCodeBlock) Apply(ctx context.Context) (res CodeBlockApplyResult) {
	var of *orgmcp.OrgFile
	of, res.err = orgmcp.OrgFileFromContext(ctx).Split()
	if res.err != nil {
		return
	}

	var item Render
	item, res.err = of.GetUid(r.Uid).OkOr(fmt.Errorf(ITEM_NOT_FOUND, r.Uid)).Split()

	if res.err != nil {
		return
	}

	// Type-check like update does: removing by a header/bullet UID
	// previously deleted that item (for a top-level header, the
	// entire file content) instead of erroring.
	if _, isCodeBlock := item.(*codeblock.CodeBlock); !isCodeBlock {
		res.err = fmt.Errorf(WRONG_TYPE, r.Uid, "CodeBlock", reflect.TypeOf(item))
		return
	}

	var parent Render
	parent, res.err = of.GetUid(item.ParentUid()).OkOr(fmt.Errorf(PARENT_NOT_FOUND, r.Uid)).Split()
	if res.err != nil {
		return
	}

	res.err = parent.RemoveChildren(r.Uid)

	return
}

var ManageCodeBlockTool = mcp.GenericTool[ManageCodeBlockInput]{
	Name:        "manage_codeblock",
	Description: "Add, update or remove a codeblock. A name becomes its #+NAME: line and stable uid suffix (parent_uid.name; a duplicate name under the same parent errors); unnamed blocks get a generated uid that changes on reload, so name blocks you will address later. lang is optional and only affects rendering." + batchBestEffortNote + " Check per-op errors, don't assume every op succeeded.",
	Callback: func(ctx context.Context, input ManageCodeBlockInput, options mcp.FuncOptions) (resp []any, err error) {
		path := options.ResolvePath(input.Path)

		orgFile, err := mcp.LoadOrgFile(ctx, path)
		ctx = orgFile.OrgFileToContext(ctx)
		if err != nil {
			return resp, err
		}

		affectedMap := map[Uid]Render{}

		for _, item := range input.Items {
			res := item.GetValue().Apply(ctx)

			if res.err != nil {
				// Append the message, not the error value: a raw error
				// marshals to {} over JSON (unexported fields only).
				resp = append(resp, res.err.Error())
				continue
			}

			maps.Insert(affectedMap, slice.KeyValueIter(
				res.affected,
				func(t Render) Uid { return t.Uid() },
				func(t Render) Render { return t },
			))
		}

		if !input.HideAffected && len(affectedMap) > 0 {
			if len(input.Columns) == 0 {
				input.Columns = append(input.Columns, &orgmcp.ColUidValue, &orgmcp.ColPreviewValue)
			}

			resp = append(resp, orgmcp.PrintCsv(orgmcp.RowsOf(slices.Collect(maps.Values(affectedMap))), input.Columns))
		}

		var diff string
		diff, err = mcp.WriteOrgFileToDisk(ctx, orgFile, path)

		if input.ShowDiff {
			resp = append(resp, diff)
		}

		return
	},
}
