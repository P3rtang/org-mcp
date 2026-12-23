package mcp

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// LoadDotEnvFile reads KEY=value lines from dir/.env and sets
// each variable that is not already present in the environment —
// real environment variables (e.g. set by the harness launching
// the server) always win over file values. Missing or unreadable
// files are silently skipped: .env is an optional convenience.
// Blank lines and #-comments are ignored; values may be wrapped
// in single or double quotes. Lazily-read settings (the plain
// bullet marker, embedding model/URL, index path) pick values up
// whenever they are consulted. Called at startup (working
// directory) and at initialize time (client workspace).
func LoadDotEnvFile(dir string) {
	if dir == "" {
		return
	}
	file, err := os.Open(filepath.Join(dir, ".env"))
	if err != nil {
		return
	}
	defer file.Close()

	for key, value := range parseDotEnv(file) {
		if _, present := os.LookupEnv(key); !present {
			_ = os.Setenv(key, value)
		}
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
