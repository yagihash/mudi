package main

import (
	"context"
	"fmt"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/ghauth"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/prompt"
	"github.com/yagihash/mudi/internal/repo"
)

// newHandoff returns the function that hands an issue over to Claude Code:
// it reads the system prompt, finds (or clones) the issue's repository, and
// starts Claude Code in a herdr worktree pane. run executes every external
// command; tests replace it. It returns a message for the TUI that names the
// pane and branch.
func newHandoff(run ghauth.Runner, cfg config.Config) func(context.Context, github.Issue) (string, error) {
	return func(ctx context.Context, is github.Issue) (string, error) {
		// Read the prompt first so a bad system_prompt_file is reported
		// before a slow clone.
		system, err := prompt.Load(cfg.SystemPromptFile)
		if err != nil {
			return "", err
		}
		clone, err := repo.Locate(ctx, run, cfg.GhqRoot, is.Repo.Owner, is.Repo.Name)
		if err != nil {
			return "", err
		}
		res, err := launch.Launch(ctx, run, launch.Request{
			ClonePath:    clone,
			Issue:        launch.Issue{Owner: is.Repo.Owner, Name: is.Repo.Name, Number: is.Number, URL: is.URL},
			SystemPrompt: system,
			Instruction:  prompt.InitialInstruction(is.URL),
		})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("started Claude Code in herdr pane %s (branch %s)", res.PaneID, res.Branch), nil
	}
}
