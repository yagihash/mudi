// Package launch opens an issue in a herdr worktree and starts Claude Code
// there.
//
// The worktree for an issue is a herdr worktree workspace on the branch
// BranchName(issue). If that worktree already exists (git lists it) it is
// opened again; otherwise it is created from the clone's default branch
// (origin/HEAD), or from the clone's HEAD when the clone has no origin/HEAD.
// Claude Code
// is then started in the workspace's root pane with `herdr agent start`,
// which takes the agent arguments as an argv list, so the prompts never pass
// through a shell string.
package launch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/yagihash/mudi/internal/ghauth"
)

// Runner runs an external command and returns its standard output. It is the
// same shape as ghauth.Runner; tests replace it.
type Runner = ghauth.Runner

// Issue identifies the issue to work on.
type Issue struct {
	Owner  string
	Name   string
	Number int
	URL    string
}

// Request is everything Launch needs.
type Request struct {
	// ClonePath is the local clone of the issue's repository.
	ClonePath string
	Issue     Issue
	// SystemPrompt is appended to Claude Code's system prompt.
	SystemPrompt string
	// Instruction is the first prompt given to Claude Code.
	Instruction string
}

// Result describes what Launch did.
type Result struct {
	Branch string
	PaneID string
	// Reused is true when the issue's worktree already existed.
	Reused bool
}

// BranchName is the branch of the worktree for an issue. It is the only
// place that names it.
func BranchName(n int) string {
	return "mudi/issue-" + strconv.Itoa(n)
}

// AgentName is the herdr agent name for an issue's Claude Code. herdr
// requires [a-z][a-z0-9_-]{0,31}.
func AgentName(n int) string {
	return "mudi-issue-" + strconv.Itoa(n)
}

// ErrAlreadyRunning is returned (wrapped) when the issue's worktree pane
// already has Claude Code running.
var ErrAlreadyRunning = errors.New("claude code is already running")

// ClaudeArgs returns the arguments passed to claude. This is the one place
// that knows which flags carry the system prompt and the first prompt. The
// first prompt follows "--" so that one starting with "-" is not read as a
// flag.
func ClaudeArgs(systemPrompt, instruction string) []string {
	args := []string{"--append-system-prompt", systemPrompt}
	if instruction != "" {
		args = append(args, "--", instruction)
	}
	return args
}

// Launch opens (or creates) the worktree of the issue and starts Claude Code
// in its root pane. A nil run uses ghauth.ExecRunner.
func Launch(ctx context.Context, run Runner, req Request) (Result, error) {
	if run == nil {
		run = ghauth.ExecRunner
	}
	if req.ClonePath == "" {
		return Result{}, errors.New("launch: clone path is empty")
	}
	if req.Issue.Number <= 0 {
		return Result{}, errors.New("launch: issue number is missing")
	}
	branch := BranchName(req.Issue.Number)
	res := Result{Branch: branch}

	// `herdr worktree open` fails for any reason, and its error text does
	// not say "no such worktree", so ask git whether the branch has one.
	exists, err := hasWorktree(ctx, run, req.ClonePath, branch)
	if err != nil {
		return res, err
	}
	var out []byte
	if exists {
		res.Reused = true
		out, err = run(ctx, "herdr", "worktree", "open", "--cwd", req.ClonePath, "--branch", branch, "--no-focus")
		if err != nil {
			return res, herdrErr("open worktree "+branch, err)
		}
	} else {
		args := []string{"worktree", "create", "--cwd", req.ClonePath, "--branch", branch}
		if base := defaultBase(ctx, run, req.ClonePath); base != "" {
			args = append(args, "--base", base)
		}
		args = append(args, "--no-focus")
		out, err = run(ctx, "herdr", args...)
		if err != nil {
			return res, herdrErr("create worktree "+branch, err)
		}
	}

	pane, err := rootPane(out)
	if err != nil {
		return res, fmt.Errorf("herdr worktree %s: %w", branch, err)
	}
	res.PaneID = pane

	args := []string{"agent", "start", AgentName(req.Issue.Number), "--kind", "claude", "--pane", pane, "--"}
	args = append(args, ClaudeArgs(req.SystemPrompt, req.Instruction)...)
	if _, err := run(ctx, "herdr", args...); err != nil {
		// A reused pane may already run Claude Code; the agent is named
		// after the issue, so `agent get` succeeds exactly then.
		if res.Reused {
			if _, getErr := run(ctx, "herdr", "agent", "get", AgentName(req.Issue.Number)); getErr == nil {
				return res, fmt.Errorf("issue #%d: %w in pane %s (agent %s); use that pane", req.Issue.Number, ErrAlreadyRunning, pane, AgentName(req.Issue.Number))
			}
		}
		return res, herdrErr("start claude in pane "+pane, err)
	}
	return res, nil
}

// hasWorktree reports whether a git worktree of the clone has branch checked
// out.
func hasWorktree(ctx context.Context, run Runner, clone, branch string) (bool, error) {
	out, err := run(ctx, "git", "-C", clone, "worktree", "list", "--porcelain")
	if err != nil {
		return false, fmt.Errorf("git: list worktrees of %s: %w", clone, err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) == "branch refs/heads/"+branch {
			return true, nil
		}
	}
	return false, nil
}

// defaultBase returns the clone's default branch as origin/<name>, or "" when
// the clone has no origin/HEAD.
func defaultBase(ctx context.Context, run Runner, clone string) string {
	out, err := run(ctx, "git", "-C", clone, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func herdrErr(what string, err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("herdr not found on PATH: install herdr (https://herdr.dev) to launch issues (%s): %w", what, err)
	}
	return fmt.Errorf("herdr: %s: %w", what, err)
}

// rootPane extracts .result.root_pane.pane_id from a herdr worktree response.
func rootPane(out []byte) (string, error) {
	var resp struct {
		Result struct {
			RootPane struct {
				PaneID string `json:"pane_id"`
			} `json:"root_pane"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return "", fmt.Errorf("unexpected response: %w", err)
	}
	id := strings.TrimSpace(resp.Result.RootPane.PaneID)
	if id == "" {
		return "", errors.New("response has no result.root_pane.pane_id")
	}
	return id, nil
}
