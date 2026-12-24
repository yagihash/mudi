package main

import (
	"fmt"
	"io"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/cli/go-gh/v2/pkg/auth"

	"github.com/yagihash/mudi/internal/actions"
	"github.com/yagihash/mudi/internal/board"
	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/prompt"
	"github.com/yagihash/mudi/internal/reload"
	"github.com/yagihash/mudi/internal/sessionlog"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
	"github.com/yagihash/mudi/internal/tui"
	"github.com/yagihash/mudi/internal/workspace"
)

// screenDeps is what runScreen takes from outside, so a test can point it at
// a fake GitHub, a data dir and a mudi binary of its own.
type screenDeps struct {
	// Dir is where the target repository is looked for (the working directory).
	Dir string
	// ConfigPath is the config file; empty means config.Path().
	ConfigPath string
	// DataDir is mudi's data directory.
	DataDir string
	// NewClient makes the GitHub client; it fails when gh has no login.
	NewClient func() (*github.Client, error)
	// Host is the GitHub host named in the first instruction of a session.
	Host string
	// Exe is the program that runs the sessions; empty means mudi itself.
	Exe string
	// Show runs the screen until the user quits.
	Show func(tea.Model) error
}

// realScreenDeps is the deps of a mudi started by the user. Failing to find
// where it is, its home or its data dir is reported by runScreen.
func realScreenDeps() (screenDeps, error) {
	dir, err := os.Getwd()
	if err != nil {
		return screenDeps{}, err
	}
	data, err := workspace.DefaultDataDir()
	if err != nil {
		return screenDeps{}, err
	}
	host, _ := auth.DefaultHost()
	return screenDeps{
		Dir: dir, DataDir: data, Host: host,
		NewClient: screenClient(github.Options{}),
		Show: func(m tea.Model) error {
			_, err := tea.NewProgram(m).Run()
			return err
		},
	}, nil
}

func runScreen(stderr io.Writer, d screenDeps) int {
	fail := func(format string, args ...any) int {
		fmt.Fprintf(stderr, "mudi: %s\n", textsafe.Line(fmt.Sprintf(format, args...)))
		return 1
	}
	path := d.ConfigPath
	if path == "" {
		var err error
		if path, err = config.Path(); err != nil {
			return fail("%v", err)
		}
	}
	cfg, err := config.Load(path)
	if err != nil {
		return fail("%v", err)
	}
	system, err := prompt.Load(path)
	if err != nil {
		return fail("%v", err)
	}
	draftSystem, err := prompt.LoadDraft(path)
	if err != nil {
		return fail("%v", err)
	}
	repo, err := config.ResolveRepo(d.Dir, cfg)
	if err != nil {
		return fail("%v", err)
	}
	client, err := d.NewClient()
	if err != nil {
		return fail("%v", err)
	}
	model, _ := cfg.Model.Name()
	queue := launch.Queue{DataDir: d.DataDir, Repo: repo, Max: cfg.MaxSessions, Exe: d.Exe}
	reloader := &reload.Reloader{GitHub: client, Queue: queue, Query: cfg.Query, GitHubEvery: reload.GitHubEvery}
	screen := tui.New(reloader.Load, tui.Options{
		Repo:        repo,
		Query:       cfg.Query,
		MaxSessions: cfg.MaxSessions,
		Interval:    reload.Interval,
		Log: func(is state.Issue) ([]sessionlog.Entry, error) {
			return sessionlog.Load(workspace.WorktreePath(d.DataDir, repo, is.Number))
		},
		Unlisted: func(listed []state.Issue) (tui.Unlisted, error) {
			running, queued, err := board.Unlisted(d.DataDir, repo, listed)
			return tui.Unlisted{Running: running, Queued: queued}, err
		},
		Actions: actions.Actions{Queue: queue, Host: d.Host, SystemPrompt: system, Model: model, SubIssue: cfg.SubIssue, Status: client},
		Drafts: launch.Drafts{DataDir: d.DataDir, Repo: repo, Host: d.Host, Exe: d.Exe,
			SystemPrompt: draftSystem, Model: model, GitHub: client, Fields: cfg.Issue},
	})
	if err := d.Show(screen); err != nil {
		return fail("%v", err)
	}
	return 0
}
