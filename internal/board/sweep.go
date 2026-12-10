package board

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/done"
	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/workspace"
)

// Sweep removes the worktree (with the clones inside it) of every issue in
// issues that state.SectionOf puts in Done and that still has one. For each,
// it first writes the Done record (so the issue stays Done, see
// launch.ReadIssue) and only then removes the worktree. Issues in other
// sections are left alone, and so are Done issues that have no worktree.
//
// It is safe to call on every reload of the screen, and to call again after
// a crash: both steps are idempotent, and from any half-done state (record
// written, worktree still there) the next call settles on "Done record, no
// worktree".
//
// A worktree whose record says a session is queued or running is never
// removed; that is reported as an error naming the issue. A failure on one
// issue does not stop the others: the errors are joined.
//
// issues must come from List, so that their Session matches the records under
// dataDir. Issues that are no longer listed (closed ones) are not swept.
func Sweep(ctx context.Context, dataDir string, repo config.Repo, issues []state.Issue) error {
	wts, err := workspace.IssueWorktrees(dataDir, repo)
	if err != nil {
		return err
	}
	have := make(map[int]string, len(wts))
	for _, w := range wts {
		have[w.Number] = w.Path
	}
	var errs []error
	for _, is := range issues {
		path, ok := have[is.Number]
		if !ok || state.SectionOf(is) != state.Done {
			continue
		}
		if err := sweepOne(ctx, dataDir, repo, is, path); err != nil {
			errs = append(errs, fmt.Errorf("issue #%d: %w", is.Number, err))
		}
	}
	return errors.Join(errs...)
}

func sweepOne(ctx context.Context, dataDir string, repo config.Repo, is state.Issue, worktree string) error {
	// A start of this issue may be running at the same time (the user pressed
	// enter): read the record again and remove under the start's locks.
	return launch.WithLock(worktree, func() error { return sweepLocked(ctx, dataDir, repo, is, worktree) })
}

func sweepLocked(ctx context.Context, dataDir string, repo config.Repo, is state.Issue, worktree string) error {
	rec, ok, err := session.Load(worktree)
	if err != nil {
		return err
	}
	if ok {
		switch rec.State() {
		case session.Queued, session.Running, session.Finished:
			return fmt.Errorf("not removing the worktree: its session is %s", rec.State())
		}
		// Decide from the record just read, not from the Session List read
		// earlier: the record may have changed since (a question, a failure).
		now, err := launch.FromRecord(worktree, rec)
		if err != nil {
			return err
		}
		is.Session = now
		if state.SectionOf(is) != state.Done {
			return errors.New("not removing the worktree: its record changed since the list was read")
		}
		outcome, ended := state.OutcomeOf(now)
		if !ended {
			return errors.New("not removing the worktree: the issue has no ended session")
		}
		dr, err := done.New(rec.SessionID(), outcome, time.Now())
		if err != nil {
			return err
		}
		if err := done.Save(dataDir, repo, is.Number, dr); err != nil {
			return err
		}
	}
	// Without a worktree record the issue is Done by its Done record alone
	// (an earlier sweep wrote it); only the leftover directory goes.
	return workspace.RemoveWorktree(ctx, dataDir, repo, is.Number)
}
