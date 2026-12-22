package indexdb

import _ "embed"

// Schema is the index database schema (schema.sql), executed when the
// index is opened. Kept next to the sqlc queries so the schema the
// generated code compiles against is the schema that gets created.
//
//go:embed schema.sql
var Schema string
