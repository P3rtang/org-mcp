package orgmcp_types

// SourceFormat identifies the source syntax an OrgFile was parsed from.
type SourceFormat int

const (
	OrgSourceFormat SourceFormat = iota
	MarkdownSourceFormat
)
