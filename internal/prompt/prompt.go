// Package prompt holds the system prompt mudi gives every claude session.
// What claude does with an issue is decided by this text, not by Go code.
package prompt

import _ "embed"

//go:embed system-prompt.md
var system string

// System returns the system prompt passed with --append-system-prompt.
func System() string { return system }
