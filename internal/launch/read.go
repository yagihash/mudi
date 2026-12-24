package launch

import (
	"fmt"

	"github.com/yagihash/mudi/internal/config"
	donerec "github.com/yagihash/mudi/internal/done"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/workspace"
)

// ReadIssue reads the session state of issue n of repo: issue number →
// worktree → record. Without a worktree record the Done record of the issue
// (kept after its worktree is removed) is read; without either the issue is
// NotStarted. The worktree record wins when both exist.
func ReadIssue(dataDir string, repo config.Repo, n int) (state.Session, error) {
	wt := workspace.WorktreePath(dataDir, repo, n)
	rec, ok, err := session.Load(wt)
	if err != nil {
		return nil, err
	}
	if ok {
		return FromRecord(wt, rec)
	}
	done, ok, err := donerec.Load(dataDir, repo, n)
	if err != nil {
		return nil, err
	}
	if !ok {
		return state.NotStarted(), nil
	}
	return state.Ended(done.Outcome())
}

// Read turns the record of a worktree into a state.Session. It is the only
// place that does this.
//
//   - no record: NotStarted
//   - Queued: Queued (waiting for a free slot)
//   - Running, or Finished (the result is not written yet) with a live
//     runner: Running
//   - Written with a question: NeedsInput; with done: Ended, with what it
//     said it waits for (state.WaitingFor) and the pull requests it
//     reported (state.UntrackedPRs)
//   - Stopped (the user stopped it): Ended with outcome Stopped
//   - Failed, or Running or Finished whose runner died (a crash, or a write
//     that failed): Ended with outcome Failed (not Unclear, which means the
//     issue lacks information). state puts it in progress with a retry
//     action; Retry starts it again, which a dead runner no longer blocks.
func Read(worktree string) (state.Session, error) {
	rec, ok, err := session.Load(worktree)
	if err != nil {
		return nil, err
	}
	if !ok {
		return state.NotStarted(), nil
	}
	return FromRecord(worktree, rec)
}

// FromRecord is Read for a record already loaded; worktree is only named in
// an error.
func FromRecord(worktree string, rec session.Record) (state.Session, error) {
	switch rec.State() {
	case session.Queued:
		return state.Queued(), nil
	case session.Running, session.Finished:
		if rec.Busy() {
			return state.Running(), nil
		}
		return state.Ended(state.Failed)
	case session.Failed:
		return state.Ended(state.Failed)
	case session.Rejected:
		return state.Ended(state.Rejected)
	case session.Stopped:
		return state.Ended(state.Stopped)
	case session.Written:
		switch r := rec.Result().(type) {
		case result.Question:
			if r.Plan {
				return state.NeedsPlanApproval(r.Text)
			}
			return state.NeedsInput(r.Text)
		case result.Done:
			return state.EndedReporting(outcome(r.Outcome), r.WaitingFor, r.PRURLs)
		}
	}
	return nil, fmt.Errorf("launch: unreadable record in %s", worktree)
}

func outcome(o result.Outcome) state.Outcome {
	switch o {
	case result.PRsOpened:
		return state.PRsOpened
	case result.Commented:
		return state.Commented
	case result.NeedsHuman:
		return state.NeedsHuman
	}
	return state.Unclear
}
