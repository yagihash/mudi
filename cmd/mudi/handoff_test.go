package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/prompt"
)

const paneJSON = `{"result":{"root_pane":{"pane_id":"w1:p1"}}}`

var testIssue = github.Issue{Number: 7, URL: "https://github.com/octo/a/issues/7", Repo: github.Repo{Owner: "octo", Name: "a"}}

// fakeRun records commands; it creates the clone directory when `gh repo
// clone` runs, and answers herdr like the real thing.
type fakeRun struct {
	calls [][]string
	// hasWorktree makes `git worktree list` report the issue's branch.
	hasWorktree bool
}

func (f *fakeRun) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	switch {
	case name == "gh" && args[0] == "repo":
		return nil, os.MkdirAll(filepath.Join(args[3], ".git"), 0o755)
	case name == "git" && args[2] == "worktree":
		if f.hasWorktree {
			return []byte("worktree /w\nbranch refs/heads/mudi/issue-7\n"), nil
		}
		return []byte("worktree /c\nbranch refs/heads/main\n"), nil
	case name == "git" && args[2] == "symbolic-ref":
		return []byte("origin/main\n"), nil
	case name == "herdr" && args[1] == "open":
		return []byte(paneJSON), nil
	case name == "herdr" && args[1] == "create":
		return []byte(paneJSON), nil
	}
	return nil, nil
}

func TestHandoffClonesThenLaunches(t *testing.T) {
	root := t.TempDir()
	clone := filepath.Join(root, "github.com", "octo", "a")
	f := &fakeRun{}
	msg, err := newHandoff(f.run, config.Config{GhqRoot: root})(context.Background(), testIssue)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "w1:p1") {
		t.Errorf("msg = %q", msg)
	}
	want := [][]string{
		{"gh", "repo", "clone", "octo/a", clone},
		{"git", "-C", clone, "worktree", "list", "--porcelain"},
		{"git", "-C", clone, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"},
		{"herdr", "worktree", "create", "--cwd", clone, "--branch", "mudi/issue-7", "--base", "origin/main", "--no-focus"},
		{"herdr", "agent", "start", "mudi-issue-7", "--kind", "claude", "--pane", "w1:p1", "--",
			"--append-system-prompt", prompt.Default(), "--", prompt.InitialInstruction(testIssue.URL)},
	}
	if !reflect.DeepEqual(f.calls, want) {
		t.Errorf("calls:\n got %q\nwant %q", f.calls, want)
	}
}

func TestHandoffExistingCloneSkipsClone(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "github.com", "octo", "a", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := &fakeRun{hasWorktree: true}
	if _, err := newHandoff(f.run, config.Config{GhqRoot: root})(context.Background(), testIssue); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls {
		if c[0] == "gh" {
			t.Errorf("unexpected clone: %q", c)
		}
	}
	if len(f.calls) != 3 || f.calls[1][2] != "open" || f.calls[2][1] != "agent" {
		t.Errorf("calls = %q", f.calls)
	}
}

func TestHandoffUsesGhqRootCommand(t *testing.T) {
	root := t.TempDir()
	f := &fakeRun{}
	run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "ghq" {
			f.calls = append(f.calls, []string{name})
			return []byte(root + "\n"), nil
		}
		return f.run(ctx, name, args...)
	}
	if _, err := newHandoff(run, config.Config{})(context.Background(), testIssue); err != nil {
		t.Fatal(err)
	}
	if f.calls[0][0] != "ghq" || f.calls[1][0] != "gh" || f.calls[1][4] != filepath.Join(root, "github.com", "octo", "a") {
		t.Errorf("calls = %q", f.calls)
	}
}

func TestHandoffCustomSystemPrompt(t *testing.T) {
	p := filepath.Join(t.TempDir(), "p.md")
	if err := os.WriteFile(p, []byte("custom prompt"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fakeRun{}
	if _, err := newHandoff(f.run, config.Config{GhqRoot: t.TempDir(), SystemPromptFile: p})(context.Background(), testIssue); err != nil {
		t.Fatal(err)
	}
	last := f.calls[len(f.calls)-1]
	if last[len(last)-3] != "custom prompt" || last[len(last)-4] != "--append-system-prompt" {
		t.Errorf("claude args = %q", last)
	}
}

func TestHandoffErrors(t *testing.T) {
	f := &fakeRun{}
	_, err := newHandoff(f.run, config.Config{GhqRoot: t.TempDir(), SystemPromptFile: "/nonexistent/p.md"})(context.Background(), testIssue)
	if err == nil || !strings.Contains(err.Error(), "system prompt") {
		t.Errorf("err = %v", err)
	}
	if len(f.calls) != 0 {
		t.Errorf("commands ran despite the prompt error (clone must wait): %q", f.calls)
	}

	fail := func(_ context.Context, name string, _ ...string) ([]byte, error) {
		if name == "gh" {
			return nil, errors.New("clone failed")
		}
		return nil, nil
	}
	if _, err := newHandoff(fail, config.Config{GhqRoot: t.TempDir()})(context.Background(), testIssue); err == nil || !strings.Contains(err.Error(), "clone failed") {
		t.Errorf("err = %v", err)
	}
}
