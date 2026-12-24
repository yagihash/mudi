// Command mudi lists the issues of a management repository and hands the ones
// the user picks to `claude -p` sessions it runs in the background. Without
// arguments it opens the screen; `mudi version` prints the version.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
)

// versionStamp is set at build time by a release (-ldflags "-X main.versionStamp=1.2.3").
var versionStamp string

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return runWith(args, stdin, stdout, stderr, sessionGitHub(github.Options{}))
}

// runWith is run with the way to reach GitHub given, so a test can point the
// runner at a fake.
func runWith(args []string, stdin io.Reader, stdout, stderr io.Writer, newGitHub func() (runner.Publisher, error)) int {
	if len(args) == 1 && args[0] == runner.ReadCommand {
		return runRead(stdin, stdout, stderr, github.Options{})
	}
	if len(args) > 0 && args[0] == launch.DraftCommand {
		return runDraft(args[1:], stdin, stderr)
	}
	if len(args) == 1 {
		switch args[0] {
		case "version", "-version", "--version":
			fmt.Fprintf(stdout, "mudi %s\n", version())
			return 0
		}
	}
	if len(args) > 0 && args[0] == sessionCommand {
		return runSession(args[1:], stdin, stderr, newGitHub)
	}
	if len(args) == 0 {
		d, err := screenDepsFor()
		if err != nil {
			fmt.Fprintf(stderr, "mudi: %s\n", textsafe.Line(err.Error()))
			return 1
		}
		return runScreen(stderr, d)
	}
	fmt.Fprintln(stderr, "usage: mudi [version]")
	return 2
}

// screenDepsFor is realScreenDeps; a test replaces it.
var screenDepsFor = realScreenDeps

func version() string {
	if versionStamp != "" {
		return versionStamp
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}

// sessionCommand is the internal subcommand that runs one claude session in
// the foreground. mudi starts it itself (launch.Start); it is not meant to be
// typed and is left out of the usage.
const sessionCommand = launch.SessionCommand

func runSession(args []string, stdin io.Reader, stderr io.Writer, newGitHub func() (runner.Publisher, error)) int {
	fs := flag.NewFlagSet(sessionCommand, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o runner.Options
	fs.StringVar(&o.Worktree, "worktree", "", "worktree to run in")
	var repo string
	fs.StringVar(&repo, "repo", "", "management repository, owner/name")
	fs.IntVar(&o.Issue, "issue", 0, "issue number in the management repository")
	fs.StringVar(&o.Model, "model", "", "model; omitted when empty")
	fs.Func("sub-issue-label", "label put on each sub-issue created (repeatable)", func(v string) error {
		o.SubIssue.Labels = append(o.SubIssue.Labels, v)
		return nil
	})
	fs.Func("sub-issue-assignee", "user each sub-issue created is assigned to, @me for the token's user (repeatable)", func(v string) error {
		o.SubIssue.Assignees = append(o.SubIssue.Assignees, v)
		return nil
	})
	var resume, answer bool
	fs.BoolVar(&resume, "resume", false, "continue the recorded session")
	fs.BoolVar(&answer, "answer", false, "the prompt is the user's answer (with -resume)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	var err error
	if o.Mode, err = session.NewMode(resume, answer); err != nil {
		fmt.Fprintf(stderr, "mudi: %s: %s\n", sessionCommand, textsafe.Line(err.Error()))
		return 2
	}
	in, err := launch.ReadRunInput(stdin)
	if err != nil {
		fmt.Fprintf(stderr, "mudi: %s: %s\n", sessionCommand, textsafe.Line(err.Error()))
		return 2
	}
	o.Prompt, o.SystemPrompt = in.Prompt, in.SystemPrompt
	if o.Worktree == "" || o.Prompt == "" || repo == "" || o.Issue <= 0 {
		fmt.Fprintf(stderr, "mudi: %s needs -worktree, -repo, -issue and a prompt on its standard input\n", sessionCommand)
		return 2
	}
	if o.Repo, err = config.ParseRepo(repo); err != nil {
		fmt.Fprintf(stderr, "mudi: %v\n", err)
		return 2
	}
	wt := o.Worktree
	o.StateOf = func(r session.Record) (state.Session, error) { return launch.FromRecord(wt, r) }
	if o.GitHub, err = newGitHub(); err != nil {
		fmt.Fprintf(stderr, "mudi: %s\n", textsafe.Multiline(err.Error()))
		return 1
	}
	rec, err := runner.Run(context.Background(), o)
	if err != nil {
		fmt.Fprintf(stderr, "mudi: %s\n", textsafe.Multiline(err.Error()))
		if errors.Is(err, runner.ErrAlreadyRunning) {
			return 3
		}
		return 1
	}
	if rec.Error() != "" {
		fmt.Fprintf(stderr, "mudi: session failed: %s\n", textsafe.Multiline(rec.Error()))
		return 1
	}
	return 0
}
