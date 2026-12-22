package orgmcp

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// SearchScore is a scored search hit: the real item (concrete type intact,
// e.g. *Header) plus its relevance score. The score is an annotation about
// the hit, not a property of the item, so it travels next to the item
// (see Row in print.go) rather than wrapping it — printing a wrapper would
// make type-based columns (TYPE, SCHEDULED, LANGUAGE) see the wrapper
// instead of the item.
type SearchScore struct {
	item  Render
	score float64
}

// Item returns the scored item itself, with its concrete type unchanged.
func (s SearchScore) Item() Render {
	return s.item
}

func (s SearchScore) Score() float64 {
	return s.score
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

func OrgFileFromReader(ctx context.Context, r io.Reader) result.Result[*OrgFile] {
	startTime := time.Now()

	// The OrgFile is built and returned as a single pointer instance:
	// items' parent chains reference this root, so returning a copy
	// would let later mutations (SetName, AddChildren) diverge from
	// the root the items actually point to.
	org_file := &OrgFile{
		items: map[Uid]Render{},
	}

	org_file.items[NewUid(0)] = org_file

	peek_reader := reader.NewPeekReader(bufio.NewReader(r))

	current_line := 1

	var currentParent map[int]Render = map[int]Render{
		0: org_file,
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
			return result.Err[*OrgFile](err)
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
		case ' ', '-', '|':
			// Indented content lines, plus flush-left bullet/table
			// lines (indent 0): previously flush-left lines hit the
			// default branch and were silently discarded (and lost
			// on the next rewrite).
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

	return result.Ok(org_file)
}

func ParseIndentedLine(r *reader.PeekReader, parent Render, name option.Option[string]) option.Option[Render] {
	// errors have already been handled at this point
	bytes, _ := r.PeekBytes('\n')
	trimmed := strings.TrimSpace(string(bytes))
	// fmt.Fprintf(os.Stderr, "Indented: %s\n", string(bytes))

	// A #+NAME: captured by an enclosing call names the following block,
	// table or codeblock alike. (Codeblocks apply it at their own return
	// site below; tables need the same treatment or they fall back to a
	// random uid.)
	applyName := func(item Render) {
		if name.IsSome() {
			if tbl, ok := item.(*table.Table); ok {
				tbl.SetName(name.Unwrap())
			}
		}
	}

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
			applyName(&t)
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
				applyName(&t)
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

// EmbeddingStats reports what a GenerateEmbeddings run did: how many items
// there are in total, how many reused their previously computed vector, and
// how many were freshly embedded.
type EmbeddingStats struct {
	Total     int
	Reused    int
	Generated int
}

// embeddingHashes is the sidecar written next to the embeddings file: the
// SHA-256 of each item's rendered content, plus the model/endpoint the
// vectors came from. It lets regeneration reuse vectors for unchanged items
// (and invalidates the cache wholesale when the model or endpoint changes).
type embeddingHashes struct {
	Model     string            `json:"model"`
	OllamaURL string            `json:"ollama_url"`
	Hashes    map[string]string `json:"hashes"`
}

// hashContent is the SHA-256 hex digest of rendered item content.
func hashContent(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// ItemContentHash hashes an item's rendered content. Persistence
// layers outside this package (e.g. the SQLite index) use it to
// detect content changes without rendering items themselves.
func ItemContentHash(r Render) string {
	builder := strings.Builder{}
	r.Render(&builder, 0)
	return hashContent(builder.String())
}

// RenderedContent renders an item exactly as embedding generation
// and hashing see it.
func RenderedContent(r Render) string {
	builder := strings.Builder{}
	r.Render(&builder, 0)
	return builder.String()
}

// ItemSnapshot is one item of an OrgFile with its document location,
// for persistence layers that index items without access to the
// OrgFile's private maps.
type ItemSnapshot struct {
	Item     Render
	Location int
}

// ItemSnapshots returns every non-root item with its document
// location, in no particular order.
func (of *OrgFile) ItemSnapshots() []ItemSnapshot {
	snapshots := []ItemSnapshot{}
	for uid, item := range of.items {
		if uid.String() == "0" || item == nil {
			continue
		}
		snapshots = append(snapshots, ItemSnapshot{Item: item, Location: of.locationMap[uid]})
	}
	return snapshots
}

// GenerateEmbeddings embeds every top-level item whose rendered content
// changed since the previous generation (unchanged items reuse their stored
// vector) and writes the resulting map to the sibling
// <name>_embeddings.json file that VectorSearch reads, plus the hash
// sidecar. Embedding every item in one request is slow on large files and
// can exceed harness tool-call timeouts; incremental regeneration keeps
// repeat runs after small edits fast, while a first generation (or a model
// switch, which invalidates the cache) still embeds everything.
func (of *OrgFile) GenerateEmbeddings() (EmbeddingStats, error) {
	stats := EmbeddingStats{}

	var fileName, hashesFileName string
	if of.name == "" {
		fileName = "embeddings.json"
		hashesFileName = "embeddings.hashes.json"
	} else {
		fileName = strings.TrimSuffix(of.name, ".org") + "_embeddings.json"
		hashesFileName = strings.TrimSuffix(of.name, ".org") + "_embeddings.hashes.json"
	}

	currentHashes := make(map[string]string)
	contents := make(map[string]string)
	for _, r := range of.items {
		uid := r.Uid().String()
		if uid == "0" {
			// The OrgFile root is not a searchable item; embedding it
			// pollutes results with an empty row ranked by noise.
			continue
		}
		builder := strings.Builder{}
		r.Render(&builder, 0)
		content := builder.String()
		contents[uid] = content
		currentHashes[uid] = hashContent(content)
	}
	stats.Total = len(contents)

	// Load the previous generation, if any, and trust it only when the
	// sidecar matches the current model/endpoint.
	cachedVectors := make(map[string]embeddings.Embedding)
	cachedHashes := make(map[string]string)
	if raw, err := os.ReadFile(hashesFileName); err == nil {
		var sidecar embeddingHashes
		if json.Unmarshal(raw, &sidecar) == nil &&
			sidecar.Model == embeddings.Model() &&
			sidecar.OllamaURL == embeddings.BaseURL() {
			if rawVectors, err := os.ReadFile(fileName); err == nil {
				if json.Unmarshal(rawVectors, &cachedVectors) == nil {
					cachedHashes = sidecar.Hashes
				}
			}
		}
	}

	embedMap := make(map[string]embeddings.Embedding, len(contents))
	var toGenerateUIDs []string
	var toGenerateContents []string
	for uid, hash := range currentHashes {
		if vector, ok := cachedVectors[uid]; ok && cachedHashes[uid] == hash {
			embedMap[uid] = vector
			stats.Reused++
		} else {
			toGenerateUIDs = append(toGenerateUIDs, uid)
			toGenerateContents = append(toGenerateContents, contents[uid])
		}
	}

	if len(toGenerateContents) > 0 {
		embeds, err := embeddings.Generate(toGenerateContents)
		if err != nil {
			return stats, err
		}
		if len(embeds) < len(toGenerateContents) {
			return stats, fmt.Errorf("Embedding generation did not return the required amount of rows.")
		}
		for i, uid := range toGenerateUIDs {
			embedMap[uid] = embeds[i]
		}
		stats.Generated = len(toGenerateContents)
	}

	if err := writeJSONFile(fileName, embedMap); err != nil {
		return stats, err
	}
	sidecar := embeddingHashes{
		Model:     embeddings.Model(),
		OllamaURL: embeddings.BaseURL(),
		Hashes:    currentHashes,
	}
	if err := writeJSONFile(hashesFileName, sidecar); err != nil {
		return stats, err
	}

	return stats, nil
}

func writeJSONFile(fileName string, value any) error {
	file, err := os.Create(fileName)
	if err != nil {
		return err
	}
	defer file.Close()

	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")

	if err := encoder.Encode(value); err != nil {
		fmt.Fprintf(os.Stderr, "Failed to encode %s: %v\n", fileName, err)
		return err
	}

	return nil
}

// EmbeddingsFileName is the sibling embeddings file VectorSearch reads.
func (of *OrgFile) EmbeddingsFileName() string {
	if of.name == "" {
		return "embeddings.json"
	}
	return strings.TrimSuffix(of.name, ".org") + "_embeddings.json"
}

// LoadEmbeddings reads this file's sibling embeddings JSON.
func (of *OrgFile) LoadEmbeddings() (map[string]embeddings.Embedding, error) {
	fileName := of.EmbeddingsFileName()
	embedFile, err := os.Open(fileName)
	if err != nil {
		return nil, fmt.Errorf("embeddings file %s not found; call regenerate_embeddings (or run `org-mcp embed`) to create it: %w", fileName, err)
	}
	defer embedFile.Close()

	loadedEmbeddings := make(map[string]embeddings.Embedding)
	decoder := json.NewDecoder(embedFile)
	if err := decoder.Decode(&loadedEmbeddings); err != nil {
		return nil, fmt.Errorf("failed to decode embeddings file %s: %w", fileName, err)
	}

	return loadedEmbeddings, nil
}

// ScoreEmbeddings scores every embedding whose uid still exists in this
// file against queryEmbed. Embeddings left over from deleted items and
// vectors from a different model (dimension mismatch) are skipped rather
// than scored against a nil or truncated item.
func (of *OrgFile) ScoreEmbeddings(queryEmbed embeddings.Embedding, loaded map[string]embeddings.Embedding) []SearchScore {
	scores := []SearchScore{}
	for uid, embed := range loaded {
		if uid == "0" {
			// Legacy embeddings files may contain the root; never surface it.
			continue
		}
		item, ok := of.items[NewUid(uid)]
		if !ok || item == nil || len(embed) != len(queryEmbed) {
			continue
		}
		scores = append(scores, SearchScore{
			item:  item,
			score: embeddings.Similarity(queryEmbed, embed),
		})
	}

	return scores
}

// SortSearchScores orders hits by relevance, highest score first.
func SortSearchScores(scores []SearchScore) {
	sort.SliceStable(scores, func(i, j int) bool {
		return scores[i].score > scores[j].score
	})
}

// VectorSearch returns the top_n best-matching items for query, highest
// score first. The embeddings file is loaded before the query is embedded,
// so a missing embeddings file errors without an embedding request.
func (of *OrgFile) VectorSearch(query string, top_n int) ([]SearchScore, error) {
	loadedEmbeddings, err := of.LoadEmbeddings()
	if err != nil {
		return nil, err
	}

	query_embed, err := embeddings.Generate([]string{query})
	if err != nil {
		return nil, err
	}

	scores := of.ScoreEmbeddings(query_embed[0], loadedEmbeddings)
	SortSearchScores(scores)

	if top_n > len(scores) {
		top_n = len(scores)
	}
	if top_n < 0 {
		top_n = 0
	}

	return scores[:top_n], nil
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

// File is the OrgFile root's own load path; every other item's File()
// walks its parent chain up to here.
func (of *OrgFile) TypeName() string { return "file" }

func (of *OrgFile) File() string {
	return of.name
}
