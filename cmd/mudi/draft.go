package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/yagihash/mudi/internal/ghread"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/textsafe"
)

// runDraft is the internal subcommand that runs the session that writes a new
// issue once, in the foreground. mudi starts it itself (launch.Drafts).
func runDraft(args []string, stdin io.Reader, stderr io.Writer) int {
	fail := func(code int, err error) int {
		fmt.Fprintf(stderr, "mudi: %s: %s\n", launch.DraftCommand, textsafe.Multiline(err.Error()))
		return code
	}
	fs := flag.NewFlagSet(launch.DraftCommand, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o runner.DraftOptions
	fs.StringVar(&o.Dir, "dir", "", "directory of the draft")
	fs.StringVar(&o.Model, "model", "", "model; omitted when empty")
	var resume, answer bool
	fs.BoolVar(&resume, "resume", false, "continue the recorded session")
	fs.BoolVar(&answer, "answer", false, "the prompt is the user's answer (with -resume)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	var err error
	if o.Mode, err = session.NewMode(resume, answer); err != nil {
		return fail(2, err)
	}
	in, err := launch.ReadRunInput(stdin)
	if err != nil {
		return fail(2, err)
	}
	o.Prompt, o.SystemPrompt = in.Prompt, in.SystemPrompt
	if o.Dir == "" || o.Prompt == "" {
		return fail(2, errors.New("needs -dir and a prompt on its standard input"))
	}
	if o.Exe, err = os.Executable(); err != nil {
		return fail(1, err)
	}
	rec, err := runner.RunDraft(context.Background(), o)
	if err != nil {
		return fail(1, err)
	}
	if rec.Error() != "" {
		return fail(1, errors.New(rec.Error()))
	}
	return 0
}

// runRead is the internal subcommand that serves the read tool of a draft's
// claude, which starts it (runner.DraftArgs).
func runRead(stdin io.Reader, stdout, stderr io.Writer, o github.Options) int {
	client, err := github.NewClient(o)
	if err == nil {
		err = ghread.Serve(context.Background(), stdin, stdout, client, version())
	}
	if err != nil {
		fmt.Fprintf(stderr, "mudi: %s: %s\n", runner.ReadCommand, textsafe.Multiline(err.Error()))
		return 1
	}
	return 0
}
