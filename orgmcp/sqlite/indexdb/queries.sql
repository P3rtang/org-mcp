-- name: UpsertFile :exec
INSERT INTO files (path, name, project, workspace_root, mtime, size, missing, indexed_at)
VALUES (
	sqlc.arg(path),
	sqlc.arg(name),
	sqlc.arg(project),
	sqlc.arg(workspace_root),
	sqlc.arg(mtime),
	sqlc.arg(size),
	0,
	sqlc.arg(indexed_at)
)
ON CONFLICT(path) DO UPDATE SET
	name = excluded.name,
	project = excluded.project,
	workspace_root = excluded.workspace_root,
	mtime = excluded.mtime,
	size = excluded.size,
	missing = 0,
	indexed_at = excluded.indexed_at;

-- name: DeleteItemsByFile :exec
DELETE FROM items WHERE file_path = sqlc.arg(file_path);

-- name: DeleteTagsByFile :exec
DELETE FROM item_tags WHERE file_path = sqlc.arg(file_path);

-- name: InsertItem :exec
INSERT INTO items (file_path, uid, parent_uid, type, level, status, preview, content, content_hash, location)
VALUES (
	sqlc.arg(file_path),
	sqlc.arg(uid),
	sqlc.arg(parent_uid),
	sqlc.arg(type),
	sqlc.arg(level),
	sqlc.arg(status),
	sqlc.arg(preview),
	sqlc.arg(content),
	sqlc.arg(content_hash),
	sqlc.arg(location)
);

-- name: InsertTag :exec
INSERT OR IGNORE INTO item_tags (file_path, uid, tag)
VALUES (sqlc.arg(file_path), sqlc.arg(uid), sqlc.arg(tag));

-- name: SelectEmbeddingHashesByFile :many
SELECT uid, method, content_hash FROM embeddings WHERE file_path = sqlc.arg(file_path);

-- name: DeleteEmbedding :exec
DELETE FROM embeddings WHERE file_path = sqlc.arg(file_path) AND uid = sqlc.arg(uid) AND method = sqlc.arg(method);

-- name: UpsertEmbedding :exec
INSERT INTO embeddings (file_path, uid, model, method, dim, vector, content_hash)
VALUES (
	sqlc.arg(file_path),
	sqlc.arg(uid),
	sqlc.arg(model),
	sqlc.arg(method),
	sqlc.arg(dim),
	sqlc.arg(vector),
	sqlc.arg(content_hash)
)
ON CONFLICT(file_path, uid, model, method) DO UPDATE SET
	dim = excluded.dim,
	vector = excluded.vector,
	content_hash = excluded.content_hash;

-- name: SelectFiles :many
SELECT path, mtime, size, missing FROM files;

-- name: CountFiles :one
SELECT COUNT(*) FROM files;

-- name: ListFilesByProject :many
SELECT path FROM files WHERE project = ? AND missing = 0;

-- name: MarkFileMissing :exec
UPDATE files SET missing = 1 WHERE path = sqlc.arg(path);

-- name: DeleteEmbeddingsByFile :exec
DELETE FROM embeddings WHERE file_path = sqlc.arg(file_path);

-- name: DeleteFile :exec
DELETE FROM files WHERE path = sqlc.arg(path);

-- name: DeleteAllTags :exec
DELETE FROM item_tags;

-- name: DeleteAllItems :exec
DELETE FROM items;

-- name: DeleteAllEmbeddings :exec
DELETE FROM embeddings;

-- name: DeleteAllFiles :exec
DELETE FROM files;

-- name: SelectVectorsByModel :many
SELECT file_path, uid, method, vector FROM embeddings WHERE model = sqlc.arg(model);

-- Candidate selection for Search. One static query with plain
-- positional parameters: has_* flags gate optional branches (an
-- empty/absent filter is flag 0), variable-length lists travel as
-- JSON arrays expanded by json_each, contains is a case-insensitive
-- substring test via instr(lower()) avoiding LIKE escaping entirely,
-- and tag filtering is all-tags-match via a distinct count over the
-- item's tags restricted to the requested set.
-- name: SearchCandidates :many
SELECT items.file_path, items.uid, items.parent_uid, items.type, files.project
FROM items
JOIN files ON files.path = items.file_path
WHERE files.missing = 0
  AND (sqlc.arg('has_status') = 0 OR items.status = sqlc.arg('status'))
  AND (
    sqlc.arg('has_contains') = 0
    OR instr(lower(items.preview), lower(sqlc.arg('contains_raw_a'))) > 0
    OR instr(lower(items.content), lower(sqlc.arg('contains_raw_b'))) > 0
  )
  AND (
    SELECT COUNT(DISTINCT tag) FROM item_tags
    WHERE item_tags.file_path = items.file_path
      AND item_tags.uid = items.uid
      AND item_tags.tag IN (SELECT value FROM json_each(sqlc.arg('tags_json')))
  ) = CAST(sqlc.arg('tag_count') AS INTEGER)
  AND (
    sqlc.arg('has_paths') = 0
    OR files.path IN (SELECT value FROM json_each(sqlc.arg('paths_json')))
  )
  AND (
    sqlc.arg('has_projects') = 0
    OR files.project IN (SELECT value FROM json_each(sqlc.arg('projects_json')))
  )
ORDER BY items.file_path, items.location;
