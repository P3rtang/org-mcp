package mcp

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// .env loading, layered by ascending precedence:
//
//	global config (<UserConfigDir>/org-mcp/.env)
//	  < local .env (working directory at startup, then the
//	    client workspace at initialize time)
//	  < variables already set in the real environment
//
// LoadDotEnvFile therefore never overrides a variable that was
// present before any file loaded, but a later (more local) file
// may override values an earlier (more global) file set. Keys set
// from files are tracked in dotEnvFileKeys to tell the two apart.
var (
	dotEnvMu       sync.Mutex
	dotEnvFileKeys = map[string]bool{}
)

// GlobalConfigDir is the per-user configuration directory:
// %AppData%\org-mcp on Windows, $XDG_CONFIG_HOME/org-mcp or
// ~/.config/org-mcp elsewhere (os.UserConfigDir semantics).
func GlobalConfigDir() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "org-mcp")
}

// LoadDotEnvFile reads KEY=value lines from dir/.env and sets
// each variable that is not already provided by the real
// environment (values previously set from another .env file may
// be overridden — see the layering above). Missing or unreadable
// files are silently skipped: .env is an optional convenience.
// Blank lines and #-comments are ignored; values may be wrapped
// in single or double quotes. Lazily-read settings (the plain
// bullet marker, embedding model/URL, index path) pick values up
// whenever they are consulted.
func LoadDotEnvFile(dir string) {
	if dir == "" {
		return
	}
	file, err := os.Open(filepath.Join(dir, ".env"))
	if err != nil {
		return
	}
	defer file.Close()

	dotEnvMu.Lock()
	defer dotEnvMu.Unlock()
	for key, value := range parseDotEnv(file) {
		if _, present := os.LookupEnv(key); present && !dotEnvFileKeys[key] {
			continue
		}
		_ = os.Setenv(key, value)
		dotEnvFileKeys[key] = true
	}
}

func parseDotEnv(file *os.File) map[string]string {
	values := map[string]string{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}
		if key != "" {
			values[key] = value
		}
	}
	return values
}
