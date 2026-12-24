-- Rebuild embeddings without the method column (and its primary
-- key component). Only 'item' rows survive; 'depth1'
-- rows are dropped (regenerating embeddings recreates them
-- under the up migration).
CREATE TABLE embeddings_new (
	file_path TEXT NOT NULL,
	uid TEXT NOT NULL,
	model TEXT NOT NULL,
	dim INTEGER NOT NULL,
	vector BLOB NOT NULL,
	content_hash TEXT NOT NULL,
	PRIMARY KEY (file_path, uid, model),
	FOREIGN KEY (file_path) REFERENCES files(path)
);

INSERT INTO embeddings_new (file_path, uid, model, dim, vector, content_hash)
SELECT file_path, uid, model, dim, vector, content_hash
FROM embeddings WHERE method = 'item';

DROP TABLE embeddings;

ALTER TABLE embeddings_new RENAME TO embeddings;
