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

//go:embed draft-prompt.md
var defaultDraftPrompt string

// FileName is the name of the file that replaces the default prompt. It sits
// next to config.toml.
const FileName = "system-prompt.md"

// DraftFileName is the name of the file that replaces the default prompt of
// the session that writes a new issue. It sits next to config.toml too.
const DraftFileName = "draft-prompt.md"

// Load returns the system prompt passed with --append-system-prompt: the
// content of system-prompt.md in the directory of the config file configPath
// when it exists, otherwise the default. load is the only place that chooses.
// A file that cannot be read, or is empty or is not valid text (NUL, invalid
// UTF-8), is an error; mudi does not fall back to the default behind the
// user's back.
func Load(configPath string) (string, error) {
	return load(configPath, FileName, defaultPrompt)
}

// LoadDraft is Load for the session that writes a new issue: draft-prompt.md,
// otherwise DefaultDraft.
func LoadDraft(configPath string) (string, error) {
	return load(configPath, DraftFileName, defaultDraftPrompt)
}

func load(configPath, name, def string) (string, error) {
	path := filepath.Join(filepath.Dir(configPath), name)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return def, nil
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

// DefaultDraft returns the built-in prompt of the session that writes an issue.
func DefaultDraft() string { return defaultDraftPrompt }
