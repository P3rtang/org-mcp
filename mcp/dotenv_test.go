package mcp

import (
	"os"
	"path/filepath"
	"testing"
)

// dotEnvSubject is the interface under test: .env loading into the
// process environment (existing variables win).
type dotEnvSubject interface {
	load(dir string)
	get(key string) string
}

type dotEnvRunner struct{}

func (dotEnvRunner) load(dir string)       { LoadDotEnvFile(dir) }
func (dotEnvRunner) get(key string) string { return os.Getenv(key) }

type dotEnvCase struct {
	caseName string
	content  string
	key      string
	want     string
}

func (c dotEnvCase) name() string { return c.caseName }

func (c dotEnvCase) run(t *testing.T) {
	t.Helper()
	t.Setenv("ORG_MCP_DOTENV_TEST_KEY", "")
	_ = os.Unsetenv("ORG_MCP_DOTENV_TEST_KEY")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(c.content), 0o644); err != nil {
		t.Fatal(err)
	}
	subject := dotEnvSubject(dotEnvRunner{})
	subject.load(dir)
	if got := subject.get(c.key); got != c.want {
		t.Errorf("after loading %q: %s = %q, want %q", c.content, c.key, got, c.want)
	}
}

func TestLoadDotEnvFile(t *testing.T) {
	cases := []dotEnvCase{
		{"plain value", "ORG_MCP_DOTENV_TEST_KEY=hello\n", "ORG_MCP_DOTENV_TEST_KEY", "hello"},
		{"double quoted value", `ORG_MCP_DOTENV_TEST_KEY="hello world"` + "\n", "ORG_MCP_DOTENV_TEST_KEY", "hello world"},
		{"single quoted value", "ORG_MCP_DOTENV_TEST_KEY='hi'\n", "ORG_MCP_DOTENV_TEST_KEY", "hi"},
		{"comments and blanks ignored", "# comment\n\nORG_MCP_DOTENV_TEST_KEY=x\n", "ORG_MCP_DOTENV_TEST_KEY", "x"},
		{"other keys loaded too", "OTHER_KEY=1\nORG_MCP_DOTENV_TEST_KEY=y\n", "ORG_MCP_DOTENV_TEST_KEY", "y"},
		{"spaces around equals", "ORG_MCP_DOTENV_TEST_KEY = spaced \n", "ORG_MCP_DOTENV_TEST_KEY", "spaced"},
		{"missing file is silent", "", "ORG_MCP_DOTENV_TEST_KEY", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) { tc.run(t) })
	}

	t.Run("existing environment wins", func(t *testing.T) {
		t.Setenv("ORG_MCP_DOTENV_REAL_KEY", "real-env")
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("ORG_MCP_DOTENV_REAL_KEY=from-file\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		LoadDotEnvFile(dir)
		if got := os.Getenv("ORG_MCP_DOTENV_REAL_KEY"); got != "real-env" {
			t.Errorf("existing env overridden: got %q, want real-env", got)
		}
	})
}

// Precedence, lowest to highest: global config .env, then a more
// local .env (cwd/workspace), then the real environment. Each
// case uses a fresh key so file-loaded state cannot leak between
// scenarios.
type dotEnvPrecedenceCase struct {
	caseName string
	global   string
	local    string
	realEnv  string // "" = unset
	want     string
}

func (c dotEnvPrecedenceCase) name() string { return c.caseName }

func TestLoadDotEnvPrecedence(t *testing.T) {
	cases := []dotEnvPrecedenceCase{
		{"global only", "global", "", "", "global"},
		{"local overrides global", "global", "local", "", "local"},
		{"real env wins over both files", "global", "local", "real", "real"},
		{"local only", "", "local", "", "local"},
	}
	for i, tc := range cases {
		t.Run(tc.name(), func(t *testing.T) {
			key := "ORG_MCP_DOTENV_PREC_" + string(rune('A'+i))
			_ = os.Unsetenv(key)
			if tc.realEnv != "" {
				t.Setenv(key, tc.realEnv)
			}
			for _, value := range []string{tc.global, tc.local} {
				if value == "" {
					continue
				}
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(key+"="+value+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				LoadDotEnvFile(dir)
			}
			if got := os.Getenv(key); got != tc.want {
				t.Errorf("precedence: got %q, want %q", got, tc.want)
			}
		})
	}
}
