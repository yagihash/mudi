package board

import (
	"context"
	"errors"
	"fmt"
	"os"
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
	return SweepRead(ctx, dataDir, repo, issues, time.Time{})
}

// SweepRead is Sweep for issues read from GitHub from readAt on. What puts an
// issue in Done instead of In review or On hold (its sub-issues) comes from
// GitHub, which a run changes just before its record ends, so an issue whose
// record was written after readAt may still have the sub-issues of before the
// run: it is left for a later sweep, which Pending.Newer tells to read GitHub
// again for.
// A zero readAt puts no bound.
func SweepRead(ctx context.Context, dataDir string, repo config.Repo, issues []state.Issue, readAt time.Time) error {
	p, err := PendingSweeps(dataDir, repo, issues)
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range p.items {
		if !readAt.IsZero() && c.recorded.After(readAt) {
			continue
		}
		if err := sweepOne(ctx, dataDir, repo, c.issue, c.worktree); err != nil {
			errs = append(errs, fmt.Errorf("issue #%d: %w", c.issue.Number, err))
		}
	}
	return errors.Join(errs...)
}

// Pending is the issues a sweep would remove the worktree of: those in Done
// that still have one. It is the one place that decides this, for Sweep and
// for whoever asks whether a sweep is due.
type Pending struct{ items []pendingItem }

type pendingItem struct {
	issue    state.Issue
	worktree string
	// recorded is when the session record of the worktree was last written;
	// zero when it has none.
	recorded time.Time
}

// PendingSweeps lists the issues of issues that Sweep would act on.
func PendingSweeps(dataDir string, repo config.Repo, issues []state.Issue) (Pending, error) {
	wts, err := workspace.IssueWorktrees(dataDir, repo)
	if err != nil {
		return Pending{}, err
	}
	have := make(map[int]string, len(wts))
	for _, w := range wts {
		have[w.Number] = w.Path
	}
	var p Pending
	for _, is := range issues {
		path, ok := have[is.Number]
		if !ok || state.SectionOf(is) != state.Done {
			continue
		}
		item := pendingItem{issue: is, worktree: path}
		if fi, err := os.Stat(session.Path(path)); err == nil {
			item.recorded = fi.ModTime()
		}
		p.items = append(p.items, item)
	}
	return p, nil
}

// Newer reports whether a pending issue has a record written after t, so that
// issues read from GitHub at t may not show what its run did there.
func (p Pending) Newer(t time.Time) bool {
	for _, c := range p.items {
		if c.recorded.After(t) {
			return true
		}
	}
	return false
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
