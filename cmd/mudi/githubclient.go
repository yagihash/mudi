package main

import (
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/runner"
)

// The screen and the session runner both stay open for longer than gh's
// token lives, so both reach GitHub through a github.Client, which reads the
// token again by itself (github.NewClient). These are the only places that
// make one; a test gives the options a fake GitHub and a token reader.

// screenClient makes the client of the screen.
func screenClient(o github.Options) func() (*github.Client, error) {
	return func() (*github.Client, error) { return github.NewClient(o) }
}

// sessionGitHub makes the GitHub of the session runner.
func sessionGitHub(o github.Options) func() (runner.Publisher, error) {
	return func() (runner.Publisher, error) { return github.NewClient(o) }
}
