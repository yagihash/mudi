// Package launch opens an issue in a herdr worktree and starts Claude Code
// there.
//
// The worktree for an issue is a herdr worktree workspace on the branch
// BranchName(issue). If that worktree already exists it is opened again;
// otherwise it is created from the repository's default branch. Claude Code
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

// ClaudeArgs returns the arguments passed to claude. This is the one place
// that knows which flags carry the system prompt and the first prompt.
func ClaudeArgs(systemPrompt, instruction string) []string {
	args := []string{"--append-system-prompt", systemPrompt}
	if instruction != "" {
		args = append(args, instruction)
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

	// Reuse the worktree if it exists: `worktree open` only opens an
	// existing checkout and fails when there is none.
	out, openErr := run(ctx, "herdr", "worktree", "open", "--cwd", req.ClonePath, "--branch", branch, "--no-focus")
	if openErr == nil {
		res.Reused = true
	} else {
		var err error
		out, err = run(ctx, "herdr", "worktree", "create", "--cwd", req.ClonePath, "--branch", branch, "--no-focus")
		if err != nil {
			return res, herdrErr("create worktree "+branch, errors.Join(err, fmt.Errorf("opening it first also failed: %w", openErr)))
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
		return res, herdrErr("start claude in pane "+pane, err)
	}
	return res, nil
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
