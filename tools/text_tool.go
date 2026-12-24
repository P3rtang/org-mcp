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
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/itertools"
	"github.com/p3rtang/org-mcp/utils/option"
)

type TextInputSchema struct {
	Texts        []mcp.OneOf[*TextInputUnion] `json:"texts" jsonschema:"description=The list of text modifications to perform"`
	Path         string                       `json:"path,omitempty" jsonschema:"description=Org or Markdown file to modify (default ./.tasks.org).,required=false"`
	ShowDiff     bool                         `json:"show_diff,omitempty" jsonschema:"description=Return the diff of changes made.,default=false"`
	ShowAffected option.Option[bool]          `json:"show_affected,omitempty" jsonschema:"description=Include affected items (and children) in response.,default=true,required=false"`
	Columns      []*orgmcp.Column             `json:"columns,omitempty" jsonschema:"description=Output columns; default [UID; PREVIEW]."`
}

type TextInputUnion struct {
	tag string

	Add    TextInputAdd
	Update TextInputUpdate
	Remove TextInputRemove
}

func NewTextInputUnion[T TextInputAdd | TextInputUpdate | TextInputRemove](input T) *TextInputUnion {
	switch any(input).(type) {
	case TextInputAdd:
		return &TextInputUnion{
			tag: "add",
			Add: any(input).(TextInputAdd),
		}
	case TextInputUpdate:
		return &TextInputUnion{
			tag:    "update",
			Update: any(input).(TextInputUpdate),
		}
	case TextInputRemove:
		return &TextInputUnion{
			tag:    "remove",
			Remove: any(input).(TextInputRemove),
		}
	default:
		panic(fmt.Sprintf("unsupported type for TextInputUnion: %s", reflect.TypeOf(input)))
	}
}

func NewTextInputUnionUpdate(update TextInputUpdate) TextInputUnion {
	return TextInputUnion{
		tag:    "update",
		Update: update,
	}
}

func NewTextInputUnionRemove(remove TextInputRemove) TextInputUnion {
	return TextInputUnion{
		tag:    "remove",
		Remove: remove,
	}
}

func (t *TextInputUnion) Value() any {
	switch t.tag {
	case "add":
		return t.Add
	case "update":
		return t.Update
	default:
		return nil
	}
}

func (t *TextInputUnion) Tag() string {
	return t.tag
}

func (t *TextInputUnion) FromJSON(data []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	switch raw["method"] {
	case "add":
		fallthrough
	case nil:
		t.tag = "add"
		return json.Unmarshal(data, &t.Add)
	case "update":
		t.tag = "update"
		return json.Unmarshal(data, &t.Update)
	case "remove":
		t.tag = "remove"
		return json.Unmarshal(data, &t.Remove)
	default:
		return fmt.Errorf("invalid method: %s", raw["method"])
	}
}

type TextInputAdd struct {
	Method  string `json:"method" jsonschema:"description=Add new text content under the specified parent element.,enum=add"`
	Parent  string `json:"parent" jsonschema:"description=Parent uid (header or bullet) to add text under."`
	Content string `json:"content" jsonschema:"description=Text to add; newlines split into one element per line."`
}

func (t *TextInputAdd) Apply(ctx context.Context, of *orgmcp.OrgFile) (res ApplyResult) {
	res.affectedItems = make(map[Uid]Render)

	if t.Content == "" {
		res.err = fmt.Errorf(EMPTY_CONTENT, "text element")
		return
	}

	parentUid, ok := of.GetUid(NewUid(t.Parent)).Split()

	if !ok {
		res.err = fmt.Errorf("Parent uid %s not found.", t.Parent)
		return
	}

	for c := range strings.SplitSeq(t.Content, "\n") {
		newPlainText := orgmcp.NewPlainText(c)
		// Propagate: ignoring this reported a phantom success when the
		// parent cannot hold text (table, plain text).
		if res.err = parentUid.AddChildren(&newPlainText); res.err != nil {
			return
		}

		res.affectedItems[newPlainText.Uid()] = &newPlainText
	}

	return
}

type TextInputUpdate struct {
	Uid    string `json:"uid" jsonschema:"description=The UID of the element to modify or remove."`
	Method string `json:"method" jsonschema:"description=Update the content of a text element.,enum=update"`
	// Content is Option so omitted (None, keep unchanged) is
	// distinguishable from an explicit "" (Some, an error).
	Content option.Option[string] `json:"content,omitempty" jsonschema:"description=The new content of the text element; omit to keep unchanged; explicit empty string is an error."`
}

func (t *TextInputUpdate) Apply(ctx context.Context, of *orgmcp.OrgFile) (res ApplyResult) {
	res.affectedItems = make(map[Uid]Render)
	selected, ok := of.GetUid(NewUid(t.Uid)).Split()

	if !ok {
		res.err = fmt.Errorf("Item with uid %s not found in %s.", t.Uid, of.Name())
		return
	}
	if content, ok := t.Content.Split(); ok {
		if content == "" {
			res.err = fmt.Errorf(EMPTY_UPDATE_CONTENT, "text element")
			return
		}
		if strings.Contains(content, "\n") {
			res.err = fmt.Errorf("Content with newlines is not allowed for the update method, these will be replaced with spaces. If you want to add content with newlines you should use the 'add' method to add new text elements for each line of text.")
			t.Content = option.Some(strings.ReplaceAll(content, "\n", " "))
		}
	}

	if plain, ok := selected.(*orgmcp.PlainText); ok {
		// Omitted content keeps the existing text, like the
		// other update tools; previously it silently cleared the
		// element to a blank line.
		t.Content.Then(plain.SetContent)
		res.affectedItems[plain.Uid()] = plain
	} else {
		res.err = fmt.Errorf(ITEM_NOT_OF_TYPE, t.Uid, "plain text element")
	}

	return
}

type TextInputRemove struct {
	Uid    string `json:"uid" jsonschema:"description=The UID of the element to modify or remove."`
	Method string `json:"method" jsonschema:"description=Remove the text element.,enum=remove"`
}

func (t *TextInputRemove) Apply(ctx context.Context, of *orgmcp.OrgFile) (res ApplyResult) {
	res.affectedItems = make(map[Uid]Render)
	selected, ok := of.GetUid(NewUid(t.Uid)).Split()

	if !ok {
		res.err = fmt.Errorf("Item with uid %s not found in %s.", t.Uid, of.Name())
		return
	}

	// Type-check: removing by a header/bullet UID previously
	// deleted that item instead of erroring.
	if _, isText := selected.(*orgmcp.PlainText); !isText {
		res.err = fmt.Errorf(ITEM_NOT_OF_TYPE, t.Uid, "plain text element")
		return
	}

	p_uid := selected.ParentUid()
	if parent, ok := of.GetUid(p_uid).Split(); ok {
		parent.RemoveChildren(selected.Uid())
		res.affectedItems[p_uid] = parent
	} else {
		res.err = fmt.Errorf("Parent with uid %s not found for item with uid %s", p_uid, t.Uid)
	}

	return
}

var TextTool = mcp.GenericTool[TextInputSchema]{
	Name:        "manage_text",
	Description: "Add, update or remove plain-text content (unstructured text directly under a header or bullet; prefer bullets for structured content). add takes a parent (header or bullet uid) and content (newlines split into multiple text elements); update/remove address an element by uid. Text uid = parent_uid + '.t' + index among ALL of the parent's children — positional like bullet uids, so it shifts when siblings are inserted/removed: re-query after structural changes. show_diff returns the file diff of the change." + batchBestEffortNote + " Check per-op errors and affected_count, don't assume every op succeeded." + batchSnapshotNote,
	Callback: func(ctx context.Context, input TextInputSchema, options mcp.FuncOptions) (resp []any, err error) {
		path := options.ResolvePath(input.Path)

		orgFile, err := mcp.LoadOrgFile(ctx, path)
		if err != nil {
			return
		}

		affectedCount := 0
		affectedItems := map[Uid]Render{}

		for _, mt := range input.Texts {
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

			// Same default as the other manage tools; without it
			// the affected chunk was blank lines only and callers
			// never learned the new/edited UID.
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
