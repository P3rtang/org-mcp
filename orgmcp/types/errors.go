package orgmcp_types

const (
	NO_CHILDREN         = "ERROR | [%T]: with UID `%s` cannot have children."
	DUPLICATE_UID       = "ERROR | [%T]: with UID `%s` already contains a child with UID `%s`. Either update the existing item or choose a new `Name` to insert."
	DUPLICATE_FILE_UID  = "ERROR | [%T]: duplicate item UID `%s` (already used by %T). Choose a unique ID or update the existing item."
	COLUMN_OUT_OF_RANGE = "ERROR | [%T]: with UID `%s`, the column specified is out of range, column length: %d, got: %d"
	ROW_NEGATIVE        = "ERROR | row must not be negative (got %d); row 0 is directly below the table header"

	// Validation errors raised by the manage_*/query tools. Kept as
	// catalogue constants (like ROW_NEGATIVE) so messages stay
	// consistent and tests can assert on the exact template via
	// fmt.Sprintf(CONST, args...) instead of substring matching.
	INVALID_HEADER_STATUS      = "ERROR | invalid header status `%s`; expected one of TODO, NEXT, PROG, REVW, DONE, DELG, NONE (or omit the field)"
	INVALID_TAG                = "ERROR | invalid tag `%s`; tags must be non-empty and contain no whitespace, commas or colons"
	MULTILINE_CONTENT          = "ERROR | %s content must not contain newlines; use manage_text for multi-line body text"
	EMPTY_CONTENT              = "ERROR | content must not be empty when adding a %s"
	EMPTY_UPDATE_CONTENT       = "ERROR | content must not be empty when updating a %s; omit the field to keep the current content"
	INVALID_CHECKBOX           = "ERROR | invalid checkbox value `%s`; expected None, Unchecked or Checked"
	ITEM_NOT_OF_TYPE           = "ERROR | UID `%s` does not correspond to a %s"
	INVALID_TABLE_CELL         = "ERROR | table cells must not contain newlines; got cell `%s`"
	DUPLICATE_COLUMN_NAME      = "ERROR | column name `%s` already exists in table `%s`; column names must be unique"
	EMPTY_COLUMN_NAME          = "ERROR | column name must not be empty"
	TOO_MANY_CELLS             = "ERROR | row has %d cells but table `%s` has only %d columns; extra cells would be lost"
	EMPTY_TABLE_HEADER         = "ERROR | table header row must have at least one non-empty cell"
	ROW_INSERT_OUT_OF_RANGE    = "ERROR | insert row %d out of range; table `%s` has %d content rows (insert at row %d to append)"
	DUPLICATE_NAME             = "ERROR | name `%s` already exists under parent `%s`; update the existing item or choose a new name"
	INVALID_SCHEDULE_KEYWORD   = "ERROR | unknown schedule keyword `%s`; expected SCHEDULED, DEADLINE or CLOSED"
	EMPTY_SQL_QUERY            = "ERROR | query must not be empty; provide a SELECT statement"
	DEPTH_NEGATIVE             = "ERROR | depth must not be negative (got %d); use 0 for matches only or omit for the default of 1"
	LIMIT_NEGATIVE             = "ERROR | limit must not be negative (got %d); omit it for the default of 100, or set 0 for no limit"
	OFFSET_NEGATIVE            = "ERROR | offset must not be negative (got %d)"
	TOP_N_NEGATIVE             = "ERROR | top_n must not be negative (got %d); omit it for the default of %d"
	QUERY_EMBED_FAILED         = "ERROR | embedding the query failed (check ORG_MCP_OLLAMA_URL and ORG_MCP_EMBED_MODEL): %w"
	INVALID_MIGRATE_DIRECTION  = "ERROR | org-mcp migrate-index: invalid direction `%s`; expected up or down"
	MIGRATE_ROLLBACK_FAILED    = "ERROR | org-mcp migrate-index: failed to roll back migration: %v"
	EMBED_PARSE_FAILED         = "ERROR | org-mcp embed: failed to parse %s: %v"
	EMBED_GENERATE_FAILED      = "ERROR | org-mcp embed: failed to generate embeddings for %s: %v"
	INVALID_EXPORT_DETAIL      = "ERROR | org-mcp export: invalid detail `%s`; expected full or clean"
	SQL_TABLE_DROPPED          = "ERROR | SQL statement dropped table `%s`; refusing to read back a dropped table - use DELETE to remove rows instead"
	SQL_AMBIGUOUS_ALIAS        = "ERROR | SQL statement modified multiple table aliases (%s) differently; refusing ambiguous read-back - target one table name per statement"
	INVALID_HEADER_AGGREGATION = "ERROR | invalid header_aggregation `%s`; expected none, max or topk"
	INVALID_EMBEDDING_METHOD   = "ERROR | invalid embedding_method `%s`; expected depth1 or node"
	HEADER_TOPK_NEGATIVE       = "ERROR | header_topk must not be negative (got %d); omit it for the default of 3"
)
