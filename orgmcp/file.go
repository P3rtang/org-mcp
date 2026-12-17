package orgmcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/utils/itertools"
	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/reader"
	"github.com/p3rtang/org-mcp/utils/result"
	"github.com/p3rtang/org-mcp/utils/slice"

	codeblock "github.com/p3rtang/org-mcp/orgmcp/code-block"
	"github.com/p3rtang/org-mcp/orgmcp/table"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
)

const key = "orgfile"

// SearchScore is a search result: a Render item plus its relevance score.
// It implements Render by delegating to the wrapped item, so scored results
// can go through the ordinary printing path (see the SCORE column in
// print.go, which reads Score()).
type SearchScore struct {
	item  Render
	score float64
}

var _ Render = SearchScore{}

func (s SearchScore) Score() float64 {
	return s.score
}

func (s SearchScore) Uid() Uid {
	return s.item.Uid()
}

func (s SearchScore) ParentUid() Uid {
	return s.item.ParentUid()
}

func (s SearchScore) Level() int {
	return s.item.Level()
}

func (s SearchScore) IndentLevel() int {
	return s.item.IndentLevel()
}

func (s SearchScore) Location(table map[Uid]int) int {
	return s.item.Location(table)
}

func (s SearchScore) Path() string {
	return s.item.Path()
}

func (s SearchScore) Status() RenderStatus {
	return s.item.Status()
}

func (s SearchScore) CheckProgress() option.Option[Progress] {
	return s.item.CheckProgress()
}

func (s SearchScore) TagList() TagList {
	return s.item.TagList()
}

func (s SearchScore) Render(builder *strings.Builder, depth int) {
	s.item.Render(builder, depth)
}

func (s SearchScore) RenderMarkdown(builder *strings.Builder, depth int) {
	s.item.RenderMarkdown(builder, depth)
}

func (s SearchScore) Preview(length int) string {
	return s.item.Preview(length)
}

func (s SearchScore) AddChildren(children ...Render) error {
	return s.item.AddChildren(children...)
}

func (s SearchScore) SetParent(parent Render) error {
	return s.item.SetParent(parent)
}

func (s SearchScore) RemoveChildren(uids ...Uid) error {
	return s.item.RemoveChildren(uids...)
}

func (s SearchScore) Children() []Render {
	return s.item.Children()
}

func (s SearchScore) ChildrenRec(depth int) []Render {
	return s.item.ChildrenRec(depth)
}

func (s SearchScore) ChildIndentLevel() int {
	return s.item.ChildIndentLevel()
}

func (s SearchScore) Insert(index int, child Render) error {
	return s.item.Insert(index, child)
}

func (s SearchScore) Move(op MoveOperation) error {
	return s.item.Move(op)
}

type OrgFile struct {
	name     string
	children []Render

	items       map[Uid]Render
	locationMap map[Uid]int
}

// Enforce that OrgFile implements the Render interface at compile time
var _ Render = (*OrgFile)(nil)

func OrgFileFromContext(ctx context.Context) result.Result[*OrgFile] {
	if of, ok := ctx.Value(key).(*OrgFile); ok && of != nil {
		return result.Ok(of)
	}

	return result.Err[*OrgFile](fmt.Errorf("Missing `%s` in the functions context value. This is a bug please report.", key))
}

func (of *OrgFile) OrgFileToContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, key, of)
}

func OrgFileFromReader(ctx context.Context, r io.Reader) result.Result[OrgFile] {
	startTime := time.Now()

	org_file := OrgFile{
		items: map[Uid]Render{},
	}

	org_file.items[NewUid(0)] = &org_file

	peek_reader := reader.NewPeekReader(bufio.NewReader(r))

	current_line := 1

	var currentParent map[int]Render = map[int]Render{
		0: &org_file,
	}
	currentParentIdx := 1

	var currentContent map[int]Render = map[int]Render{}
	currentContentIndex := 0
	currentContentIndent := 0

	for val, err := peek_reader.PeekBytes('\n'); true; val, err = peek_reader.PeekBytes('\n') {
		if err == io.EOF {
			break
		}

		if err != nil {
			return result.Err[OrgFile](err)
		}

		if len(strings.TrimSpace(string(val))) == 0 {
			peek_reader.Discard()
			continue
		}

		switch val[0] {
		case '*':
			peek_reader.Discard()
			NewHeaderFromString(string(val), peek_reader).Then(func(h Header) {
				h.Parent = option.Some(currentParent[h.Level()-1])
				h.location = current_line
				currentParent[h.Level()-1].AddChildren(&h)
				org_file.items[h.Uid()] = &h
				current_line += 1
				currentParent[h.Level()] = &h
				currentParentIdx = h.Level()
				currentContentIndex = 0
				currentContentIndent = 0
			})
		case ' ':
			indent := len(val) - len(strings.TrimLeft(string(val), " "))
			ParseIndentedLine(peek_reader, currentParent[currentParentIdx], option.None[string]()).Then(func(r Render) {
				if currentContentIndent == 0 {
				} else if currentContentIndent < indent {
					currentContentIndent = indent
					currentContentIndex += 1
				} else if currentContentIndent > indent {
					currentContentIndent = indent
					currentContentIndex -= 1
				}
				currentContentIndent = indent

				currentContent[currentContentIndex] = r
				current_line += 1

				if currentContentIndex >= 1 {
					currentContent[currentContentIndex-1].AddChildren(r)
				} else {
					currentParent[currentParentIdx].AddChildren(r)
				}

				org_file.items[r.Uid()] = r
			})
		default:
			peek_reader.Discard()
			continue
		}
	}

	org_file.BuildLocationTable()

	peek_reader.Discard()

	elapsed := time.Since(startTime)

	if logger, ok := ctx.Value("logger").(*slog.Logger); ok {
		logger.Info(fmt.Sprintf("Finished parsing org file with %d items in %d.%dms", len(org_file.items), elapsed.Milliseconds(), elapsed.Microseconds()))
	}

	ordered := slices.Collect(maps.Values(org_file.items))

	slices.SortFunc(ordered, func(i Render, j Render) int {
		return org_file.locationMap[i.Uid()] - org_file.locationMap[j.Uid()]
	})

	fmt.Fprintf(os.Stderr, "%s", PrintTable(ordered, []Column{
		ColType,
		ColUid,
		ColStatus,
		ColPreview,
		ColProgress,
		ColScheduled,
		ColDeadline,
		ColClosed,
	}))

	return result.Ok(org_file)
}

func ParseIndentedLine(r *reader.PeekReader, parent Render, name option.Option[string]) option.Option[Render] {
	// errors have already been handled at this point
	bytes, _ := r.PeekBytes('\n')
	trimmed := strings.TrimSpace(string(bytes))
	// fmt.Fprintf(os.Stderr, "Indented: %s\n", string(bytes))

	if len(trimmed) == 0 {
		r.Discard()
		return option.Some(&PlainText{content: "", indent: 0}).Cast[Render]()
	}

	switch trimmed[0] {
	case '-':
		fallthrough
	case '*':
		return NewBulletFromReader(r).Cast[Render]()
	case '|':
		t, err := table.NewTableFromReader(r)
		if err == nil {
			// fall through to plain text
			return option.Some(&t).Cast[Render]()
		}
	case '#':
		if len(trimmed) > 1 && trimmed[1] == '+' {
			if strings.HasPrefix(trimmed[2:], "NAME: ") {
				r.Discard()
				name = option.Some(trimmed[8:])
				return ParseIndentedLine(r, parent, name)
			}

			if strings.HasPrefix(trimmed[2:], "BEGIN_SRC") {
				cb, err := codeblock.NewCodeBlockFromReader(r)
				if err != nil {
					// TODO: pass context with the ability to log
					return option.None[Render]()
				}

				name.Then(func(s string) {
					cb.SetName(s)
				})

				return option.Some(&cb).Cast[Render]()
			}

			t, err := table.NewTableFromReader(r)
			if err == nil {
				// fall through to plain text
				return option.Some(&t).Cast[Render]()
			}
		}
	}

	return NewPlainTextFromReader(r).Cast[Render]()
}

func (of *OrgFile) Name() string {
	return of.name
}

func (of *OrgFile) SetName(name string) {
	of.name = name
}

func (of *OrgFile) GenerateEmbeddings() error {
	headers := []Render{}
	contents := []string{}
	embedMap := make(map[string]embeddings.Embedding)

	for _, r := range of.items {
		builder := strings.Builder{}
		r.Render(&builder, 0)
		contents = append(contents, builder.String())
		headers = append(headers, r)
	}

	embeds, err := embeddings.Generate(contents)

	if err != nil {
		return err
	}

	if len(embeds) < len(contents) {
		return fmt.Errorf("Embedding generation did not return the required amount of rows.")
	}

	for i, header := range headers {
		embedMap[header.Uid().String()] = embeds[i]
	}

	var fileName string
	if of.name == "" {
		fileName = "embeddings.json"
	} else {
		fileName = strings.TrimSuffix(of.name, ".org") + "_embeddings.json"
	}

	embedFile, err := os.Create(fileName)
	if err != nil {
		return err
	}

	defer embedFile.Close()

	encoder := json.NewEncoder(embedFile)
	encoder.SetIndent("", "  ")

	if err := encoder.Encode(embedMap); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to encode embeddings: %v\n", err)
		return err
	}

	return nil
}

// VectorSearch returns the top_n best-matching items for query, highest
// score first, as SearchScore Renders.
func (of *OrgFile) VectorSearch(query string, top_n int) (h []Render, err error) {
	loadedEmbeddings := make(map[string]embeddings.Embedding)

	var fileName string
	if of.name == "" {
		fileName = "embeddings.json"
	} else {
		fileName = strings.TrimSuffix(of.name, ".org") + "_embeddings.json"
	}

	embedFile, err := os.Open(fileName)
	if err != nil {
		return
	}

	defer embedFile.Close()

	decoder := json.NewDecoder(embedFile)
	if err = decoder.Decode(&loadedEmbeddings); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to decode embeddings: %v\n", err)
		return
	}

	query_embed, err := embeddings.Generate([]string{query})
	if err != nil {
		return
	}

	scores := []SearchScore{}
	for uid, embed := range loadedEmbeddings {
		scores = append(scores, SearchScore{
			item:  of.items[NewUid(uid)],
			score: embeddings.Similarity(query_embed[0][:], embed[:]),
		})
	}

	sort.Slice(scores, func(i, j int) bool {
		return scores[i].score > scores[j].score
	})

	if top_n > len(scores) {
		top_n = len(scores)
	}
	if top_n < 0 {
		top_n = 0
	}

	h = slice.Map(scores[:top_n], func(s SearchScore) Render {
		return s
	})

	return
}

func (of *OrgFile) Render(builder *strings.Builder, depth int) {
	if depth == 0 {
		return
	}

	var headers []Render
	var content []Render

	for _, child := range of.children {
		if _, ok := child.(*Header); ok {
			headers = append(headers, child)
		} else {
			content = append(content, child)
		}
	}

	for _, child := range content {
		child.Render(builder, depth-1)
	}

	for _, child := range headers {
		child.Render(builder, depth-1)
	}
}

func (of *OrgFile) Location(_ map[Uid]int) int {
	return 0
}

func (of *OrgFile) CheckProgress() option.Option[Progress] {
	return option.None[Progress]()
}

func (of *OrgFile) IndentLevel() int {
	return 0
}

func (of *OrgFile) ChildIndentLevel() int {
	return 0
}

func (of *OrgFile) Level() int {
	return 0
}

func (of *OrgFile) Children() []Render {
	return of.children
}

func (of *OrgFile) ChildrenRec(depth int) []Render {
	children := []Render{}

	if depth == 0 {
		return children
	}

	for _, child := range of.Children() {
		children = append(children, child)
		children = append(children, child.ChildrenRec(depth-1)...)
	}

	return children
}

func (of *OrgFile) AddChildren(r ...Render) error {
	for _, child := range r {
		child.SetParent(of)
	}

	of.children = append(of.children, r...)

	return nil
}

func (of *OrgFile) SetParent(render Render) error {
	return errors.New("OrgFile cannot have a parent")
}

func (of *OrgFile) RemoveChildren(uids ...Uid) error {
	of.children = slice.Filter(of.children, func(r Render) bool {
		return !slices.Contains(uids, r.Uid())
	})

	return nil
}

func (of *OrgFile) GetUid(uid Uid) option.Option[Render] {
	if uid == NewUid(0) || uid == NewUid("root") {
		return option.Some[Render](of)
	}

	if child, found := of.items[uid]; found {
		return option.Some(child)
	}

	return option.None[Render]()
}

func (of *OrgFile) ParentUid() Uid {
	return NewUid(0)
}

func (of *OrgFile) GetTag(tag string) option.Option[*Header] {
	return itertools.Find(
		maps.Values(of.items),
		func(r Render) bool {
			header, ok := r.(*Header)
			if !ok {
				return false
			}

			return header.Tags.Map(func(t TagList) bool {
				return slices.Contains(t, tag)
			}).UnwrapOr(false)
		},
	).Map(func(r Render) *Header { return r.(*Header) })
}

func (of *OrgFile) GetHeaderByStatus(status RenderStatus) []*Header {
	headers := []*Header{}

	for _, child := range of.items {
		if header, ok := child.(*Header); ok && header.Status() == status {
			headers = append(headers, header)
		}
	}

	return headers
}

type StatusReport struct {
	Count int   `json:"count"`
	Ids   []Uid `json:"ids"`
}

func (of *OrgFile) GetStatusOverview() map[RenderStatus]StatusReport {
	overview := make(map[RenderStatus]StatusReport)

	for _, child := range of.items {
		if header, ok := child.(*Header); ok {
			if header.Status() != RenderStatus(None) {
				if _, exists := overview[header.Status()]; !exists {
					overview[header.Status()] = StatusReport{Count: 0, Ids: []Uid{}}
				}

				overview[header.Status()] = StatusReport{
					Count: overview[header.Status()].Count + 1,
					Ids:   append(overview[header.Status()].Ids, header.Uid()),
				}
			}
		}
	}

	return overview
}

func (of *OrgFile) GetTagOverview() map[string]int {
	tagMap := make(map[string]int)

	for _, child := range of.items {
		for _, item := range child.TagList() {
			tagMap[item] += 1
		}
	}

	return tagMap
}

func (of *OrgFile) Uid() Uid {
	return NewUid(0)
}

func GetByType[T Render](of *OrgFile) map[Uid]T {
	mapping := make(map[Uid]T)

	for uid, r := range of.items {
		if item, ok := r.(T); ok {
			mapping[uid] = item
		}
	}

	return mapping
}

func GetHeaderRec(header *Header, predicate func(*Header) bool, headers []*Header) []*Header {
	if predicate(header) {
		headers = append(headers, header)
		return headers
	}

	for _, child := range header.children {
		if header, ok := child.(*Header); ok {
			headers = GetHeaderRec(header, predicate, headers)
		}
	}

	return headers
}

func (of *OrgFile) BuildLocationTable() *map[Uid]int {
	location_table := make(map[Uid]int)

	for _, r := range of.items {
		location_table[r.Uid()] = r.Location(location_table)
	}

	of.locationMap = location_table

	return &of.locationMap
}

func (of *OrgFile) GetLocationTable() *map[Uid]int {
	return &of.locationMap
}

func (of *OrgFile) Status() RenderStatus {
	return ""
}

func (of *OrgFile) TagList() (list TagList) {
	return
}

func (of *OrgFile) Preview(_ int) string {
	return ""
}

func (of *OrgFile) Path() string {
	return ""
}
