// Package testgate lets a test hold a fake claude (a shell script) until the
// test says go, without polling the clock: the script blocks reading a named
// pipe, and Release writes to it. Tests only; unix only, like the fake scripts.
package testgate

import (
	"errors"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
)

var (
	mu   sync.Mutex
	held []*os.File // see Release
)

// Wait is the shell for a fake claude to block until Release(path) runs. The
// pipe is made by whichever side comes first, so the order does not matter.
func Wait(path string) string {
	return waitOn(shellQuote(path))
}

// WaitInDir is Wait for a gate named prefix plus the base name of the
// script's working directory (one gate per worktree).
func WaitInDir(prefix string) string {
	return waitOn(shellQuote(prefix) + `"$(basename "$PWD")"`)
}

func waitOn(word string) string {
	return "g=" + word + "; [ -p \"$g\" ] || mkfifo \"$g\" 2>/dev/null; read _ < \"$g\"\n"
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Release lets every present and future wait on path through. The pipe stays
// open for writing until the test binary exits (a closed pipe drops what it
// holds, which a fake claude that has not opened it yet would miss, even
// during a test's cleanup); many lines are written, so each later run of a
// fake claude on the same gate also passes.
func Release(t testing.TB, path string) {
	t.Helper()
	if err := syscall.Mkfifo(path, 0o600); err != nil && !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	held = append(held, f)
	mu.Unlock()
	if _, err := f.WriteString(strings.Repeat("\n", 64)); err != nil {
		t.Fatal(err)
	}
}
