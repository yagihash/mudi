// Package config reads mudi's configuration file and turns it into the
// search query that selects the issues mudi lists.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// FileName is the name of the configuration file inside the mudi config
// directory.
const FileName = "config.json"

// DefaultBaseQuery is the default scope of the search.
//
// PROVISIONAL: the real default scope is not decided yet. It is kept in this
// one constant so it can be changed in one place.
const DefaultBaseQuery = "user:yagihash"

// DefaultExcludeLabels returns the labels whose issues are hidden by default.
func DefaultExcludeLabels() []string {
	return []string{"needs_human", "unclear_description"}
}

// Config is mudi's configuration.
type Config struct {
	// BaseQuery is the part of the GitHub search query that narrows the scope
	// (for example "user:octo" or "repo:octo/a").
	BaseQuery string `json:"base_query"`
	// ExcludeLabels lists labels; issues with any of them are not listed.
	ExcludeLabels []string `json:"exclude_labels"`
	// GhqRoot is the root directory of the local clones. Empty means the
	// output of `ghq root`.
	GhqRoot string `json:"ghq_root"`
	// SystemPromptFile is the path of a file that replaces the embedded
	// default system prompt for Claude Code. Empty means the default.
	SystemPromptFile string `json:"system_prompt_file"`
}

// Default returns the configuration used when no file exists.
func Default() Config {
	return Config{BaseQuery: DefaultBaseQuery, ExcludeLabels: DefaultExcludeLabels()}
}

// Path returns the configuration file path: $XDG_CONFIG_HOME/mudi/config.json,
// or <home>/.config/mudi/config.json when XDG_CONFIG_HOME is empty. getenv and
// homeDir are injected so callers (and tests) control the environment.
func Path(getenv func(string) string, homeDir func() (string, error)) (string, error) {
	if dir := getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "mudi", FileName), nil
	}
	home, err := homeDir()
	if err != nil {
		return "", fmt.Errorf("config: find home directory: %w", err)
	}
	return filepath.Join(home, ".config", "mudi", FileName), nil
}

// LoadDefault loads the configuration from its standard location using the
// real environment.
func LoadDefault() (Config, error) {
	path, err := Path(os.Getenv, os.UserHomeDir)
	if err != nil {
		return Config{}, err
	}
	return Load(path)
}

// Load reads the file at path. A missing file yields Default(); fields that
// the file does not set keep their defaults. Malformed JSON and unknown fields
// are errors. An explicit empty "exclude_labels" list excludes nothing.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	cfg := Default()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var raw struct {
		BaseQuery     *string  `json:"base_query"`
		ExcludeLabels []string `json:"exclude_labels"`
		GhqRoot       *string  `json:"ghq_root"`
		SystemPrompt  *string  `json:"system_prompt_file"`
	}
	if err := dec.Decode(&raw); err != nil {
		return Config{}, fmt.Errorf("config: parse %s: %w", path, err)
	}
	if dec.More() {
		return Config{}, fmt.Errorf("config: parse %s: unexpected data after the JSON object", path)
	}
	if raw.BaseQuery != nil {
		cfg.BaseQuery = *raw.BaseQuery
	}
	if raw.ExcludeLabels != nil {
		cfg.ExcludeLabels = raw.ExcludeLabels
	}
	for _, l := range cfg.ExcludeLabels {
		if strings.ContainsAny(l, "\"\\") {
			return Config{}, fmt.Errorf("config: parse %s: exclude_labels: label %q contains a quote or a backslash, which a GitHub search query cannot express", path, l)
		}
	}
	if raw.GhqRoot != nil {
		cfg.GhqRoot = *raw.GhqRoot
	}
	if raw.SystemPrompt != nil {
		cfg.SystemPromptFile = *raw.SystemPrompt
	}
	return cfg, nil
}

// Query builds the search query for github.Client.SearchIssues: open issues
// in the base scope without any of the excluded labels.
func (c Config) Query() string {
	parts := []string{"is:open", "is:issue"}
	if q := strings.TrimSpace(c.BaseQuery); q != "" {
		parts = append(parts, q)
	}
	for _, l := range c.ExcludeLabels {
		parts = append(parts, fmt.Sprintf("-label:%q", l))
	}
	return strings.Join(parts, " ")
}
