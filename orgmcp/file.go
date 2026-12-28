package orgmcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/p3rtang/org-mcp/embeddings"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/itertools"
	"github.com/p3rtang/org-mcp/utils/option"
	"github.com/p3rtang/org-mcp/utils/result"
	"github.com/p3rtang/org-mcp/utils/slice"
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
	fileType FileType
	project  string
	children []Render

	items       map[Uid]Render
	locationMap map[Uid]int
	lines       map[Render]int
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
	return OrgFileFromParser(ctx, NewOrgParser(), r)
}

func (of *OrgFile) Name() string {
	return of.name
}

func (of *OrgFile) SetName(name string) {
	of.name = name
}

func (of *OrgFile) FileType() FileType {
	return of.fileType
}

func (of *OrgFile) SetFileType(fileType FileType) {
	of.fileType = fileType
}

func (of *OrgFile) Project() string {
	return of.project
}

func (of *OrgFile) SetProject(project string) {
	of.project = project
}

func (of *OrgFile) MarkdownChildIndent() int { return 0 }

// SourceLine returns the 1-based source line where item begins, or 0 when the
// line was not recorded (e.g. an item built programmatically).
func (of *OrgFile) SourceLine(item Render) int {
	if of == nil || item == nil {
		return 0
	}
	return of.lines[item]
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

// embeddingParent returns an item's parent when its concrete type exposes
// one, without widening the Render interface (leaf packages and tests
// still satisfy Render without having to know about embedding context).
type embeddingParent interface {
	ParentRender() Render
}

func parentRender(r Render) Render {
	parented, ok := r.(embeddingParent)
	if !ok {
		return nil
	}
	return parented.ParentRender()
}

// ancestorHeaderPath returns the ancestor header titles from root to
// immediate parent, joined as a breadcrumb ("Root / Parent"). OrgFile is
// not a header and stops the walk; bullet ancestors contribute through
// their enclosing headers.
func ancestorHeaderPath(r Render) string {
	titles := []string{}
	seen := map[Render]bool{}
	for parent := parentRender(r); parent != nil && !seen[parent]; parent = parentRender(parent) {
		seen[parent] = true
		header, ok := parent.(*Header)
		if !ok {
			continue
		}
		if title := strings.TrimSpace(header.Content); title != "" {
			titles = append(titles, title)
		}
	}
	if len(titles) == 0 {
		return ""
	}
	slices.Reverse(titles)
	return strings.Join(titles, " / ")
}

func embeddingPathPrefix(r Render) string {
	path := ancestorHeaderPath(r)
	if path == "" {
		return ""
	}
	return "Path: " + path + "\n"
}

// ItemEmbeddingContent renders an item's own content with its ancestor
// header breadcrumb prepended, so child items retain section context in
// the embedding vector (e.g. "Parsing" under "Headers").
func ItemEmbeddingContent(r Render) string {
	return embeddingPathPrefix(r) + RenderedContent(r)
}

// ItemContentHash hashes an item's own rendered content (see
// RenderedContent). Persistence layers outside this package
// (e.g. the SQLite index) use it to detect content changes
// without rendering items themselves.
func ItemContentHash(r Render) string {
	return hashContent(RenderedContent(r))
}

// EmbeddingItemContentHash hashes an item's embedding content (own
// rendered content plus ancestor header breadcrumb), for the item-method
// embedding row and its staleness checks.
func EmbeddingItemContentHash(r Render) string {
	return hashContent(ItemEmbeddingContent(r))
}

// Depth1ContentHash hashes an item's depth-1 embedding content
// (see Depth1Content), for the separate depth1-method embedding
// row.
func Depth1ContentHash(r Render) string {
	return hashContent(Depth1Content(r))
}

// EmbeddingText returns the text a reranker should judge for an item:
// its depth1 context content when it has children, otherwise its own
// path-prefixed embedding content.
func EmbeddingText(r Render) string {
	if len(r.Children()) > 0 {
		return Depth1Content(r)
	}
	return ItemEmbeddingContent(r)
}

// RenderedContent renders an item's own content in its owning file's
// source format: Org syntax for Org files and Markdown syntax for
// Markdown files. Persistence and printing paths use this so Markdown
// items are never stored or printed as Org syntax.
func RenderedContent(r Render) string {
	builder := strings.Builder{}
	if r.FileType() == MarkdownFileType {
		r.RenderMarkdown(&builder, 0)
	} else {
		r.Render(&builder, 0)
	}
	return builder.String()
}

// Depth1Content renders an item's depth-1 embedding content: its
// ancestor header breadcrumb plus its own rendered line and direct
// children's own content, so the depth1-method embedding carries both
// section context and immediate child context without the cost or
// dilution of the full subtree. Grandchildren are never included.
// Stored as a separate row keyed by uid + Depth1Method (see
// embeddings.MethodKey) for any item with children — headers and bullets
// with sub-bullets alike; leaf items have no depth1 row (and use the
// item embedding content instead).
func Depth1Content(r Render) string {
	builder := strings.Builder{}
	builder.WriteString(embeddingPathPrefix(r))
	if r.FileType() == MarkdownFileType {
		r.RenderMarkdown(&builder, 1)
	} else {
		r.Render(&builder, 1)
	}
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
		if _, isBlank := item.(*BlankLine); isBlank {
			// Blank lines carry no content: keep them out of the
			// search index (their "blank" type also has no index
			// category).
			continue
		}
		if _, isDivider := item.(*Divider); isDivider {
			// Dividers likewise carry no content and have no index
			// category (see itemCategory).
			continue
		}
		snapshots = append(snapshots, ItemSnapshot{Item: item, Location: of.locationMap[uid]})
	}
	return snapshots
}

// GenerateEmbeddings embeds every item whose rendered content changed since
// the previous generation and writes sibling sidecar files (legacy/fallback
// storage when no central embedding store is supplied).
func (of *OrgFile) GenerateEmbeddings() (EmbeddingStats, error) {
	return of.GenerateEmbeddingsWithStore(nil)
}

// GenerateEmbeddingsWithStore is GenerateEmbeddings backed by a central
// EmbeddingStore (the SQLite index). Unchanged items reuse stored vectors by
// content hash; only new/changed rows are sent to the embedder. Legacy sibling
// sidecars are read once as a migration cache when the store has no rows yet.
// When store is nil, the legacy sibling sidecar files are written instead.
//
// generateEmbeddingsMu serializes generation across callers
// (regenerate_embeddings, session-start auto-refresh, and the
// heal-on-search path).
var generateEmbeddingsMu sync.Mutex

func (of *OrgFile) GenerateEmbeddingsWithStore(store EmbeddingStore) (EmbeddingStats, error) {
	generateEmbeddingsMu.Lock()
	defer generateEmbeddingsMu.Unlock()

	stats := EmbeddingStats{}

	currentHashes := make(map[string]string)
	contents := make(map[string]string)
	for _, r := range of.items {
		uid := r.Uid().String()
		if uid == "0" {
			// The OrgFile root is not a searchable item; embedding it
			// pollutes results with an empty row ranked by noise.
			continue
		}
		if _, isBlank := r.(*BlankLine); isBlank {
			continue
		}
		if _, isDivider := r.(*Divider); isDivider {
			continue
		}
		content := ItemEmbeddingContent(r)
		contents[uid] = content
		currentHashes[uid] = hashContent(content)
		stats.Total++
		// Items with children additionally get a separate depth1
		// row (depth-1 rendered content), keyed by uid + method;
		// search scores such items by the max of both methods.
		if len(r.Children()) > 0 {
			key := embeddings.MethodKey(uid, embeddings.Depth1Method)
			depth1Content := Depth1Content(r)
			contents[key] = depth1Content
			currentHashes[key] = hashContent(depth1Content)
		}
	}

	cachedVectors := make(map[string]embeddings.Embedding)
	cachedHashes := make(map[string]string)
	if store != nil {
		storedVectors, storedHashes, err := store.LoadEmbeddings(of.name)
		if err != nil {
			return stats, err
		}
		if storedVectors != nil {
			cachedVectors = storedVectors
		}
		if storedHashes != nil {
			cachedHashes = storedHashes
		}
		if len(cachedVectors) == 0 {
			// One-time lazy migration from legacy sibling files.
			cachedVectors, cachedHashes = loadSiblingEmbeddingCache(of.name)
		}
	} else {
		cachedVectors, cachedHashes = loadSiblingEmbeddingCache(of.name)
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

	if store != nil {
		if stats.Generated > 0 || len(embedMap) != len(cachedVectors) {
			if err := store.SaveEmbeddings(of.name, embedMap, currentHashes); err != nil {
				return stats, err
			}
		}
		return stats, nil
	}

	fileName := EmbeddingsFileNameFor(of.name)
	hashesFileName := EmbeddingsHashesFileNameFor(of.name)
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

func loadSiblingEmbeddingCache(source string) (map[string]embeddings.Embedding, map[string]string) {
	cacheVectorsFile := EmbeddingsFileNameFor(source)
	cacheHashesFile := EmbeddingsHashesFileNameFor(source)
	if _, err := os.Stat(cacheHashesFile); err != nil {
		if legacyHashes := legacyEmbeddingsHashesFileNameFor(source); legacyHashes != "" {
			if legacyVectors := legacyEmbeddingsFileNameFor(source); legacyVectors != "" {
				if _, hashErr := os.Stat(legacyHashes); hashErr == nil {
					if _, vecErr := os.Stat(legacyVectors); vecErr == nil {
						cacheHashesFile, cacheVectorsFile = legacyHashes, legacyVectors
					}
				}
			}
		}
	}
	vectors := make(map[string]embeddings.Embedding)
	hashes := make(map[string]string)
	if raw, err := os.ReadFile(cacheHashesFile); err == nil {
		var sidecar embeddingHashes
		if json.Unmarshal(raw, &sidecar) == nil &&
			sidecar.Model == embeddings.Model() &&
			sidecar.OllamaURL == embeddings.BaseURL() {
			if rawVectors, err := os.ReadFile(cacheVectorsFile); err == nil {
				if json.Unmarshal(rawVectors, &vectors) == nil {
					hashes = sidecar.Hashes
					return vectors, hashes
				}
			}
		}
	}
	return nil, nil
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

// EmbeddingsFileNameFor returns the extension-qualified embeddings
// filename for a source file: tasks.org -> tasks.org_embeddings.json and
// tasks.md -> tasks.md_embeddings.json, so sibling .org and .md files never
// overwrite each other's embeddings.
func EmbeddingsFileNameFor(source string) string {
	if source == "" {
		return "embeddings.json"
	}
	return source + "_embeddings.json"
}

// EmbeddingsHashesFileNameFor returns the matching hashes sidecar filename.
func EmbeddingsHashesFileNameFor(source string) string {
	if source == "" {
		return "embeddings.hashes.json"
	}
	return source + "_embeddings.hashes.json"
}

func legacyEmbeddingsFileNameFor(source string) string {
	if source == "" {
		return ""
	}
	ext := filepath.Ext(source)
	if !strings.EqualFold(ext, ".org") {
		return ""
	}
	return strings.TrimSuffix(source, ext) + "_embeddings.json"
}

func legacyEmbeddingsHashesFileNameFor(source string) string {
	if source == "" {
		return ""
	}
	ext := filepath.Ext(source)
	if !strings.EqualFold(ext, ".org") {
		return ""
	}
	return strings.TrimSuffix(source, ext) + "_embeddings.hashes.json"
}

// ExistingEmbeddingsFileName prefers the new extension-qualified file and
// falls back to the legacy extensionless Org filename (<base>_embeddings.json)
// when the new one has not been generated yet.
func ExistingEmbeddingsFileName(source string) string {
	primary := EmbeddingsFileNameFor(source)
	if source == "" {
		return primary
	}
	if _, err := os.Stat(primary); err == nil {
		return primary
	}
	if legacy := legacyEmbeddingsFileNameFor(source); legacy != "" {
		if _, err := os.Stat(legacy); err == nil {
			return legacy
		}
	}
	return primary
}

// ExistingEmbeddingsHashesFileName prefers the new extension-qualified
// hashes sidecar and falls back to the legacy Org filename.
func ExistingEmbeddingsHashesFileName(source string) string {
	primary := EmbeddingsHashesFileNameFor(source)
	if source == "" {
		return primary
	}
	if _, err := os.Stat(primary); err == nil {
		return primary
	}
	if legacy := legacyEmbeddingsHashesFileNameFor(source); legacy != "" {
		if _, err := os.Stat(legacy); err == nil {
			return legacy
		}
	}
	return primary
}

// EmbeddingsFileName is the sibling embeddings file VectorSearch reads.
func (of *OrgFile) EmbeddingsFileName() string {
	return EmbeddingsFileNameFor(of.name)
}

// EmbeddingsHashesFileName is the sibling hashes sidecar filename.
func (of *OrgFile) EmbeddingsHashesFileName() string {
	return EmbeddingsHashesFileNameFor(of.name)
}

// LoadEmbeddings reads this file's sibling embeddings JSON, accepting the
// legacy extensionless Org filename when present.
func (of *OrgFile) LoadEmbeddings() (map[string]embeddings.Embedding, error) {
	fileName := ExistingEmbeddingsFileName(of.name)
	embedFile, err := os.Open(fileName)
	if err != nil {
		return nil, fmt.Errorf("embeddings file %s not found; call regenerate_embeddings (or run `org-mcp embed`) to create it: %w", EmbeddingsFileNameFor(of.name), err)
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
// than scored against a nil or truncated item. Method-qualified rows
// (depth1) score against the same item; an item's score is the
// max over its methods.
func (of *OrgFile) ScoreEmbeddings(queryEmbed embeddings.Embedding, loaded map[string]embeddings.Embedding) []SearchScore {
	best := map[string]SearchScore{}
	for key, embed := range loaded {
		uid, _ := embeddings.SplitMethodKey(key)
		if uid == "0" {
			// Legacy embeddings files may contain the root; never surface it.
			continue
		}
		item, ok := of.items[NewUid(uid)]
		if !ok || item == nil || len(embed) != len(queryEmbed) {
			continue
		}
		if _, isBlank := item.(*BlankLine); isBlank {
			continue
		}
		if _, isDivider := item.(*Divider); isDivider {
			continue
		}
		score := embeddings.Similarity(queryEmbed, embed)
		if current, seen := best[uid]; !seen || score > current.score {
			best[uid] = SearchScore{item: item, score: score}
		}
	}

	scores := make([]SearchScore, 0, len(best))
	for _, s := range best {
		scores = append(scores, s)
	}
	return scores
}

// ScoreEmbeddingsForMethod scores loaded embeddings using search-method
// semantics: node scores every item by its own content; depth1 (the
// default) returns only actual items with children, scoring each by the
// max over its own and direct-child context rows.
func (of *OrgFile) ScoreEmbeddingsForMethod(queryEmbed embeddings.Embedding, loaded map[string]embeddings.Embedding, method string) []SearchScore {
	if method == embeddings.SearchMethodNode {
		return of.ScoreEmbeddings(queryEmbed, embeddings.FilterBySearchMethod(loaded, method))
	}
	parents := make(map[string]bool)
	for uid, item := range of.items {
		if item != nil && len(item.Children()) > 0 {
			parents[uid.String()] = true
		}
	}
	filtered := make(map[string]embeddings.Embedding, len(loaded))
	for key, vec := range loaded {
		uid, _ := embeddings.SplitMethodKey(key)
		if parents[uid] {
			filtered[key] = vec
		}
	}
	return of.ScoreEmbeddings(queryEmbed, filtered)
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

	scores := of.ScoreEmbeddingsForMethod(query_embed[0], loadedEmbeddings, embeddings.SearchMethodDepth1)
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
	if of.fileType == MarkdownFileType {
		of.RenderMarkdown(builder, depth)
		return
	}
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

// The file root is never a child of anything.
func (of *OrgFile) CanBeChildOf(parent Render) bool { return false }

func (of *OrgFile) CanAcceptChildren() bool { return true }

func (of *OrgFile) File() string {
	return of.name
}
