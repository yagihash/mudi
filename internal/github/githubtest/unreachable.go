package githubtest

import "testing"

// Unreachable keeps the processes a test starts from reaching GitHub. A
// runner process makes a GitHub client of its own, always for github.com, and
// can not be given the in-process fake. So it gets a token, without which it
// does not start, and a proxy nothing listens on: every request it sends
// fails at once. A result with something to write fails, and a session with
// nothing to write does not mind.
//
// The proxy is for every HTTPS request of every process the test starts from
// then on. So a test builds its programs first: go build may fetch a module.
func Unreachable(t testing.TB) {
	t.Helper()
	t.Setenv("GH_TOKEN", "x")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	// Go takes the first of NO_PROXY and no_proxy that is not empty. Neither
	// may keep GitHub's hosts away from the proxy.
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
}
