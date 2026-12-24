// Package reload is the read the screen repeats: it starts the sessions that
// wait for a free slot, lists the issues with their sessions, and clears away
// the issues that are Done.
package reload

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/yagihash/mudi/internal/board"
	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/tui"
)

const (
	// Interval is the time between the end of one read and the start of the
	// next. What moves quickly is the session records on disk (a question
	// arrives, a session ends, a slot frees), and reading them costs nothing,
	// so the screen follows them closely.
	Interval = 3 * time.Second
	// GitHubEvery is how long the issues read from GitHub are reused. Labels,
	// sub-issues and pull request states change slowly, and a read costs rate
	// limit that is shared with everything else the user does: 1 point for the
	// search and about half a point for each issue with sub-issues, of 5,000
	// an hour. So it is read this often; r reads it at once.
	GitHubEvery = 30 * time.Second
	// FullEvery is how often the issues are read from GitHub whatever the
	// watch says (Reloader.Watch). The watch sees every update of an issue
	// of the repository, but not a pull request of another repository that
	// is closed or reopened, which changes what the list shows.
	FullEvery = 5 * time.Minute
	// Settle is how long after a change the issues are still read every
	// GitHubEvery. GitHub's search follows a change with some delay, so the
	// read right after one can still be the old list, and nothing would tell
	// the watch to look again.
	Settle = 90 * time.Second
)

// Watcher tells whether any issue of a repository changed since an earlier
// answer, at no cost in rate limit when none did (github.Client.Changed).
type Watcher interface {
	Changed(ctx context.Context, repo config.Repo, etag string) (next string, changed bool, err error)
}

// Reloader reads the screen's issues. Its Load is the tui.Lister.
type Reloader struct {
	GitHub board.Lister
	// Queue holds the data dir, the repository and the limit of sessions.
	Queue launch.Queue
	Query string
	// GitHubEvery is how long a read of GitHub is reused; 0 means every Load
	// reads it.
	GitHubEvery time.Duration
	// Watch, when set, is asked before a read that is due: when it says that
	// no issue changed, the issues of the last read are kept for another
	// GitHubEvery and GitHub's rate limit is not used. A read that is asked
	// for (r, or after an issue was created), one within Settle of the last change and
	// one FullEvery after the last read are made whatever it says. nil means
	// every due read is made.
	Watch Watcher
	// FullEvery and Settle are as the constants; 0 means the constants.
	FullEvery, Settle time.Duration
	// Now is the clock that decides only how long a read of GitHub is reused
	// (GitHubEvery); nil means time.Now. It does not time readAt, which is
	// the wall clock, the clock of the record files' times; see Load.
	Now func() time.Time

	mu     sync.Mutex
	issues []state.Issue
	// partial is the error of the read issues came from, if it was a good
	// read of only some: it left issues out (*github.LeftOutError), the query
	// matched more than was read (*github.MoreMatchesError), or both.
	partial error
	at      time.Time
	// readAt is when the read that issues came from was started (at is when
	// it ended).
	readAt time.Time
	have   bool
	// etag is the watch's last answer; changedAt is when the watch last
	// said that something changed (or could not say), and fullAt is when
	// GitHub was last read, both by the clock of Now.
	etag      string
	changedAt time.Time
	fullAt    time.Time
	// failed is the error of the last read when it failed, and retryAt is
	// when a Load that is not asked for reads GitHub again: a GitHub that is
	// down, or that limits the user, is not asked on every Load.
	failed  error
	retryAt time.Time
}

func (r *Reloader) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Load starts the queued sessions that fit, lists the issues, and sweeps the
// ones that are Done. A step that fails does not stop the others: the issues
// that could be read are returned together with the joined errors. When
// GitHub can not be read, the issues of the last good read are used, so the
// screen does not go empty for a network error. Before the first good read
// there are none to use: the error then holds a *tui.NoListError, which tells
// "no list" from a list without issues.
// A read that left issues out (*github.LeftOutError) is a good read of the
// others.
func (r *Reloader) Load(ctx context.Context) ([]state.Issue, error) {
	var errs []error
	// Fill first, so a session that just got its slot reads as running.
	if _, err := r.Queue.Fill(); err != nil {
		errs = append(errs, err)
	}
	remote, fresh, readAt, err := r.remote(ctx, tui.Refresh(ctx))
	if err != nil {
		errs = append(errs, err)
	}
	issues, listErr := board.List(ctx, fixed(remote), r.Queue.DataDir, r.Queue.Repo, r.Query)
	// Sweep removes a worktree for good, and what puts an issue in Done
	// instead of In review or On hold (its sub-issues) comes from GitHub, which a run
	// changes just before its record ends. So Sweep only gets issues GitHub
	// was read for in this Load, and only the ones whose record is older than
	// that read. When the issues are older than a record that would be swept,
	// GitHub is read again first, and when that fails nothing is swept (the
	// next Load tries again). A read made after every record is not repeated:
	// a Done issue whose sweep keeps failing does not make every Load read
	// GitHub.
	if !fresh && err == nil {
		p, perr := board.PendingSweeps(r.Queue.DataDir, r.Queue.Repo, issues)
		if perr == nil && p.Newer(readAt) {
			if remote, fresh, readAt, err = r.remote(ctx, true); err != nil {
				errs = append(errs, err)
			} else {
				issues, listErr = board.List(ctx, fixed(remote), r.Queue.DataDir, r.Queue.Repo, r.Query)
			}
		}
	}
	if listErr != nil {
		errs = append(errs, listErr)
	}
	r.mu.Lock()
	partial := r.partial
	r.mu.Unlock()
	if partial != nil {
		errs = append(errs, partial)
	}
	if fresh {
		if err := board.SweepRead(ctx, r.Queue.DataDir, r.Queue.Repo, issues, readAt); err != nil {
			errs = append(errs, err)
		}
	}
	return issues, errors.Join(errs...)
}

// remote returns the issues of GitHub, read again when force is set or the
// last read is older than GitHubEvery and the watch does not say that it
// would be the same (Watch); fresh says it was read just now, and
// readAt is when the read these issues came from was started. On a failed
// read it returns the last good one with the error, which it repeats without
// reading until GitHubEvery has passed (longer when GitHub says so); when there
// is no good one yet, the error is a *tui.NoListError.
func (r *Reloader) remote(ctx context.Context, force bool) (issues []state.Issue, fresh bool, readAt time.Time, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.have && !force && r.now().Sub(r.at) < r.GitHubEvery {
		return r.issues, false, r.readAt, nil
	}
	if r.failed != nil && !force && r.now().Before(r.retryAt) {
		return r.issues, false, r.readAt, r.failed
	}
	if r.Watch != nil {
		// The watch is asked before the read, so a change between the two is
		// seen next time: the read is never newer than the etag says.
		etag, changed, werr := r.Watch.Changed(ctx, r.Queue.Repo, r.etag)
		if werr != nil {
			// The read below is made, and says what is wrong if it fails too.
			changed = true
		} else {
			r.etag = etag
		}
		if changed {
			r.changedAt = r.now()
		}
		full, settle := r.FullEvery, r.Settle
		if full == 0 {
			full = FullEvery
		}
		if settle == 0 {
			settle = Settle
		}
		// The etag is already the one after the change, so a change whose read
		// failed is not said again: a good read must have followed it.
		if r.have && !force && !changed && !r.fullAt.Before(r.changedAt) && r.now().Sub(r.changedAt) >= settle && r.now().Sub(r.fullAt) < full {
			r.at = r.now()
			return r.issues, false, r.readAt, nil
		}
	}
	// readAt is compared with the records' file times, which are the wall
	// clock's, so it does not come from the replaceable r.Now.
	started := time.Now()
	issues, err = r.GitHub.ListIssues(ctx, r.Queue.Repo, r.Query)
	var leftOut *github.LeftOutError
	var more *github.MoreMatchesError
	if err != nil && !errors.As(err, &leftOut) && !errors.As(err, &more) {
		if !r.have {
			err = &tui.NoListError{Err: err}
		}
		r.failed, r.retryAt = err, r.now().Add(max(r.GitHubEvery, github.RetryAfter(err, time.Now())))
		return r.issues, false, r.readAt, err
	}
	// A read that left issues out, or read only the first of more matches,
	// is a good read of the issues it returned. Its error is kept with them,
	// so that the screen says what is missing for as long as these issues are
	// shown, not only on the Load that read them.
	r.issues, r.partial, r.at, r.readAt, r.have = issues, err, r.now(), started, true
	r.fullAt, r.failed = r.at, nil
	return issues, true, started, nil
}

// fixed is a board.Lister that returns issues already read.
type fixed []state.Issue

func (f fixed) ListIssues(context.Context, config.Repo, string) ([]state.Issue, error) {
	return f, nil
}
