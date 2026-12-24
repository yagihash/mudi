// Package actions is the real implementation of what the screen can ask for
// besides reading: starting a session, answering it, approving, rejecting or revising its plan, asking for a fix, running
// a failed one again, stopping one and continuing it, and opening an issue in the browser. It only turns each
// request into a launch.Queue call.
package actions

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
	"github.com/yagihash/mudi/internal/tui"
	"github.com/yagihash/mudi/internal/workspace"
)

// StatusSetter sets the status of an issue of the management repository, and
// of its open sub-issues. *github.Client is one.
type StatusSetter interface {
	SetIssueStatus(ctx context.Context, repo config.Repo, n int, s state.IssueStatus) error
}

// Actions implements the screen's Actions with a launch.Queue.
type Actions struct {
	Queue launch.Queue
	// Host is the GitHub host of the management repository (config.Host
	// when empty); it is only used to name the issue in the first instruction.
	Host string
	// SystemPrompt is passed to every session (prompt.Load).
	SystemPrompt string
	// Model is the config's model; empty means claude's default.
	Model string
	// SubIssue is what the config puts on each sub-issue a session creates.
	SubIssue config.IssueFields
	// Opener shows a URL in the browser; nil means the system's opener.
	Opener func(url string) error
	// Status sets the status of an issue whose session is queued; nil sets
	// none. A session that runs gets its status from its runner.
	Status StatusSetter
}

// statusTimeout bounds the GitHub calls of one status change.
const statusTimeout = 30 * time.Second

// moved is the end of every operation that moves a session (it may wait in
// the queue): a queued session is in progress from now on (state.IssueStatusOf),
// but its runner, which sets the status of a session that runs, does not run
// yet, so the status is set here. A failure to set it is a *tui.StatusError:
// the operation itself was done.
func (a Actions) moved(ctx context.Context, number int, queued bool, err error) error {
	if err != nil || !queued || a.Status == nil {
		return err
	}
	st := state.IssueStatusOf(state.Queued())
	if st == state.StatusUnchanged {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	if err := a.Status.SetIssueStatus(ctx, a.Queue.Repo, number, st); err != nil {
		return &tui.StatusError{Err: err}
	}
	return nil
}

func (a Actions) host() string {
	if a.Host == "" {
		return config.Host
	}
	return a.Host
}

// Instruction is the start of the first instruction of a session: one short
// sentence that names the issue. Claude reads its comments itself.
func (a Actions) Instruction(n int) string {
	return fmt.Sprintf("Handle issue https://%s/%s/issues/%d.", a.host(), a.Queue.Repo, n)
}

// instructionWith is Instruction with the user's words added after heading
// (launch.PolicyHeading or launch.RestartHeading), line breaks kept. Words that
// are empty or only white space add nothing. body, the issue's as the user read
// it, comes last (launch.BodyHeading), so nothing in it can pass for the words
// of the user or mudi after it.
func (a Actions) instructionWith(n int, heading, words, body string) string {
	out := a.Instruction(n)
	if words = strings.TrimSpace(textsafe.Multiline(words)); words != "" {
		out += "\n\n" + heading + "\n" + words
	}
	if strings.TrimSpace(body) == "" {
		body = launch.NoBody
	}
	return out + "\n\n" + launch.BodyHeading + "\n" + body
}

// RetryStartsOver says Retry of number starts from the first instruction, so
// a policy can be given: the worktree's session failed, has no session id to
// resume and was not working on an answer (that run is run again with the
// answer). It is the one place that decides this.
func (a Actions) RetryStartsOver(number int) (bool, error) {
	rec, ok, err := session.Load(workspace.WorktreePath(a.Queue.DataDir, a.Queue.Repo, number))
	if err != nil {
		return false, err
	}
	return ok && rec.State() == session.Failed && rec.SessionID() == "" && rec.Answer().Seq() == 0, nil
}

func (a Actions) options(prompt string, mode session.Mode) launch.Options {
	return launch.Options{Options: runner.Options{
		Prompt: prompt, SystemPrompt: a.SystemPrompt, Model: a.Model, Mode: mode, SubIssue: a.SubIssue,
	}}
}

// Start begins a session for issue number; queued is true when the limit made
// it wait for a free slot. policy is how the user wants the issue handled; it
// is added to the first instruction unless it is blank. body is the issue's body
// as the user read it.
func (a Actions) Start(ctx context.Context, number int, policy, body string) (bool, error) {
	return a.begin(ctx, number, a.instructionWith(number, launch.PolicyHeading, policy, body))
}

// Restart begins a new session for issue number, whose session ended (Done),
// like Start; the old session is not resumed. request is what the user wants
// done this time; it is added to the first instruction after
// launch.RestartHeading unless it is blank.
func (a Actions) Restart(ctx context.Context, number int, request, body string) (bool, error) {
	return a.begin(ctx, number, a.instructionWith(number, launch.RestartHeading, request, body))
}

// begin starts a new session for issue number from the first instruction prompt.
func (a Actions) begin(ctx context.Context, number int, prompt string) (bool, error) {
	queued, err := a.Queue.Begin(number, a.options(prompt, session.ModeFresh))
	return queued, a.moved(ctx, number, queued, err)
}

// Answer continues the session of number with the user's answer.
func (a Actions) Answer(ctx context.Context, number int, text string) error {
	queued, err := a.Queue.Begin(number, a.options(text, session.ModeAnswer))
	return a.moved(ctx, number, queued, err)
}

// RequestFix asks for the changes text describes. The session is continued
// with the words after session.FollowUpHeading, like an answer, when it can be; one whose worktree was cleaned
// up starts over with the first instruction and the words (launch.Queue.Fix
// decides).
func (a Actions) RequestFix(ctx context.Context, number int, text string) error {
	queued, err := a.Queue.Fix(number, a.options(a.Instruction(number), session.ModeFresh), text)
	return a.moved(ctx, number, queued, err)
}

// Approve resumes the plan of number with the fixed approval sentence.
func (a Actions) Approve(ctx context.Context, number int) error {
	queued, err := a.Queue.Approve(number, a.options("", session.ModeAnswer))
	return a.moved(ctx, number, queued, err)
}

// Reject ends the plan of number without running claude.
func (a Actions) Reject(_ context.Context, number int) error {
	return a.Queue.Reject(number)
}

// Stop stops the session of number, which runs or waits in the queue. It is
// left In progress (state.IssueStatusOf), the status it already has, so no
// status is set; nothing else is written to GitHub either.
func (a Actions) Stop(_ context.Context, number int) error {
	return a.Queue.Stop(number)
}

// Continue gives the session of number, which the user stopped, its next
// instruction: the same session is resumed with text after
// session.FollowUpHeading when it can be;
// otherwise it starts over from the first instruction with text added as
// Start adds a policy (launch.Queue.Continue decides).
func (a Actions) Continue(ctx context.Context, number int, text, body string) error {
	queued, err := a.Queue.Continue(number, a.options(a.instructionWith(number, launch.PolicyHeading, text, body), session.ModeFresh), text)
	return a.moved(ctx, number, queued, err)
}

// RevisePlan resumes the plan of number, asking for it to change as text says.
func (a Actions) RevisePlan(ctx context.Context, number int, text string) error {
	queued, err := a.Queue.Revise(number, a.options("", session.ModeAnswer), text)
	return a.moved(ctx, number, queued, err)
}

// Retry runs the failed session of number again. A session that failed while
// working on a user's answer is run again with that answer; any other starts
// again from the first instruction (Queue.Retry resumes when it can), with
// policy added as Start does; a resumed or answer run ignores it.
func (a Actions) Retry(ctx context.Context, number int, policy, body string) error {
	wt := workspace.WorktreePath(a.Queue.DataDir, a.Queue.Repo, number)
	prompt, mode := a.instructionWith(number, launch.PolicyHeading, policy, body), session.ModeFresh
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
	queued, err := a.Queue.Retry(number, a.options(prompt, mode))
	return a.moved(ctx, number, queued, err)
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
