-- Add embeddings.method so headers can carry a separate
-- 'depth1' embedding row alongside their 'item' row,
-- keyed by (file_path, uid, model, method). Existing rows are
-- all item-method embeddings. SQLite cannot alter a primary
-- key, so rebuild the table.
CREATE TABLE embeddings_new (
	file_path TEXT NOT NULL,
	uid TEXT NOT NULL,
	model TEXT NOT NULL,
	method TEXT NOT NULL DEFAULT 'item',
	dim INTEGER NOT NULL,
	vector BLOB NOT NULL,
	content_hash TEXT NOT NULL,
	PRIMARY KEY (file_path, uid, model, method),
	FOREIGN KEY (file_path) REFERENCES files(path)
);

INSERT INTO embeddings_new (file_path, uid, model, method, dim, vector, content_hash)
SELECT file_path, uid, model, 'item', dim, vector, content_hash FROM embeddings;

DROP TABLE embeddings;

ALTER TABLE embeddings_new RENAME TO embeddings;
