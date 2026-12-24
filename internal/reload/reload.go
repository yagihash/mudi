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
)

// Reloader reads the screen's issues. Its Load is the tui.Lister.
type Reloader struct {
	GitHub board.Lister
	// Queue holds the data dir, the repository and the limit of sessions.
	Queue launch.Queue
	Query string
	// GitHubEvery is how long a read of GitHub is reused; 0 means every Load
	// reads it.
	GitHubEvery time.Duration
	// Now is the clock that decides only how long a read of GitHub is reused
	// (GitHubEvery); nil means time.Now. It does not time readAt, which is
	// the wall clock, the clock of the record files' times; see Load.
	Now func() time.Time

	mu     sync.Mutex
	issues []state.Issue
	// more is the *github.MoreMatchesError of the read issues came from, if
	// the query matched more than was read.
	more error
	at   time.Time
	// readAt is when the read that issues came from was started (at is when
	// it ended).
	readAt time.Time
	have   bool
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
// screen does not go empty for a network error. A read of a query that
// matches more issues than are read (*github.MoreMatchesError) is a good read
// of the first ones.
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
	more := r.more
	r.mu.Unlock()
	if more != nil {
		errs = append(errs, more)
	}
	if fresh {
		if err := board.SweepRead(ctx, r.Queue.DataDir, r.Queue.Repo, issues, readAt); err != nil {
			errs = append(errs, err)
		}
	}
	return issues, errors.Join(errs...)
}

// remote returns the issues of GitHub, read again when force is set or the
// last read is older than GitHubEvery; fresh says it was read just now, and
// readAt is when the read these issues came from was started. On a failed
// read it returns the last good one (if any) with the error.
func (r *Reloader) remote(ctx context.Context, force bool) (issues []state.Issue, fresh bool, readAt time.Time, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.have && !force && r.now().Sub(r.at) < r.GitHubEvery {
		return r.issues, false, r.readAt, nil
	}
	// readAt is compared with the records' file times, which are the wall
	// clock's, so it does not come from the replaceable r.Now.
	started := time.Now()
	issues, err = r.GitHub.ListIssues(ctx, r.Queue.Repo, r.Query)
	var more *github.MoreMatchesError
	if err != nil && !errors.As(err, &more) {
		return r.issues, false, r.readAt, err
	}
	// A read of the first issues of a query that matches more is a good
	// read. Its error is kept with the issues, so that the screen says that
	// some are not listed for as long as these are shown, not only on the
	// Load that read them.
	r.issues, r.more, r.at, r.readAt, r.have = issues, err, r.now(), started, true
	return issues, true, started, nil
}

// fixed is a board.Lister that returns issues already read.
type fixed []state.Issue

func (f fixed) ListIssues(context.Context, config.Repo, string) ([]state.Issue, error) {
	return f, nil
}
