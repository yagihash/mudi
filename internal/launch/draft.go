package launch

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
	"github.com/yagihash/mudi/internal/workspace"
)

// DraftCommand is the internal subcommand of mudi that runs the session that
// writes a new issue once (see draftArgs for its flags).
const DraftCommand = "__draft"

// DraftRequestHeading introduces what the user wants done in the first
// instruction of a draft; DraftReviseHeading introduces the changes the user
// asks for in a draft. The draft prompt explains both to claude.
const (
	DraftRequestHeading = "## What the user wants done"
	DraftReviseHeading  = "The user asks for these changes to the draft:"
	// The two below introduce the question or draft before, and the answer,
	// when the session that has them can not be continued.
	DraftBeforeHeading = "## What you gave the user in an earlier session"
	DraftAnswerHeading = "## What the user said to it"
)

var (
	// ErrDraftExists is returned by Begin when there is a draft already.
	ErrDraftExists = errors.New("there is a draft already; create or discard it first")
	// ErrDraftChanged is returned when the draft is not (or no longer) in the
	// state the operation is for.
	ErrDraftChanged = errors.New("the draft has changed; open it again")
)

// IssueCreator creates the issue of a draft, once however often it is asked.
// *github.Client is one.
type IssueCreator interface {
	CreateIssue(ctx context.Context, repo config.Repo, draftID string, since time.Time, title, body string, extra config.IssueFields) (int, error)
}

// Drafts is the draft of a new issue of one management repository. There is at
// most one, kept in workspace.DraftPath until its issue is created or it is
// discarded. Its session runs detached like the others, so it goes on when the
// screen is closed, but it does not take one of the queue's slots.
type Drafts struct {
	DataDir string
	Repo    config.Repo
	// Host is the GitHub host named in the first instruction.
	Host string
	// Exe is the runner program; empty means mudi's own executable.
	Exe          string
	SystemPrompt string // prompt.LoadDraft
	Model        string // empty means claude's default
	GitHub       IssueCreator
	// Fields is what the config puts on the issue.
	Fields config.IssueFields
}

// draftRequest is what a draft was begun with. ID names the draft in the mark
// of its issue.
type draftRequest struct {
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	Text string    `json:"text"`
	// Last is the question or draft the run that follows it is about, kept so
	// that it can still be read while that run works or after it failed.
	Last *lastResult `json:"last,omitempty"`
	// Sent is the user's words, with their heading, that run was started with.
	// The session's record has them only for some of its ends.
	Sent string `json:"sent,omitempty"`
	// Kept is the user's words of a failed run the user went back from
	// (Restore), to be edited and sent again.
	Kept string `json:"kept,omitempty"`
}

type lastResult struct {
	Question    string   `json:"question,omitempty"`
	Title       string   `json:"title,omitempty"`
	Body        string   `json:"body,omitempty"`
	Assumptions []string `json:"assumptions,omitempty"`
	// Session is the id of the session that gave it.
	Session string `json:"session,omitempty"`
}

func (d Drafts) dir() string         { return workspace.DraftPath(d.DataDir, d.Repo) }
func (d Drafts) requestPath() string { return filepath.Join(d.dir(), "request.json") }

// request reads the request; ok is false when there is no draft.
func (d Drafts) request() (r draftRequest, ok bool, err error) {
	data, err := os.ReadFile(d.requestPath())
	if errors.Is(err, fs.ErrNotExist) {
		return draftRequest{}, false, nil
	}
	if err != nil {
		return draftRequest{}, false, err
	}
	if err := json.Unmarshal(data, &r); err != nil || r.ID == "" || r.At.IsZero() || r.Text == "" {
		return draftRequest{}, false, fmt.Errorf("%s is broken", d.requestPath())
	}
	return r, true, nil
}

func (d Drafts) saveRequest(r draftRequest) error {
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tmp := d.requestPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, d.requestPath())
}

// instruction is the first instruction of the session.
func (d Drafts) instruction(text string) string {
	host := d.Host
	if host == "" {
		host = config.Host
	}
	return fmt.Sprintf("Draft one issue for the management repository https://%s/%s.\n\n%s\n%s", host, d.Repo, DraftRequestHeading, text)
}

// Load reads the draft. A draft whose files can not be read is a failed one
// with the reason, so the user can see it and discard it.
func (d Drafts) Load() state.Draft {
	req, ok, err := d.request()
	if err != nil {
		return state.Draft{Kind: state.DraftFailed, Reason: err.Error()}
	}
	if !ok {
		return state.Draft{}
	}
	// Whether it is busy is looked at before the record is read: a runner that
	// ends in between has saved its end by then.
	busy := runner.DraftBusy(d.dir())
	rec, hasRec, err := session.Load(d.dir())
	out := state.Draft{Request: req.Text}
	words := func(sent string) string { return strings.TrimPrefix(sent, DraftReviseHeading+"\n") }
	last := func() {
		out.Sent = words(req.Sent)
		if l := req.Last; l != nil {
			out.Question, out.Title, out.Body, out.Assumptions = l.Question, l.Title, l.Body, l.Assumptions
		}
	}
	failed := func(reason string) state.Draft {
		last()
		out.Kind, out.Reason = state.DraftFailed, reason
		return out
	}
	if err != nil {
		return failed(err.Error())
	}
	if !hasRec {
		return failed("Claude was not started.")
	}
	switch rec.State() {
	case session.Running:
		if busy {
			last()
			out.Kind = state.DraftWriting
			return out
		}
		return failed("The run was cut off before Claude finished.")
	case session.Failed:
		return failed(rec.Error())
	case session.Stopped:
		return failed("The run was stopped.")
	case session.Finished, session.Written:
		out.Sent = req.Kept
		switch r := rec.Result().(type) {
		case result.Question:
			out.Kind, out.Question = state.DraftQuestion, r.Text
			return out
		case result.Draft:
			out.Kind, out.Title, out.Body, out.Assumptions = state.DraftReady, r.Title, r.Body, r.Assumptions
			return out
		}
	}
	return failed("unreadable record in " + d.dir())
}

// Begin starts a draft from what the user wants done.
func (d Drafts) Begin(text string) error {
	text = strings.TrimSpace(textsafe.Multiline(text))
	if text == "" {
		return errors.New("say what the issue should be about")
	}
	return WithLock(d.dir(), func() error {
		if d.Load().Kind != state.DraftNone {
			return ErrDraftExists
		}
		if err := d.saveRequest(draftRequest{ID: rand.Text(), At: time.Now().UTC(), Text: text}); err != nil {
			return err
		}
		return d.start(d.instruction(text), session.ModeFresh)
	})
}

// Answer continues the session that asked a question with the user's answer.
func (d Drafts) Answer(text string) error { return d.resume(state.DraftQuestion, "", text) }

// Revise continues the session that wrote the draft with the changes the user
// asks for.
func (d Drafts) Revise(text string) error {
	return d.resume(state.DraftReady, DraftReviseHeading+"\n", text)
}

func (d Drafts) resume(want state.DraftKind, heading, text string) error {
	text = strings.TrimSpace(textsafe.Multiline(text))
	if text == "" {
		return errors.New("nothing to send")
	}
	return WithLock(d.dir(), func() error {
		now := d.Load()
		if now.Kind != want {
			return ErrDraftChanged
		}
		req, _, err := d.request()
		if err != nil {
			return err
		}
		rec, _, err := session.Load(d.dir())
		if err != nil {
			return err
		}
		req.Last = &lastResult{Question: now.Question, Title: now.Title, Body: now.Body, Assumptions: now.Assumptions, Session: rec.SessionID()}
		req.Sent, req.Kept = heading+text, ""
		if err := d.saveRequest(req); err != nil {
			return err
		}
		return d.start(heading+text, session.ModeAnswer)
	})
}

// Retry runs the failed run again: with the same words of the user when it
// was for an answer or a request for changes, which continues the session, and
// otherwise from the first instruction in a new session: claude names a
// session before it saves it, so one that was cut off early can not be
// continued although its id is known. When claude no longer has the session of
// an answer or a request for changes, a new one gets the first instruction with
// the question or draft and the user's words.
func (d Drafts) Retry() error {
	return WithLock(d.dir(), func() error {
		req, ok, err := d.request()
		if err != nil {
			return err
		}
		if !ok || d.Load().Kind != state.DraftFailed {
			return ErrDraftChanged
		}
		if req.Sent != "" {
			rec, _, err := session.Load(d.dir())
			if err != nil {
				return err
			}
			if rec.SessionID() != "" {
				return d.start(req.Sent, session.ModeAnswer)
			}
			return d.start(d.startOver(req), session.ModeFresh)
		}
		return d.start(d.instruction(req.Text), session.ModeFresh)
	})
}

// startOver is the first instruction of a session that takes the place of the
// one that has the conversation of req.
func (d Drafts) startOver(req draftRequest) string {
	parts := []string{d.instruction(req.Text)}
	if l := req.Last; l != nil {
		before := l.Question
		if l.Title != "" {
			before = "Title: " + l.Title + "\n\n" + l.Body
			for i, a := range l.Assumptions {
				if i == 0 {
					before += "\n\nAssumptions:"
				}
				before += "\n- " + a
			}
		}
		parts = append(parts, DraftBeforeHeading+"\n"+before)
	}
	return strings.Join(append(parts, DraftAnswerHeading+"\n"+req.Sent), "\n\n")
}

// Restore goes back from a failed run to the question or draft it was for, so
// that the draft can be created as it was, or other words can be sent. claude
// is not run.
func (d Drafts) Restore() error {
	return WithLock(d.dir(), func() error {
		req, ok, err := d.request()
		if err != nil {
			return err
		}
		now := d.Load()
		if !ok || now.Kind != state.DraftFailed || req.Last == nil {
			return ErrDraftChanged
		}
		rec, _, err := session.Load(d.dir())
		if err != nil {
			return err
		}
		var res result.Result = result.Question{Text: req.Last.Question}
		if req.Last.Title != "" {
			res = result.Draft{Title: req.Last.Title, Body: req.Last.Body, Assumptions: req.Last.Assumptions}
		}
		back, err := session.NewWritten(cmp.Or(rec.SessionID(), req.Last.Session), session.OutputPath(d.dir()), res)
		if err != nil {
			return err
		}
		req.Kept = now.Sent
		if err := d.saveRequest(req); err != nil {
			return err
		}
		return session.Save(d.dir(), back)
	})
}

// start runs the session once in the background. The caller holds the lock.
func (d Drafts) start(prompt string, mode session.Mode) error {
	exe, err := runnerExe(d.Exe)
	if err != nil {
		return err
	}
	return spawn(exe, draftArgs(runner.DraftOptions{Dir: d.dir(), Mode: mode, Model: d.Model}),
		RunInput{prompt, d.SystemPrompt}, d.dir())
}

// draftArgs returns the arguments of the draft subcommand for o. Its prompts
// go in its RunInput.
func draftArgs(o runner.DraftOptions) []string {
	args := []string{DraftCommand, "-dir", o.Dir}
	if o.Model != "" {
		args = append(args, "-model", o.Model)
	}
	if o.Mode.Resumes() {
		args = append(args, "-resume")
	}
	if o.Mode.Answers() {
		args = append(args, "-answer")
	}
	return args
}

// Discard stops the draft's session when it runs, and removes the draft.
func (d Drafts) Discard() error {
	return WithLock(d.dir(), func() error {
		if runner.DraftBusy(d.dir()) {
			if err := session.RequestStop(d.dir()); err != nil {
				return err
			}
			deadline := time.Now().Add(stopWait)
			for runner.DraftBusy(d.dir()) {
				if time.Now().After(deadline) {
					return fmt.Errorf("Claude did not stop within %s; it is still asked to", stopWait)
				}
				time.Sleep(stopTick)
			}
		}
		return os.RemoveAll(d.dir())
	})
}

// createTimeout bounds the GitHub calls that create the issue.
const createTimeout = time.Minute

// Create creates the issue of the draft and removes the draft. title and body
// are what the user saw when they said so: a draft that has changed since is
// not created. When it fails the draft stays, and creating it again finds the
// issue that was made when only GitHub's answer was lost.
func (d Drafts) Create(ctx context.Context, title, body string) (number int, err error) {
	err = WithLock(d.dir(), func() error {
		req, ok, err := d.request()
		if err != nil {
			return err
		}
		if now := d.Load(); !ok || now.Kind != state.DraftReady || now.Title != title || now.Body != body {
			return ErrDraftChanged
		}
		ctx, cancel := context.WithTimeout(ctx, createTimeout)
		defer cancel()
		n, err := d.GitHub.CreateIssue(ctx, d.Repo, req.ID, req.At, title, body, d.Fields)
		if err != nil {
			return err
		}
		if err := os.RemoveAll(d.dir()); err != nil {
			return fmt.Errorf("issue #%d was created, but its draft could not be removed: %w", n, err)
		}
		number = n
		return nil
	})
	return number, err
}
