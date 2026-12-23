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

type BulletInput struct {
	Bullets      []mcp.OneOf[*BulletInputUnion] `json:"bullets" jsonschema:"description=List of bullet point operations to perform."`
	Path         string                         `json:"path,omitempty" jsonschema:"description=Optional Org/Markdown file path; defaults to ./.tasks.org."`
	ShowDiff     bool                           `json:"show_diff,omitempty" jsonschema:"description=Return the diff of changes made.,default=false"`
	ShowAffected option.Option[bool]            `json:"show_affected,omitempty" jsonschema:"description=Include affected items (and children) in response.,default=true"`
	Columns      []*orgmcp.Column               `json:"columns,omitempty" jsonschema:"description=Output columns; default [UID; PREVIEW]."`
}

type BulletInputUnion struct {
	tag string

	Add    BulletInputAdd
	Update BulletInputUpdate
	Remove BulletInputRemove
}

func (b *BulletInputUnion) Value() any {
	switch b.tag {
	case "add":
		return b.Add
	case "update":
		return b.Update
	case "remove":
		return b.Remove
	default:
		return nil
	}
}

func (b *BulletInputUnion) Tag() string {
	return b.tag
}

func (b *BulletInputUnion) FromJSON(data []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	switch raw["method"] {
	case "add":
		b.tag = "add"
		return json.Unmarshal(data, &b.Add)
	case "update":
		b.tag = "update"
		return json.Unmarshal(data, &b.Update)
	case "remove":
		b.tag = "remove"
		return json.Unmarshal(data, &b.Remove)
	default:
		return errors.New("invalid method; must be 'add', 'update' or 'remove'")
	}
}

type BulletInputAdd struct {
	Method   string `json:"method" jsonschema:"description=The action to perform on the bullet point.,enum=add,required=true"`
	Parent   string `json:"parent" jsonschema:"description=UID of the parent header or bullet under which to add the new bullet point."`
	Content  string `json:"content" jsonschema:"description=Text content of the new bullet point."`
	Checkbox string `json:"checkbox,omitempty" jsonschema:"description=Checkbox status for the new bullet.,enum=None;Unchecked;Checked"`
	Status   string `json:"status,omitempty" jsonschema:"description=Alias for checkbox; ignored if checkbox set.,enum=None;Unchecked;Checked"`
}

// resolveCheckbox maps the checkbox/status alias pair to a
// BulletStatus. It runs BEFORE NewBullet (which immediately
// registers the bullet with its parent): validating after creation
// reported an error but still inserted the bullet.
func resolveCheckbox(checkbox, status string) (orgmcp.BulletStatus, error) {
	if checkbox == "" && status == "" {
		return orgmcp.NoCheck, nil
	}
	s := status
	if checkbox != "" {
		s = checkbox
	}
	switch strings.ToLower(s) {
	case "none":
		return orgmcp.NoCheck, nil
	case "unchecked":
		return orgmcp.Unchecked, nil
	case "checked":
		return orgmcp.Checked, nil
	default:
		return orgmcp.NoCheck, fmt.Errorf(INVALID_CHECKBOX, s)
	}
}

func (b *BulletInputAdd) Apply(ctx context.Context, of *orgmcp.OrgFile) (res ApplyResult) {
	res.affectedItems = make(map[Uid]Render)

	if b.Content == "" {
		res.err = fmt.Errorf(EMPTY_CONTENT, "bullet")
		return
	}
	if strings.Contains(b.Content, "\n") {
		res.err = fmt.Errorf(MULTILINE_CONTENT, "Bullet")
		return
	}
	checkboxStatus, err := resolveCheckbox(b.Checkbox, b.Status)
	if err != nil {
		res.err = err
		return
	}

	parent, ok := of.GetUid(NewUid(b.Parent)).Split()
	if !ok {
		res.err = fmt.Errorf("Parent uid %s not found, skipping addition.", b.Parent)
		return
	}

	// NewBullet registers itself with the parent and ignores
	// AddChildren errors, so validate here: only headers, bullets and
	// the file root can hold bullets. (Tables/plain text reported a
	// phantom success before — the bullet was parented but never
	// attached anywhere it would render.)
	switch parent.(type) {
	case *orgmcp.Header, *orgmcp.Bullet, *orgmcp.OrgFile:
	default:
		res.err = fmt.Errorf("Parent uid %s is a %T, which cannot contain bullets; parent must be a header, a bullet, or the file root (uid 0).", b.Parent, parent)
		return
	}

	bullet := orgmcp.NewBullet(parent, checkboxStatus)

	bullet.SetContent(b.Content)

	res.affectedItems[bullet.Uid()] = bullet

	return
}

type BulletInputUpdate struct {
	Method string `json:"method" jsonschema:"description=The action to perform on the bullet point.,enum=update,required=true"`
	Uid    string `json:"uid" jsonschema:"description=UID of the bullet point to modify.,required=true"`
	// Content is Option so omitted (None, keep unchanged) is
	// distinguishable from an explicit "" (Some, an error).
	Content  option.Option[string] `json:"content,omitempty" jsonschema:"description=Text content of the bullet; omit to keep unchanged; explicit empty string is an error."`
	Checkbox string                `json:"checkbox,omitempty" jsonschema:"description=Checkbox status for the bullet.,enum=None;Unchecked;Checked"`
	Status   string                `json:"status,omitempty" jsonschema:"description=Alias for checkbox; ignored if checkbox set.,enum=None;Unchecked;Checked"`
}

func (b *BulletInputUpdate) Apply(ctx context.Context, of *orgmcp.OrgFile) (res ApplyResult) {
	res.affectedItems = make(map[Uid]Render)

	selected, ok := of.GetUid(NewUid(b.Uid)).Split()
	if !ok {
		res.err = fmt.Errorf("Uid %s not found", b.Uid)
		return
	}

	bullet, ok := selected.(*orgmcp.Bullet)
	if !ok {
		res.err = fmt.Errorf(ITEM_NOT_OF_TYPE, b.Uid, "bullet")
		return
	}

	if content, ok := b.Content.Split(); ok {
		if content == "" {
			res.err = fmt.Errorf(EMPTY_UPDATE_CONTENT, "bullet")
			return
		}
		if strings.Contains(content, "\n") {
			res.err = fmt.Errorf(MULTILINE_CONTENT, "Bullet")
			return
		}
	}
	// Validate before mutating anything: previously a bad checkbox
	// value errored after the content had already been changed.
	checkboxSet := b.Checkbox != "" || b.Status != ""
	var checkboxStatus orgmcp.BulletStatus
	if checkboxSet {
		var err error
		if checkboxStatus, err = resolveCheckbox(b.Checkbox, b.Status); err != nil {
			res.err = err
			return
		}
	}

	b.Content.Then(func(content string) {
		bullet.SetContent(content)
	})

	if checkboxSet {
		bullet.SetCheckbox(checkboxStatus)
	}

	res.affectedItems[bullet.Uid()] = bullet

	return
}

type BulletInputRemove struct {
	Method string `json:"method" jsonschema:"description=The action to perform on the bullet point.,enum=remove,required=true"`
	Uid    string `json:"uid" jsonschema:"description=UID of the bullet point to remove."`
}

func (b *BulletInputRemove) Apply(ctx context.Context, of *orgmcp.OrgFile) (res ApplyResult) {
	res.affectedItems = make(map[Uid]Render)

	selected, ok := of.GetUid(NewUid(b.Uid)).Split()
	if !ok {
		res.err = fmt.Errorf("Uid %s not found", b.Uid)
		return
	}

	// Type-check: removing by a header/text UID previously deleted
	// that item (or, after index shifts, whatever now sat at the
	// positional UID) instead of erroring.
	if _, isBullet := selected.(*orgmcp.Bullet); !isBullet {
		res.err = fmt.Errorf(ITEM_NOT_OF_TYPE, b.Uid, "bullet")
		return
	}

	header, ok := of.GetUid(selected.ParentUid()).Split()
	if !ok {
		res.err = fmt.Errorf("Parent header for bullet with UID %s not found, skipping removal.", b.Uid)
		return
	}

	header.RemoveChildren(NewUid(b.Uid))

	res.affectedItems[header.Uid()] = header

	return
}

var BulletTool = mcp.GenericTool[BulletInput]{
	Name:        "manage_bullet",
	Description: "Add, remove or update bullet points under a header/bullet. Bullet uid = parent_uid + '.b' + index, where index is the bullet's position among ALL of the parent's children (0-based; sub-bullets nest, e.g. parent.b0.b1). IMPORTANT: these UIDs are positional and unstable — inserting/removing siblings shifts indices, so a uid from an earlier response may then point at a different bullet or nothing." + batchBestEffortNote + " Check per-op errors and affected_count, don't assume every op succeeded." + batchSnapshotNote + " Remove bottom-up across calls to keep later uids valid.",
	Callback:    bulletFunc,
}

func bulletFunc(ctx context.Context, input BulletInput, options mcp.FuncOptions) (resp []any, err error) {
	path := options.ResolvePath(input.Path)

	orgFile, err := mcp.LoadOrgFile(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("error loading org file: %v", err)
	}

	affectedCount := 0
	affectedItems := map[Uid]Render{}

	for _, mt := range input.Bullets {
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
			// Append the message, not the error value: a raw error
			// marshals to {} over JSON (unexported fields only).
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
}
