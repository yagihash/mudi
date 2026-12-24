package runner

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/yagihash/mudi/internal/session"
)

// userAlone fails the test when the session directory of dir, or a file in
// it, can be read by another user. The umask is the usual one, which lets
// others read, so the modes come from mudi alone.
func userAlone(t *testing.T, dir string, want ...string) {
	t.Helper()
	fi, err := os.Stat(session.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o700 {
		t.Errorf("the directory is %o, want 700", got)
	}
	for _, name := range want {
		fi, err := os.Stat(filepath.Join(session.Dir(dir), name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := fi.Mode().Perm(); got != 0o600 {
			t.Errorf("%s is %o, want 600", name, got)
		}
	}
	entries, err := os.ReadDir(session.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s is %o: open to other users", e.Name(), info.Mode().Perm())
		}
	}
}

func openUmask(t *testing.T) {
	t.Helper()
	old := syscall.Umask(0o022)
	t.Cleanup(func() { syscall.Umask(old) })
}

// What claude wrote of a session is the user's alone: it holds the files
// claude read and what its commands printed.
func TestRunLeavesItsFilesToTheUserAlone(t *testing.T) {
	openUmask(t)
	wt := worktree(t)
	fakeClaude(t, []string{initLine, midLine, resultQuestion}, 0)
	if _, err := Run(context.Background(), Options{Worktree: wt, Prompt: "do it", SystemPrompt: "be nice"}); err != nil {
		t.Fatal(err)
	}
	userAlone(t, wt, filepath.Base(session.Path(wt)), filepath.Base(session.OutputPath(wt)), filepath.Base(session.TimesPath(wt)))

	// The answer to its question, and the run that takes it.
	fakeClaude(t, []string{initLine, resultQuestion}, 0)
	if _, err := Run(context.Background(), Options{Worktree: wt, Prompt: "this one", SystemPrompt: "be nice", Mode: session.ModeAnswer}); err != nil {
		t.Fatal(err)
	}
	userAlone(t, wt, filepath.Base(session.AnswersPath(wt)))
}

func TestRunDraftLeavesItsFilesToTheUserAlone(t *testing.T) {
	openUmask(t)
	dir := worktree(t)
	fakeClaude(t, []string{resultDraft}, 0)
	if _, err := RunDraft(context.Background(), DraftOptions{Dir: dir, Prompt: "go", SystemPrompt: "sp", Exe: "mudi"}); err != nil {
		t.Fatal(err)
	}
	userAlone(t, dir, filepath.Base(session.Path(dir)), filepath.Base(session.OutputPath(dir)), filepath.Base(session.RunLockPath(dir)))
}
