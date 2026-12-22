-- name: UpsertFile :exec
INSERT INTO files (path, name, mtime, size, missing, indexed_at)
VALUES (
	sqlc.arg(path),
	sqlc.arg(name),
	sqlc.arg(mtime),
	sqlc.arg(size),
	0,
	sqlc.arg(indexed_at)
)
ON CONFLICT(path) DO UPDATE SET
	name = excluded.name,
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
SELECT uid, content_hash FROM embeddings WHERE file_path = sqlc.arg(file_path);

-- name: DeleteEmbedding :exec
DELETE FROM embeddings WHERE file_path = sqlc.arg(file_path) AND uid = sqlc.arg(uid);

-- name: UpsertEmbedding :exec
INSERT INTO embeddings (file_path, uid, model, dim, vector, content_hash)
VALUES (
	sqlc.arg(file_path),
	sqlc.arg(uid),
	sqlc.arg(model),
	sqlc.arg(dim),
	sqlc.arg(vector),
	sqlc.arg(content_hash)
)
ON CONFLICT(file_path, uid, model) DO UPDATE SET
	dim = excluded.dim,
	vector = excluded.vector,
	content_hash = excluded.content_hash;

-- name: SelectFiles :many
SELECT path, mtime, size, missing FROM files;

-- name: CountFiles :one
SELECT COUNT(*) FROM files;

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
SELECT file_path, uid, vector FROM embeddings WHERE model = sqlc.arg(model);
