CREATE TABLE IF NOT EXISTS files (
	path TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	-- Basename of the working directory of the server process that
	-- (re)indexed this file (e.g. "org-mcp"); the PROJECT column.
	project TEXT NOT NULL DEFAULT '',
	workspace_root TEXT NOT NULL DEFAULT '',
	mtime INTEGER NOT NULL,
	size INTEGER NOT NULL,
	missing INTEGER NOT NULL DEFAULT 0,
	-- Unix nanoseconds, like mtime above. SQLite type affinity has
	-- no timestamp type; INTEGER unix time is its documented format.
	indexed_at INTEGER NOT NULL
);

-- parent_uid is the recursive reference to the parent item (0/root
-- for top-level items); the hierarchical path is constructed from
-- it (recursive CTE in SQL, parent walk in Go) rather than stored.
CREATE TABLE IF NOT EXISTS items (
	file_path TEXT NOT NULL REFERENCES files(path),
	uid TEXT NOT NULL,
	parent_uid TEXT NOT NULL,
	-- SQLite has no ENUM types; CHECK is the equivalent domain
	-- constraint. Values are stable item categories (see index.go),
	-- not Go type names. A new item type must extend this list via a
	-- schema migration rather than falling into a catch-all.
	type TEXT NOT NULL CHECK (type IN ('header', 'bullet', 'text', 'table', 'codeblock')),
	level INTEGER NOT NULL,
	status TEXT NOT NULL,
	preview TEXT NOT NULL,
	content TEXT NOT NULL,
	content_hash TEXT NOT NULL,
	location INTEGER NOT NULL,
	PRIMARY KEY (file_path, uid)
);

CREATE INDEX IF NOT EXISTS idx_items_status ON items(status);
CREATE INDEX IF NOT EXISTS idx_items_file_location ON items(file_path, location);

CREATE TABLE IF NOT EXISTS item_tags (
	file_path TEXT NOT NULL,
	uid TEXT NOT NULL,
	tag TEXT NOT NULL,
	PRIMARY KEY (file_path, uid, tag),
	FOREIGN KEY (file_path, uid) REFERENCES items(file_path, uid)
);

CREATE INDEX IF NOT EXISTS idx_item_tags_tag ON item_tags(tag);

CREATE TABLE IF NOT EXISTS embeddings (
	file_path TEXT NOT NULL,
	uid TEXT NOT NULL,
	model TEXT NOT NULL,
	-- Embedding rendering method: 'item' (own content) or
	-- 'depth1' (item + direct children, for items with
	-- children). Such items carry both rows under distinct
	-- methods.
	method TEXT NOT NULL DEFAULT 'item',
	dim INTEGER NOT NULL,
	vector BLOB NOT NULL,
	content_hash TEXT NOT NULL,
	PRIMARY KEY (file_path, uid, model, method),
	-- FK to files only, not items: reindexing deletes/reinserts items
	-- within a transaction, and still-valid embeddings must survive
	-- that; stale ones are pruned by content hash instead.
	FOREIGN KEY (file_path) REFERENCES files(path)
);
