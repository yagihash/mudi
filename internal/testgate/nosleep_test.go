package testgate

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// sleeping matches a wait on the clock: Go's time.Sleep, or the shell's sleep
// in a fake claude script.
var sleeping = regexp.MustCompile(`time\.Sleep\(|\bsleep [0-9]`)

// allowed lists the files that may still wait on the clock, and how many such
// lines each may hold. Every one is a poll of something observable under a
// deadline (the sleep only paces the polling; the test does not depend on how
// long it is). A wait that stands in for an event — "give it time to
// happen" — belongs in none of these: signal it through a file or a pipe (see
// Wait and Release), or wait for the state to show it.
var allowed = map[string]struct {
	n      int
	reason string
}{
	"cmd/mudi/screen_test.go":          {1, "pump.until polls the screen's View under a deadline while no command is pending"},
	"internal/actions/actions_test.go": {3, "waitKind, waitCalls and waitEnded poll a session's state under a deadline"},
	"internal/launch/draft_test.go":    {1, "wait polls the state of the draft under a deadline"},
	"internal/launch/launch_test.go":   {3, "waitKind-style polls of a session record under a deadline"},
	"internal/launch/main_test.go":     {2, "reaping polls whether the runner groups are gone, under a deadline"},
	"internal/launch/queue_test.go":    {1, "waitCalls polls the fake claude's call log under a deadline"},
	"internal/runner/runner_test.go":   {1, "polls whether the child of a stopped claude is gone, under a deadline"},
	"internal/runner/stop_test.go":     {2, "polls whether the child of a claude the user stopped is gone, and whether the runner read a result, under a deadline"},
	"internal/reload/reload_test.go":   {6, "waitCalls, waitNoneBusy and the screen helpers poll observable state under a deadline"},
}

// TestNoNewSleepsInTests fails when a test or a fake script waits on the clock
// outside the allow list: time makes tests slow, and flaky on a loaded
// machine. Run from the repository root's go test ./... like any test.
func TestNoNewSleepsInTests(t *testing.T) {
	root := filepath.Join("..", "..")
	seen := map[string]int{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		// Test files and the code that only tests use: the fake GitHub, and
		// this package's gate.
		if !strings.HasSuffix(rel, ".go") || !(strings.HasSuffix(rel, "_test.go") || strings.Contains(rel, "githubtest/") || strings.HasPrefix(rel, "internal/testgate/")) {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(b), "\n") {
			if sleeping.MatchString(line) && !strings.Contains(line, "sleeping = regexp") && !isGuardSource(rel) {
				seen[rel]++
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for file, n := range seen {
		a, ok := allowed[file]
		switch {
		case !ok:
			t.Errorf("%s waits on the clock %d time(s): signal through a file or pipe (testgate), or poll state; add to allowed only with a reason", file, n)
		case n > a.n:
			t.Errorf("%s has %d waits on the clock, %d allowed (%s)", file, n, a.n, a.reason)
		}
	}
	for file, a := range allowed {
		if seen[file] < a.n {
			t.Errorf("%s allows %d waits on the clock but has %d: lower the allow list", file, a.n, seen[file])
		}
	}
}

// isGuardSource skips this file: it names the patterns.
func isGuardSource(rel string) bool { return rel == "internal/testgate/nosleep_test.go" }
