package table_test

import (
	"os"
	"testing"
)

// Tests must not register their temp org fixtures in the user's real
// central index. Disable indexing for the whole package unless the
// caller explicitly set ORG_MCP_INDEX_DB.
func TestMain(m *testing.M) {
	if _, ok := os.LookupEnv("ORG_MCP_INDEX_DB"); !ok {
		os.Setenv("ORG_MCP_INDEX_DB", "off")
	}
	os.Exit(m.Run())
}
