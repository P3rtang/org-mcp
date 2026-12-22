package sqlite

import (
	"os"
	"testing"
)

// Default to indexing disabled so no test can accidentally touch the
// user's real central index; the lifecycle test opts into its own temp
// DB via t.Setenv.
func TestMain(m *testing.M) {
	if _, ok := os.LookupEnv("ORG_MCP_INDEX_DB"); !ok {
		os.Setenv("ORG_MCP_INDEX_DB", "off")
	}
	os.Exit(m.Run())
}
