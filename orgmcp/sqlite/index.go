// Package sqlite is the persistence layer for the central org index:
// every org file ever seen by the server, its items and embeddings in
// one SQLite database (schema and typed queries in indexdb/). The org
// files remain the source of truth; this index is a cache that search
// reconciles against disk before querying.
package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"github.com/p3rtang/org-mcp/embeddings"
	"github.com/p3rtang/org-mcp/orgmcp"
	"github.com/p3rtang/org-mcp/orgmcp/sqlite/indexdb"
	. "github.com/p3rtang/org-mcp/orgmcp/types"
	"github.com/p3rtang/org-mcp/utils/result"
)

// itemCategory maps an item to its index category, which is its
// TypeName(). The set is closed — it must match the CHECK constraint
// in indexdb/schema.sql; a new item type fails loudly here until the
// schema is migrated to include it.
func itemCategory(item Render) (string, error) {
	switch item.TypeName() {
	case "header", "bullet", "text", "table", "codeblock":
		return item.TypeName(), nil
	default:
		return "", fmt.Errorf("unknown item type %T (TypeName %q): extend the index schema CHECK constraint via a migration", item, item.TypeName())
	}
}

// IndexPath resolves where the central SQLite index lives:
// ORG_MCP_INDEX_DB overrides ("off" disables indexing entirely),
// otherwise <user cache>/org-mcp/index.sqlite.
func IndexPath() string {
	if v := strings.TrimSpace(os.Getenv("ORG_MCP_INDEX_DB")); v != "" {
		if v == "off" {
			return ""
		}
		return v
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil || cacheDir == "" {
		cacheDir = os.TempDir()
	}
	return filepath.Join(cacheDir, "org-mcp", "index.sqlite")
}

// Index is the central SQLite store: a files registry plus all items
// (tags normalized into item_tags, status/level/type as indexed
// columns, so filtering stays cheap as the DB grows) and embeddings.
type Index struct {
	db *sql.DB
	q  *indexdb.Queries
}

// OpenIndex opens (creating if needed) the central index. It returns
// (nil, nil) when indexing is disabled via ORG_MCP_INDEX_DB=off.
func OpenIndex() (*Index, error) {
	path := IndexPath()
	if path == "" {
		return nil, nil
	}
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}

	// WAL + busy timeout: several per-session MCP servers may share
	// this DB; writers serialize briefly instead of failing.
	// foreign_keys enables the schema's REFERENCES constraints.
	db, err := sql.Open("sqlite3", path+"?_busy_timeout=5000&_journal_mode=WAL&_foreign_keys=on")
	if err != nil {
		return nil, err
	}
	// Fresh database? sqlite_master has no files table yet. Fresh DBs
	// get the full current schema.sql and all migrations stamped as
	// applied; existing DBs get schema.sql (no-op) plus any pending
	// migrations from indexdb/migrations/.
	var filesTable string
	_ = db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='files'`).Scan(&filesTable)
	fresh := filesTable == ""
	if _, err := db.Exec(indexdb.Schema); err != nil {
		db.Close()
		return nil, err
	}
	if fresh {
		if err := stampMigrations(db); err != nil {
			db.Close()
			return nil, err
		}
	} else if os.Getenv("ORG_MCP_INDEX_NO_MIGRATE") == "" {
		if _, err := applyMigrations(db); err != nil {
			db.Close()
			return nil, err
		}
	}

	return &Index{db: db, q: indexdb.New(db)}, nil
}

func (ix *Index) Close() error {
	if ix == nil || ix.db == nil {
		return nil
	}
	return ix.db.Close()
}

// projectOverride, when set, replaces the cwd-derived project
// label. The MCP server sets it from the workspace the client
// reports at initialize time: some harnesses (VS Code) launch the
// server with cwd = the install directory, which would otherwise
// stamp every file with a meaningless project label.
var projectOverride string

// workspaceRootOverride, when set, is the absolute workspace root stored
// on indexed files alongside the project label. An empty override falls
// back to the absolute cwd.
var workspaceRootOverride string

// SetProjectNameOverride pins the project label ProjectName
// returns ("" clears the override and falls back to cwd basename).
func SetProjectNameOverride(name string) {
	projectOverride = name
}

// SetWorkspaceRootOverride pins the absolute workspace root stored on
// indexed files ("" clears the override and falls back to cwd).
func SetWorkspaceRootOverride(root string) {
	root = strings.TrimSpace(root)
	if root != "" {
		if abs, err := filepath.Abs(root); err == nil {
			root = filepath.Clean(abs)
		}
	}
	workspaceRootOverride = root
}

// WorkspaceRoot is the absolute workspace root stored for files this
// process (re)indexes: the client-reported workspace when known, else
// the absolute cwd.
func WorkspaceRoot() string {
	if workspaceRootOverride != "" {
		return workspaceRootOverride
	}
	cwd, err := os.Getwd()
	if err != nil || cwd == "" {
		return ""
	}
	if abs, err := filepath.Abs(cwd); err == nil {
		return filepath.Clean(abs)
	}
	return cwd
}

// ProjectName is the PROJECT label stored for files this process
// (re)indexes: the basename of the workspace the client reported
// at initialize (see SetProjectNameOverride), falling back to the
// server process's working directory — the root folder the server
// was started/used from, e.g. "org-mcp". Every file created or
// edited from here gets that label.
func ProjectName() string {
	if projectOverride != "" {
		return projectOverride
	}
	cwd, err := os.Getwd()
	if err != nil || cwd == "" {
		return ""
	}
	return filepath.Base(cwd)
}

// FilesByProject lists the registered, non-missing files carrying
// the given project label (see ProjectName).
func (ix *Index) FilesByProject(project string) ([]string, error) {
	if ix == nil {
		return nil, fmt.Errorf("index is disabled")
	}
	return ix.q.ListFilesByProject(context.Background(), project)
}

// RegisteredFiles lists every registered, non-missing file
// path in the index (the heal-on-search candidate set).
func (ix *Index) RegisteredFiles() ([]string, error) {
	if ix == nil {
		return nil, fmt.Errorf("index is disabled")
	}
	rows, err := ix.q.SelectFiles(context.Background())
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, r := range rows {
		if !r.Missing.IsSomeAnd(func(v int64) bool { return v != 0 }) {
			files = append(files, r.Path)
		}
	}
	return files, nil
}

func indexKey(of *orgmcp.OrgFile) string {
	abs, err := filepath.Abs(of.Name())
	if err != nil {
		return of.Name()
	}
	return abs
}

// IndexFile (re)indexes one loaded file: upserts the files row and
// every item/tag for it, and drops embeddings whose content hash no
// longer matches (or whose item vanished). Whole-file replace in one
// transaction — files are at most a few thousand items.
func (ix *Index) IndexFile(of *orgmcp.OrgFile) error {
	if ix == nil || of == nil || of.Name() == "" {
		return nil
	}
	key := indexKey(of)
	ctx := context.Background()

	var mtime, size int64
	if info, err := os.Stat(key); err == nil {
		mtime = info.ModTime().UnixNano()
		size = info.Size()
	}

	// Render and categorize before opening the transaction so a
	// category error cannot leave a half-replaced file behind.
	type indexedItem struct {
		uid      string
		parent   string
		cat      string
		level    int
		status   string
		preview  string
		content  string
		hash     string
		location int
		tags     []string
	}
	items := []indexedItem{}
	hashes := map[string]string{}
	for _, snapshot := range of.ItemSnapshots() {
		item := snapshot.Item
		uid := item.Uid().String()
		cat, err := itemCategory(item)
		if err != nil {
			return err
		}
		content := orgmcp.RenderedContent(item)
		hash := orgmcp.ItemContentHash(item)
		hashes[uid] = orgmcp.EmbeddingItemContentHash(item)
		if len(item.Children()) > 0 {
			hashes[embeddings.MethodKey(uid, embeddings.Depth1Method)] = orgmcp.Depth1ContentHash(item)
		}
		preview := item.Preview(-1)
		if len(preview) > 500 {
			preview = preview[:500]
		}
		items = append(items, indexedItem{
			uid: uid, parent: item.ParentUid().String(), cat: cat,
			level: item.Level(), status: item.Status().String(),
			preview: preview, content: content, hash: hash,
			location: snapshot.Location, tags: item.TagList(),
		})
	}

	tx, err := ix.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := ix.q.WithTx(tx)

	if err := q.UpsertFile(ctx, indexdb.UpsertFileParams{
		Path: key, Name: of.Name(), Project: ProjectName(), WorkspaceRoot: WorkspaceRoot(),
		Mtime: mtime, Size: size, IndexedAt: time.Now().UnixNano(),
	}); err != nil {
		return err
	}

	// Tags first: they FK-reference items, so they must go before
	// the old items are deleted (and are reinserted right after).
	if err := q.DeleteTagsByFile(ctx, key); err != nil {
		return err
	}
	if err := q.DeleteItemsByFile(ctx, key); err != nil {
		return err
	}

	for _, it := range items {
		if err := q.InsertItem(ctx, indexdb.InsertItemParams{
			FilePath: key, Uid: it.uid, ParentUid: it.parent, Type: it.cat,
			Level: int64(it.level), Status: it.status, Preview: it.preview,
			Content: it.content, ContentHash: it.hash, Location: int64(it.location),
		}); err != nil {
			return err
		}
		for _, tag := range it.tags {
			if err := q.InsertTag(ctx, indexdb.InsertTagParams{FilePath: key, Uid: it.uid, Tag: tag}); err != nil {
				return err
			}
		}
	}

	// Drop embeddings that no longer match the indexed content.
	// (Valid ones survive: embeddings FK to files, not items.)
	existing, err := q.SelectEmbeddingHashesByFile(ctx, key)
	if err != nil {
		return err
	}
	for _, row := range existing {
		if current, ok := hashes[embeddings.MethodKey(row.Uid, row.Method)]; !ok || current != row.ContentHash {
			if err := q.DeleteEmbedding(ctx, indexdb.DeleteEmbeddingParams{FilePath: key, Uid: row.Uid, Method: row.Method}); err != nil {
				return err
			}
		}
	}

	return tx.Commit()
}

func embeddingFileKey(filePath string) string {
	if abs, err := filepath.Abs(filePath); err == nil {
		return abs
	}
	return filePath
}

// LoadEmbeddings returns the stored item/depth1 vectors and content hashes
// for one file under the current embedding model. Empty maps mean the file
// has never been embedded with this model.
func (ix *Index) LoadEmbeddings(filePath string) (map[string]embeddings.Embedding, map[string]string, error) {
	vectors := make(map[string]embeddings.Embedding)
	hashes := make(map[string]string)
	if ix == nil {
		return vectors, hashes, fmt.Errorf("index is disabled")
	}
	rows, err := ix.db.QueryContext(context.Background(),
		`SELECT uid, method, vector, content_hash FROM embeddings WHERE file_path = ? AND model = ?`,
		embeddingFileKey(filePath), embeddings.Model(),
	)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var uid, method, contentHash string
		var blob []byte
		if err := rows.Scan(&uid, &method, &blob, &contentHash); err != nil {
			return nil, nil, err
		}
		key := embeddings.MethodKey(uid, method)
		vectors[key] = decodeVector(blob)
		hashes[key] = contentHash
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return vectors, hashes, nil
}

// SaveEmbeddings atomically replaces one file's embedding rows for the
// current model with the supplied vectors and hashes.
func (ix *Index) SaveEmbeddings(filePath string, vectors map[string]embeddings.Embedding, hashes map[string]string) error {
	if ix == nil {
		return fmt.Errorf("index is disabled")
	}
	key := embeddingFileKey(filePath)
	tx, err := ix.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM files WHERE path = ?`, key).Scan(&exists); err != nil {
		return fmt.Errorf("cannot save embeddings for unindexed file %s: %w", key, err)
	}
	if _, err := tx.Exec(`DELETE FROM embeddings WHERE file_path = ? AND model = ?`, key, embeddings.Model()); err != nil {
		return err
	}
	for methodKey, vector := range vectors {
		uid, method := embeddings.SplitMethodKey(methodKey)
		if _, err := tx.Exec(
			`INSERT INTO embeddings (file_path, uid, model, method, dim, vector, content_hash) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			key, uid, embeddings.Model(), method, len(vector), encodeVector(vector), hashes[methodKey],
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// IndexEmbeddings mirrors a file's sibling embeddings JSON into the
// index (legacy import path and tests). New generation writes directly
// through SaveEmbeddings.
func (ix *Index) IndexEmbeddings(of *orgmcp.OrgFile) error {
	if ix == nil || of == nil || of.Name() == "" {
		return nil
	}
	loaded, err := of.LoadEmbeddings()
	if err != nil {
		return err
	}

	// Ensure the files/items rows the embeddings reference exist.
	if err := ix.IndexFile(of); err != nil {
		return err
	}
	key := indexKey(of)
	ctx := context.Background()

	tx, err := ix.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := ix.q.WithTx(tx)

	for methodKey, vector := range loaded {
		uid, method := embeddings.SplitMethodKey(methodKey)
		item, ok := of.GetUid(NewUid(uid)).Split()
		if !ok || item == nil {
			continue
		}
		contentHash := orgmcp.EmbeddingItemContentHash(item)
		if method == embeddings.Depth1Method {
			contentHash = orgmcp.Depth1ContentHash(item)
		}
		if err := q.UpsertEmbedding(ctx, indexdb.UpsertEmbeddingParams{
			FilePath: key, Uid: uid, Model: embeddings.Model(), Method: method, Dim: int64(len(vector)),
			Vector: encodeVector(vector), ContentHash: contentHash,
		}); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func encodeVector(vector embeddings.Embedding) []byte {
	buf := new(bytes.Buffer)
	for _, f := range vector {
		_ = binary.Write(buf, binary.LittleEndian, math.Float64bits(f))
	}
	return buf.Bytes()
}

func decodeVector(blob []byte) embeddings.Embedding {
	vector := make(embeddings.Embedding, len(blob)/8)
	for i := range vector {
		vector[i] = math.Float64frombits(binary.LittleEndian.Uint64(blob[i*8:]))
	}
	return vector
}

// Refresh reconciles the index with disk before a search: files whose
// mtime/size changed since indexing (human edits between sessions or
// during this one) are reparsed and reindexed; vanished files are
// marked missing. Refresh never creates embeddings — text, tags and
// hashes only; changed items simply lose their stale embeddings.
// Returns human-readable warnings for files that could not be
// refreshed or are missing.
func (ix *Index) Refresh() ([]string, error) {
	if ix == nil {
		return nil, nil
	}
	ctx := context.Background()

	registered, err := ix.q.SelectFiles(ctx)
	if err != nil {
		return nil, err
	}

	var warnings []string
	for _, r := range registered {
		notMissing := r.Missing.IsSomeAnd(func(v int64) bool { return v == 0 })
		info, statErr := os.Stat(r.Path)
		if statErr != nil {
			if notMissing {
				if err := ix.q.MarkFileMissing(ctx, r.Path); err != nil {
					return warnings, err
				}
				warnings = append(warnings, fmt.Sprintf("Warning: indexed file is missing and excluded from search: %s", r.Path))
			}
			continue
		}

		fresh := notMissing && info.ModTime().UnixNano() == r.Mtime && info.Size() == r.Size
		if fresh {
			continue
		}

		of, err := parseOrgFile(r.Path)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Warning: could not refresh index for %s: %v", r.Path, err))
			continue
		}
		if err := ix.IndexFile(of); err != nil {
			warnings = append(warnings, fmt.Sprintf("Warning: could not refresh index for %s: %v", r.Path, err))
		}
	}

	return warnings, nil
}

// PruneMissing deletes every registered file that no longer exists on
// disk (its items, tags and embeddings go with it) and returns how many
// files were removed. Files that reappeared since being marked missing
// are reindexed. This is the manual counterpart to Refresh's soft
// missing=1 marking: Refresh only excludes, PruneMissing forgets.
func (ix *Index) PruneMissing() (int, error) {
	if ix == nil {
		return 0, fmt.Errorf("index is disabled")
	}
	ctx := context.Background()

	registered, err := ix.q.SelectFiles(ctx)
	if err != nil {
		return 0, err
	}

	var stale []string
	for _, r := range registered {
		if _, statErr := os.Stat(r.Path); statErr != nil {
			stale = append(stale, r.Path)
			continue
		}
		if r.Missing.IsSomeAnd(func(v int64) bool { return v != 0 }) {
			of, parseErr := parseOrgFile(r.Path)
			if parseErr != nil {
				return 0, fmt.Errorf("could not reindex revived file %s: %w", r.Path, parseErr)
			}
			if err := ix.IndexFile(of); err != nil {
				return 0, fmt.Errorf("could not reindex revived file %s: %w", r.Path, err)
			}
		}
	}
	if len(stale) == 0 {
		return 0, nil
	}

	tx, err := ix.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	q := ix.q.WithTx(tx)
	for _, path := range stale {
		// FK order: tags reference items; items and embeddings
		// reference files. No ON DELETE CASCADE in the schema.
		// The sqlc deletes return only an error, so each is wrapped
		// with result.From (keeping the path as the Ok value) and
		// chained with Try: the first failure short-circuits the
		// rest of the chain for this file.
		_, err := result.Ok(path).
			Try(func(p string) result.Result[string] { return result.From(p, q.DeleteTagsByFile(ctx, p)) }).
			Try(func(p string) result.Result[string] { return result.From(p, q.DeleteItemsByFile(ctx, p)) }).
			Try(func(p string) result.Result[string] { return result.From(p, q.DeleteEmbeddingsByFile(ctx, p)) }).
			Try(func(p string) result.Result[string] { return result.From(p, q.DeleteFile(ctx, p)) }).
			Split()
		if err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(stale), nil
}

// FileCount returns how many files are currently registered in the index.
func (ix *Index) FileCount() (int64, error) {
	if ix == nil {
		return 0, fmt.Errorf("index is disabled")
	}
	return ix.q.CountFiles(context.Background())
}

// Clear empties the whole index (all files, items, tags and embeddings;
// the schema itself stays) and returns how many files were registered.
func (ix *Index) Clear() (int, error) {
	if ix == nil {
		return 0, fmt.Errorf("index is disabled")
	}
	ctx := context.Background()

	registered, err := ix.q.SelectFiles(ctx)
	if err != nil {
		return 0, err
	}

	tx, err := ix.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	q := ix.q.WithTx(tx)
	for _, del := range []func() error{
		func() error { return q.DeleteAllTags(ctx) },
		func() error { return q.DeleteAllItems(ctx) },
		func() error { return q.DeleteAllEmbeddings(ctx) },
		func() error { return q.DeleteAllFiles(ctx) },
	} {
		if err := del(); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(registered), nil
}

func parseOrgFile(path string) (*orgmcp.OrgFile, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	of, err := orgmcp.OrgFileFromReaderForPath(context.Background(), path, file).Split()
	if err != nil {
		return nil, err
	}
	of.SetName(path)
	return of, nil
}

// Query filters index candidates. Tags (all must be present),
// Status and Contains narrow in SQL; Query additionally scores the
// candidates semantically. TopN caps the result (<= 0 means no cap
// for text queries; semantic queries always rank and cap).
//
// Scoping: Paths (absolute file paths) and Projects (project labels,
// see ProjectName) each restrict candidates by files.path /
// files.project; both empty means the whole index. When both are
// set, candidates must satisfy both.
type Query struct {
	Tags     []string
	Status   string
	Contains string
	Query    string
	TopN     int
	Paths    []string
	Projects []string

	// Aggregate selects optional header score aggregation for
	// semantic queries: ""/"none" keeps the plain per-item
	// ranking; "max" scores a header by its best direct child;
	// "topk" by the mean of its AggregateK best direct-child
	// scores (default 3). Trial feature — the default stays
	// "none" until trials pick a permanent setting.
	Aggregate  string
	AggregateK int

	// EmbeddingMethod selects candidates and scoring rows:
	// ""/"depth1" returns only items with children, scored by
	// max(item, depth1); "node" returns all items, scoring item rows
	// only.
	EmbeddingMethod string
}

type Hit struct {
	File      string
	Project   string
	Uid       string
	ParentUid string
	Type      string
	Score     float64
	HasScore  bool

	// BoostedBy is the direct child whose score most contributed
	// to this hit's aggregated score (aggregation modes only);
	// empty when the hit's score is its own.
	BoostedBy      string
	BoostedByScore float64
}

type Result struct {
	Hits           []Hit
	Candidates     int
	WithEmbeddings int
}

// marshalSearchLists JSON-marshals each list for the generated
// SearchCandidates query (one TEXT parameter per list, expanded by
// json_each in SQL). Errors are propagated via a result.Try chain,
// not swallowed: Marshal cannot fail for []string in practice, but
// silently discarding err would hide the intent.
func marshalSearchLists(lists ...[]string) ([]string, error) {
	results := make([]result.Result[string], len(lists))
	for i, vals := range lists {
		results[i] = result.TryFunc(func() (string, error) {
			b, err := json.Marshal(vals)
			return string(b), err
		})
	}
	return result.Collect(results).Split()
}

// Search runs the query against the index. Candidate selection is
// the sqlc-generated SearchCandidates query (see queries.sql); semantic
// scoring happens in Go over the SQL-narrowed candidate set, using only
// vectors from the current embedding model.
func (ix *Index) Search(q Query) (Result, error) {
	var result Result
	if ix == nil {
		return result, fmt.Errorf("index is disabled")
	}
	ctx := context.Background()

	// Distinct requested tags: the SQL compares against COUNT(DISTINCT
	// tag) of the item's tags within the requested set, so duplicates
	// in the request must not raise the bar.
	distinctTags := make([]string, 0, len(q.Tags))
	seenTags := map[string]bool{}
	for _, tag := range q.Tags {
		if !seenTags[tag] {
			seenTags[tag] = true
			distinctTags = append(distinctTags, tag)
		}
	}
	flag := func(on bool) int64 {
		if on {
			return 1
		}
		return 0
	}
	// The generated query takes each list as one JSON text parameter
	// (expanded by json_each in SQL), so marshal the slices here.
	marshaled, err := marshalSearchLists(distinctTags, q.Paths, q.Projects)
	if err != nil {
		return result, err
	}
	tagsJSON, pathsJSON, projectsJSON := marshaled[0], marshaled[1], marshaled[2]

	candidates, err := ix.q.SearchCandidates(ctx, indexdb.SearchCandidatesParams{
		HasStatus:    flag(q.Status != ""),
		Status:       q.Status,
		HasContains:  flag(q.Contains != ""),
		ContainsRawA: q.Contains,
		ContainsRawB: q.Contains,
		TagsJson:     tagsJSON,
		TagCount:     int64(len(distinctTags)),
		HasPaths:     flag(len(q.Paths) > 0),
		PathsJson:    pathsJSON,
		HasProjects:  flag(len(q.Projects) > 0),
		ProjectsJson: projectsJSON,
	})
	if err != nil {
		return result, err
	}

	hits := make([]Hit, 0, len(candidates))
	for _, c := range candidates {
		hits = append(hits, Hit{File: c.FilePath, Uid: c.Uid, ParentUid: c.ParentUid, Type: c.Type, Project: c.Project})
	}
	aggregationEnabled := q.Aggregate == "max" || q.Aggregate == "topk"
	if q.Query != "" && q.EmbeddingMethod != embeddings.SearchMethodNode && !aggregationEnabled {
		parents, err := ix.itemKeysWithChildren(ctx)
		if err != nil {
			return result, err
		}
		filtered := hits[:0]
		for _, hit := range hits {
			if parents[hitKey(hit)] {
				filtered = append(filtered, hit)
			}
		}
		hits = filtered
	}
	result.Candidates = len(hits)

	if q.Query == "" {
		if q.TopN > 0 && q.TopN < len(hits) {
			hits = hits[:q.TopN]
		}
		result.Hits = hits
		return result, nil
	}

	// Semantic: embed the query once, score candidates that have a
	// vector from the current model.
	vectors, err := ix.vectorsFor(hits)
	if err != nil {
		return result, err
	}
	if len(vectors) == 0 {
		return result, nil
	}

	queryEmbed, err := embeddings.Generate([]string{q.Query})
	if err != nil {
		return result, err
	}

	// Score each candidate by the max over its selected embedding
	// methods (item only for "node"; item + depth1 for depth1 mode,
	// whose candidates were narrowed to items with children above).
	methods := []string{embeddings.ItemMethod, embeddings.Depth1Method}
	if q.EmbeddingMethod == embeddings.SearchMethodNode {
		methods = methods[:1]
	}
	for i := range hits {
		best, has := 0.0, false
		for _, method := range methods {
			vec, ok := vectors[methodKey(hits[i], method)]
			if !ok || len(vec) != len(queryEmbed[0]) {
				continue
			}
			if sim := embeddings.Similarity(queryEmbed[0], vec); !has || sim > best {
				best, has = sim, true
			}
		}
		if !has {
			continue
		}
		hits[i].Score = best
		hits[i].HasScore = true
		result.WithEmbeddings++
	}
	scored := NewScoreAggregator(hits, q.Aggregate, q.AggregateK).Rank()
	if q.TopN > 0 && q.TopN < len(scored) {
		scored = scored[:q.TopN]
	}
	result.Hits = scored

	return result, nil
}

// itemKeysWithChildren returns the file/uid keys of items that have at
// least one child in the indexed item graph. Used by depth1 searches to
// restrict results to actual parent items.
func (ix *Index) itemKeysWithChildren(ctx context.Context) (map[string]bool, error) {
	rows, err := ix.db.QueryContext(ctx, `SELECT DISTINCT file_path, parent_uid FROM items WHERE parent_uid <> '' AND parent_uid <> '0'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	parents := make(map[string]bool)
	for rows.Next() {
		var filePath, parentUid string
		if err := rows.Scan(&filePath, &parentUid); err != nil {
			return nil, err
		}
		parents[filePath+"\x00"+parentUid] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return parents, nil
}

func hitKey(hit Hit) string {
	return hit.File + "\x00" + hit.Uid
}

func methodKey(hit Hit, method string) string {
	return hit.File + "\x00" + embeddings.MethodKey(hit.Uid, method)
}

func (ix *Index) vectorsFor(hits []Hit) (map[string]embeddings.Embedding, error) {
	vectors := map[string]embeddings.Embedding{}
	if len(hits) == 0 {
		return vectors, nil
	}

	rows, err := ix.q.SelectVectorsByModel(context.Background(), embeddings.Model())
	if err != nil {
		return nil, err
	}

	want := map[string]bool{}
	for _, hit := range hits {
		want[methodKey(hit, embeddings.ItemMethod)] = true
		want[methodKey(hit, embeddings.Depth1Method)] = true
	}
	for _, row := range rows {
		key := row.FilePath + "\x00" + embeddings.MethodKey(row.Uid, row.Method)
		if want[key] {
			vectors[key] = decodeVector(row.Vector)
		}
	}
	return vectors, nil
}
