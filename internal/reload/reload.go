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
	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/tui"
	"github.com/yagihash/mudi/internal/workspace"
)

const (
	// Interval is the time between the end of one read and the start of the
	// next. What moves quickly is the session records on disk (a question
	// arrives, a session ends, a slot frees), and reading them costs nothing,
	// so the screen follows them closely.
	Interval = 3 * time.Second
	// GitHubEvery is how long the issues read from GitHub are reused. Labels,
	// sub-issues and pull request states change slowly and the search is the
	// costly call (it shares GitHub's rate limit with everything else the user
	// does), so it is read this often; r reads it at once.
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
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	mu     sync.Mutex
	issues []state.Issue
	at     time.Time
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
// screen does not go empty for a network error.
func (r *Reloader) Load(ctx context.Context) ([]state.Issue, error) {
	var errs []error
	// Fill first, so a session that just got its slot reads as running.
	if _, err := r.Queue.Fill(); err != nil {
		errs = append(errs, err)
	}
	remote, fresh, err := r.remote(ctx, tui.Refresh(ctx))
	if err != nil {
		errs = append(errs, err)
	}
	issues, listErr := board.List(ctx, fixed(remote), r.Queue.DataDir, r.Queue.Repo, r.Query)
	// Sweep removes a worktree for good, and what puts an issue in Done
	// instead of In review (its sub-issues) comes from GitHub, which a run
	// changes just before its record ends. So Sweep only gets issues GitHub
	// was read for in this Load: when the issues are older and something would
	// be swept, GitHub is read again first, and when that fails nothing is
	// swept (the next Load tries again).
	if !fresh && err == nil && r.wouldSweep(issues) {
		if remote, fresh, err = r.remote(ctx, true); err != nil {
			errs = append(errs, err)
		} else {
			issues, listErr = board.List(ctx, fixed(remote), r.Queue.DataDir, r.Queue.Repo, r.Query)
		}
	}
	if listErr != nil {
		errs = append(errs, listErr)
	}
	if fresh {
		if err := board.Sweep(ctx, r.Queue.DataDir, r.Queue.Repo, issues); err != nil {
			errs = append(errs, err)
		}
	}
	return issues, errors.Join(errs...)
}

// remote returns the issues of GitHub, read again when force is set or the
// last read is older than GitHubEvery; fresh says it was read just now. On a
// failed read it returns the last good one (if any) with the error.
func (r *Reloader) remote(ctx context.Context, force bool) (issues []state.Issue, fresh bool, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.have && !force && r.now().Sub(r.at) < r.GitHubEvery {
		return r.issues, false, nil
	}
	issues, err = r.GitHub.ListIssues(ctx, r.Queue.Repo, r.Query)
	if err != nil {
		return r.issues, false, err
	}
	r.issues, r.at, r.have = issues, r.now(), true
	return issues, true, nil
}

// wouldSweep says whether a Done issue still has a worktree, which Sweep
// would remove.
func (r *Reloader) wouldSweep(issues []state.Issue) bool {
	wts, err := workspace.IssueWorktrees(r.Queue.DataDir, r.Queue.Repo)
	if err != nil {
		return false
	}
	have := make(map[int]bool, len(wts))
	for _, w := range wts {
		have[w.Number] = true
	}
	for _, is := range issues {
		if have[is.Number] && state.SectionOf(is) == state.Done {
			return true
		}
	}
	return false
}

// fixed is a board.Lister that returns issues already read.
type fixed []state.Issue

func (f fixed) ListIssues(context.Context, config.Repo, string) ([]state.Issue, error) {
	return f, nil
}
