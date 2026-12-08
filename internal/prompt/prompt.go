// Package prompt provides the system prompt and the first instruction that
// mudi gives to Claude Code.
//
// The system prompt is where the behaviour of Claude Code on an issue is
// defined. The default is embedded from default.md; a file can replace it.
package prompt

import (
	_ "embed"
	"fmt"
	"os"
)

//go:embed default.md
var defaultPrompt string

// Default returns the embedded default system prompt.
func Default() string { return defaultPrompt }

// Load returns the system prompt. An empty path gives the default; otherwise
// the file at path is read, and a missing or unreadable file is an error.
func Load(path string) (string, error) {
	if path == "" {
		return defaultPrompt, nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read system prompt: %w", err)
	}
	return string(b), nil
}

// InitialInstruction is the first message sent to Claude Code: it hands over
// the issue and leaves the handling to the system prompt.
func InitialInstruction(issueURL string) string {
	return fmt.Sprintf("Handle this GitHub issue: %s", issueURL)
}
