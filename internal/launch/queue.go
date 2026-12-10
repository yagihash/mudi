package launch

import (
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/workspace"
)

// mu serializes counting and starting inside this process. Exclusion between
// separate mudi processes is not attempted: mudi is a personal tool and one
// instance is opened at a time, so the limit is only exact for one process.
var mu sync.Mutex

// ErrAtLimit is returned by Queue.Retry when the session can not wait in the
// queue without losing what its retry needs and Max sessions already run.
var ErrAtLimit = errors.New("launch: the limit of sessions running at once is reached; try again when one ends")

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

// Begin starts (or resumes, as o.Mode says; it also says whether o.Prompt is
// the user's answer) the session of issue n. When Max sessions already run it records
// the request as queued instead and returns queued = true. Queueing an issue
// that is already queued changes nothing (its time stays the first one), and
// a session that is already running returns runner.ErrAlreadyRunning.
// o.Worktree is ignored: it is the issue's worktree.
func (q Queue) Begin(n int, o Options) (queued bool, err error) {
	mu.Lock()
	defer mu.Unlock()
	return q.begin(n, o)
}

// Retry runs the failed session of issue n again like Begin starts one: it
// waits in the queue when Max sessions already run. o.Mode is decided as
// Retry does. o.Worktree is ignored.
func (q Queue) Retry(n int, o Options) (queued bool, err error) {
	mu.Lock()
	defer mu.Unlock()
	o.Worktree = workspace.WorktreePath(q.DataDir, q.Repo, n)
	o.Repo, o.Issue, o.Exe = q.Repo, n, q.Exe
	if o, err = retryMode(o); err != nil {
		return false, err
	}
	// Queueing replaces the record with a queued one that keeps only the
	// session id, so a record whose retry needs more than that is not queued.
	if prev, ok, err := session.Load(o.Worktree); err != nil {
		return false, err
	} else if ok && !live(prev) && prev.State() != session.Queued {
		if prev.State() == session.Finished {
			// A result that was not written: the runner writes it again
			// without running claude, so it takes no slot for long.
			return false, Start(o)
		}
		if prev.AnswerSeq() > 0 {
			// The run of an answer needs the answer's number and words.
			running, err := q.running()
			if err != nil {
				return false, err
			}
			if running >= q.Max {
				return false, ErrAtLimit
			}
			return false, Start(o)
		}
	}
	return q.begin(n, o)
}

// FixHeading introduces the user's words in the first instruction of a session
// that starts over to make changes to existing pull requests.
const FixHeading = "The user asks for these changes to the existing pull requests:"

// Fix carries out the user's request for changes on issue n. It is the one
// place that decides how: a worktree whose record has a session id continues
// that session with text (as an answer); otherwise (the worktree was cleaned
// up after Done) a new session starts from o.Prompt, the first instruction,
// with text added after FixHeading. It waits in the queue like Begin.
func (q Queue) Fix(n int, o Options, text string) (queued bool, err error) {
	mu.Lock()
	defer mu.Unlock()
	rec, ok, err := session.Load(workspace.WorktreePath(q.DataDir, q.Repo, n))
	if err != nil {
		return false, err
	}
	if ok && rec.SessionID() != "" {
		o.Prompt, o.Mode = text, session.ModeAnswer
	} else {
		o.Prompt, o.Mode = o.Prompt+"\n\n"+FixHeading+"\n"+text, session.ModeFresh
	}
	return q.begin(n, o)
}

// begin is Begin with mu held.
func (q Queue) begin(n int, o Options) (queued bool, err error) {
	o.Worktree = workspace.WorktreePath(q.DataDir, q.Repo, n)
	o.Repo, o.Issue = q.Repo, n
	o.Exe = q.Exe
	prev, hasPrev, err := session.Load(o.Worktree)
	if err != nil {
		return false, err
	}
	if hasPrev && prev.State() == session.Queued {
		return true, nil
	}
	running, err := q.running()
	if err != nil {
		return false, err
	}
	if running < q.Max || (hasPrev && live(prev)) {
		// A live session of this issue is not queued: Start reports it.
		return false, Start(o)
	}
	sessionID := ""
	if hasPrev {
		sessionID = prev.SessionID()
	}
	if o.Mode.Resumes() && sessionID == "" {
		return false, errors.New("launch: nothing to resume: the worktree has no recorded session id")
	}
	rec, err := session.NewQueued(sessionID, session.OutputPath(o.Worktree), session.QueuedRun{
		At: q.now(), Prompt: o.Prompt, SystemPrompt: o.SystemPrompt, Model: o.Model, Mode: o.Mode,
	})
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
	type waiting struct {
		wt  workspace.IssueWorktree
		run session.QueuedRun
	}
	var queue []waiting
	for _, iw := range wts {
		wt := iw.Path
		rec, ok, err := session.Load(wt)
		if err != nil {
			return nil, err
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

	var errs []error
	for _, w := range queue {
		if running >= q.Max {
			break
		}
		r := w.run
		o := Options{Exe: q.Exe}
		o.Repo, o.Issue = q.Repo, w.wt.Number
		o.Worktree, o.Prompt, o.SystemPrompt, o.Model, o.Mode = w.wt.Path, r.Prompt, r.SystemPrompt, r.Model, r.Mode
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
		if err != nil {
			return 0, err
		}
		if ok && live(rec) {
			n++
		}
	}
	return n, nil
}

func live(r session.Record) bool { return r.Busy() }
