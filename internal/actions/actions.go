// Package actions is the real implementation of what the screen can ask for
// besides reading: starting a session, answering it, approving, rejecting or revising its plan, asking for a fix, running
// a failed one again, and opening an issue in the browser. It only turns each
// request into a launch.Queue call.
package actions

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"runtime"

	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/workspace"
)

// Actions implements the screen's Actions with a launch.Queue.
type Actions struct {
	Queue launch.Queue
	// Host is the GitHub host of the management repository ("github.com"
	// when empty); it is only used to name the issue in the first instruction.
	Host string
	// SystemPrompt is passed to every session (prompt.Load).
	SystemPrompt string
	// Model is the config's model; empty means claude's default.
	Model string
	// Opener shows a URL in the browser; nil means the system's opener.
	Opener func(url string) error
}

func (a Actions) host() string {
	if a.Host == "" {
		return "github.com"
	}
	return a.Host
}

// Instruction is the first instruction of a session: one short sentence that
// names the issue. Claude reads the issue itself.
func (a Actions) Instruction(n int) string {
	return fmt.Sprintf("Handle issue https://%s/%s/issues/%d.", a.host(), a.Queue.Repo, n)
}

func (a Actions) options(prompt string, mode session.Mode) launch.Options {
	return launch.Options{Options: runner.Options{
		Prompt: prompt, SystemPrompt: a.SystemPrompt, Model: a.Model, Mode: mode,
	}}
}

// Start begins a session for issue number; queued is true when the limit made
// it wait for a free slot.
func (a Actions) Start(_ context.Context, number int) (bool, error) {
	return a.Queue.Begin(number, a.options(a.Instruction(number), session.ModeFresh))
}

// Answer continues the session of number with the user's answer.
func (a Actions) Answer(_ context.Context, number int, text string) error {
	_, err := a.Queue.Begin(number, a.options(text, session.ModeAnswer))
	return err
}

// RequestFix asks for the changes text describes. The session is continued
// with the words like an answer when it can be; one whose worktree was cleaned
// up starts over with the first instruction and the words (launch.Queue.Fix
// decides).
func (a Actions) RequestFix(_ context.Context, number int, text string) error {
	_, err := a.Queue.Fix(number, a.options(a.Instruction(number), session.ModeFresh), text)
	return err
}

// Approve resumes the plan of number with the fixed approval sentence.
func (a Actions) Approve(_ context.Context, number int) error {
	_, err := a.Queue.Approve(number, a.options("", session.ModeAnswer))
	return err
}

// Reject ends the plan of number without running claude.
func (a Actions) Reject(_ context.Context, number int) error {
	return a.Queue.Reject(number)
}

// RevisePlan resumes the plan of number, asking for it to change as text says.
func (a Actions) RevisePlan(_ context.Context, number int, text string) error {
	_, err := a.Queue.Revise(number, a.options("", session.ModeAnswer), text)
	return err
}

// Retry runs the failed session of number again. A session that failed while
// working on a user's answer is run again with that answer; any other starts
// again from the first instruction (Queue.Retry resumes when it can).
func (a Actions) Retry(_ context.Context, number int) error {
	wt := workspace.WorktreePath(a.Queue.DataDir, a.Queue.Repo, number)
	prompt, mode := a.Instruction(number), session.ModeFresh
	rec, ok, err := session.Load(wt)
	if err != nil {
		return err
	}
	if an := rec.Answer(); ok && an.Seq() > 0 {
		answers, err := session.LoadAnswers(wt)
		if err != nil {
			return err
		}
		// The record keeps the answer's words for a run that failed before
		// they reached the answers file; the file has them otherwise.
		prompt, mode = an.Text(), session.ModeAnswer
		for _, ans := range answers {
			if ans.Seq == an.Seq() {
				prompt = ans.Text
			}
		}
	}
	_, err = a.Queue.Retry(number, a.options(prompt, mode))
	return err
}

// Open shows url in the browser. Only web URLs are opened.
func (a Actions) Open(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("not opening a URL that is not a web address")
	}
	if a.Opener != nil {
		return a.Opener(rawURL)
	}
	return systemOpen(rawURL)
}

func systemOpen(u string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	_, err := spawn(exec.Command(name, u))
	return err
}

// spawn starts cmd and does not wait for it. A goroutine reaps the process
// when it ends, so a finished opener does not stay a zombie until mudi exits;
// the returned channel is closed once it has been reaped.
func spawn(cmd *exec.Cmd) (<-chan struct{}, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return done, nil
}
