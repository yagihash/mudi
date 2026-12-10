// Package prompt holds the system prompt mudi gives every claude session.
// What claude does with an issue is decided by this text, not by Go code.
package prompt

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

//go:embed system-prompt.md
var defaultPrompt string

// FileName is the name of the file that replaces the default prompt. It sits
// next to config.toml.
const FileName = "system-prompt.md"

// Load returns the system prompt passed with --append-system-prompt: the
// content of system-prompt.md in the directory of the config file configPath
// when it exists, otherwise the default. It is the only place that chooses.
// A file that cannot be read, or is empty or is not valid text (NUL, invalid
// UTF-8), is an error; mudi does not fall back to the default behind the
// user's back.
func Load(configPath string) (string, error) {
	path := filepath.Join(filepath.Dir(configPath), FileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return defaultPrompt, nil
	}
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(string(data)) == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return "", fmt.Errorf("%s is not valid text (invalid UTF-8 or a NUL byte)", path)
	}
	return string(data), nil
}

// Default returns the built-in system prompt.
func Default() string { return defaultPrompt }
