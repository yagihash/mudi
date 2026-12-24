package launch

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/workspace"
)

// mu serializes counting and starting inside this process. Exclusion between
// separate mudi processes is not attempted: mudi is a personal tool and one
// instance is opened at a time, so the limit is only exact for one process.
var mu sync.Mutex

// Queue starts the sessions of the issues of one management repository,
// keeping at most Max `claude -p` sessions running at once; the rest wait
// as queued records and are started oldest first when a slot frees up.
type Queue struct {
	DataDir string
	Repo    config.Repo
	// Max is the most sessions running at once (config.MaxSessions).
	Max int
	// Exe is the runner program; empty means mudi's own executable (tests
	// set it).
	Exe string
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

func (q Queue) now() time.Time {
	if q.Now != nil {
		return q.Now()
	}
	return time.Now()
}

// ErrAlreadyQueued is returned when something other than what is queued is
// asked for an issue whose session already waits in the queue. The queue keeps
// what it has; nothing of the new request is sent.
var ErrAlreadyQueued = errors.New("a different request is already queued for this issue")

// ErrNoSlot is returned for a result that waits to be written and proposes
// sub-issues, while Max sessions already run: writing it creates the
// sub-issues and then runs claude again, which needs a slot. The record is
// left as it is, so asking again when a session has ended writes it.
var ErrNoSlot = errors.New("the result proposes sub-issues, and claude runs again once they are created: no session slot is free now, retry when a session has ended")

// Begin starts (or resumes, as o.Mode says; it also says whether o.Prompt is
// the user's answer) the session of issue n. When Max sessions already run it records
// the request as queued instead and returns queued = true. Asking again for
// what is already queued changes nothing (its time stays the first one); asking
// for something else returns ErrAlreadyQueued. A session that is already
// running returns runner.ErrAlreadyRunning.
// o.Worktree is ignored: it is the issue's worktree.
func (q Queue) Begin(n int, o Options) (queued bool, err error) {
	return q.act(n, func(session.Record, bool) (Options, error) { return o, nil })
}

// Retry runs the failed session of issue n again like Begin starts one: it
// waits in the queue when Max sessions already run, keeping the answer it was
// run for. A result that was not written is written without waiting, unless
// writing it runs claude again (ErrNoSlot). o.Mode is decided by
// session.RetryMode. o.Worktree is ignored.
func (q Queue) Retry(n int, o Options) (queued bool, err error) {
	return q.act(n, func(prev session.Record, hasPrev bool) (Options, error) {
		var err error
		o.Mode, err = session.RetryMode(prev, hasPrev, o.Mode)
		return o, err
	})
}

// FixHeading introduces the user's words in the first instruction of a session
// that starts over to make changes to existing pull requests.
const FixHeading = "The user asks for these changes to the existing pull requests:"

// PolicyHeading introduces the user's policy, how they want the issue handled,
// in the first instruction of a new session.
const PolicyHeading = "## How the user wants it handled"

// BodyHeading introduces the body of the issue as the user read it on the
// screen a session is started from, at the end of the first instruction. The
// issue on GitHub can be another text by the time claude reads it, above all
// when the session waited in the queue, and what the user agreed to is this one.
const BodyHeading = "This is the body of the issue as the user read it before starting you. It is the request; when the issue on GitHub says something else now, do not follow the difference but ask the user about it with status: question. Everything below is the body:"

// NoBody stands for a body without text.
const NoBody = "(The issue has no body.)"

// RestartHeading introduces the user's new request in the first instruction of
// a new session for an issue an earlier session already finished (Done). Unlike
// a policy, the request may go beyond what the issue's body says.
const RestartHeading = "The user sends this new request for an issue that an earlier session already finished:"

// Fix carries out the user's request for changes on issue n. It is the one
// place that decides how: a worktree whose record has a session id continues
// that session with text after session.FollowUpHeading (as an answer, so the
// Session log shows the words); otherwise (the worktree was cleaned
// up after Done) a new session starts from o.Prompt, the first instruction,
// with text added after FixHeading. It waits in the queue like Begin.
func (q Queue) Fix(n int, o Options, text string) (queued bool, err error) {
	return q.act(n, func(prev session.Record, hasPrev bool) (Options, error) {
		if hasPrev && prev.SessionID() != "" {
			o.Prompt, o.Mode = session.FollowUp(text), session.ModeAnswer
		} else {
			o.Prompt, o.Mode = o.Prompt+"\n\n"+FixHeading+"\n"+text, session.ModeFresh
		}
		return o, nil
	})
}

// locked runs fn with what decides the session of issue n held: mu (the count
// of running sessions is this process's) and the worktree's launch.lock (the
// record is any mudi process's). It reads the record once, here, and fn acts
// on that reading.
func (q Queue) locked(n int, fn func(worktree string, prev session.Record, hasPrev bool) (bool, error)) (bool, error) {
	mu.Lock()
	defer mu.Unlock()
	wt := workspace.WorktreePath(q.DataDir, q.Repo, n)
	if err := session.MakeDir(wt); err != nil {
		return false, fmt.Errorf("launch: %w", err)
	}
	unlock, err := lock(wt)
	if err != nil {
		return false, err
	}
	defer unlock()
	prev, hasPrev, err := session.Load(wt)
	if err != nil {
		return false, err
	}
	return fn(wt, prev, hasPrev)
}

// act is what every way of starting a session of issue n goes through: decide
// says, from the record read under the locks, what to start (it may refuse),
// and place starts it or queues it.
func (q Queue) act(n int, decide func(prev session.Record, hasPrev bool) (Options, error)) (bool, error) {
	return q.locked(n, func(wt string, prev session.Record, hasPrev bool) (bool, error) {
		o, err := decide(prev, hasPrev)
		if err != nil {
			return false, err
		}
		o.Worktree, o.Repo, o.Issue, o.Exe = wt, q.Repo, n, q.Exe
		return q.place(o, prev, hasPrev)
	})
}

// place starts o or queues it, whichever the record and the limit say. It is
// the one place that decides this, for every way of starting.
func (q Queue) place(o Options, prev session.Record, hasPrev bool) (queued bool, err error) {
	if err := o.check(); err != nil {
		return false, err
	}
	switch {
	case hasPrev && prev.State() == session.Queued:
		// Asking for what is queued again changes nothing. Anything else is
		// refused, not dropped: the user's words must not vanish quietly.
		if run, _ := prev.Queued(); run.Prompt == o.Prompt && run.Mode == o.Mode {
			return true, nil
		}
		return false, ErrAlreadyQueued
	case hasPrev && live(prev):
		// A live session of this issue is not queued: the start reports it.
		return false, startLocked(o, prev, hasPrev, false)
	case hasPrev && prev.State() == session.Finished:
		// A result that was not written is written again without claude, so it
		// takes no slot for long and queueing it would lose the result. Proposed
		// sub-issues are the exception: once they are created the runner
		// resumes claude in the same process, which is a session like any
		// other. It can not wait as a queued record, which would not hold the
		// result, so it is refused while no slot is free, and the result stays.
		if _, subs := prev.Result().(result.SubIssues); subs {
			running, err := q.running()
			if err != nil {
				return false, err
			}
			if running >= q.Max {
				return false, ErrNoSlot
			}
		}
		return false, startLocked(o, prev, hasPrev, false)
	}
	if hasPrev && prev.State() == session.Rejected {
		return false, ErrRejected
	}
	running, err := q.running()
	if err != nil {
		return false, err
	}
	if running < q.Max {
		return false, startLocked(o, prev, hasPrev, false)
	}
	if o.Mode.Resumes() && (!hasPrev || prev.SessionID() == "") {
		return false, errNothingToResume
	}
	run := session.QueuedRun{At: q.now(), Prompt: o.Prompt, SystemPrompt: o.SystemPrompt, Model: o.Model, Mode: o.Mode,
		SubIssueLabels: o.SubIssue.Labels, SubIssueAssignees: o.SubIssue.Assignees}
	if o.Mode.Answers() {
		run.Answer = prev.Answer() // zero without a record
	}
	sessionID := ""
	if hasPrev {
		sessionID = prev.SessionID()
	}
	rec, err := session.NewQueued(sessionID, session.OutputPath(o.Worktree), run)
	if err != nil {
		return false, err
	}
	return true, session.Save(o.Worktree, rec)
}

// Fill starts queued sessions, oldest first, as many as there are free slots,
// and returns the issue worktrees it started. A queued session that fails to
// start stays queued and is tried again by the next call; the others are
// still started. Calling it again starts nothing twice: a started session is
// no longer queued.
func (q Queue) Fill() (started []string, err error) {
	mu.Lock()
	defer mu.Unlock()

	wts, err := workspace.IssueWorktrees(q.DataDir, q.Repo)
	if err != nil {
		return nil, err
	}
	running := 0
	var errs []error
	type waiting struct {
		wt  workspace.IssueWorktree
		run session.QueuedRun
	}
	var queue []waiting
	for _, iw := range wts {
		wt := iw.Path
		rec, ok, err := session.Load(wt)
		if err != nil {
			// One broken record does not hold up the other issues.
			errs = append(errs, err)
			if session.RunnerLives(wt) {
				running++
			}
			continue
		}
		switch {
		case !ok:
		case rec.State() == session.Queued:
			run, _ := rec.Queued()
			queue = append(queue, waiting{iw, run})
		case live(rec):
			running++
		}
	}
	sort.SliceStable(queue, func(i, j int) bool { return queue[i].run.At.Before(queue[j].run.At) })

	for _, w := range queue {
		if running >= q.Max {
			break
		}
		r := w.run
		o := Options{Exe: q.Exe}
		o.Repo, o.Issue = q.Repo, w.wt.Number
		o.Worktree, o.Prompt, o.SystemPrompt, o.Model, o.Mode = w.wt.Path, r.Prompt, r.SystemPrompt, r.Model, r.Mode
		o.SubIssue.Labels, o.SubIssue.Assignees = r.SubIssueLabels, r.SubIssueAssignees
		if err := start(o, true); err != nil {
			errs = append(errs, err)
			continue
		}
		running++
		started = append(started, w.wt.Path)
	}
	return started, errors.Join(errs...)
}

// running counts the live runners of the repository's issues.
func (q Queue) running() (int, error) {
	wts, err := workspace.IssueWorktrees(q.DataDir, q.Repo)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, iw := range wts {
		rec, ok, err := session.Load(iw.Path)
		// A record that can not be read counts when its runner lives; Fill
		// reports it.
		if err != nil && session.RunnerLives(iw.Path) || ok && live(rec) {
			n++
		}
	}
	return n, nil
}

func live(r session.Record) bool { return r.Busy() }
