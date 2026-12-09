package launch

import (
	"fmt"

	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/workspace"
)

// ReadIssue reads the session state of issue n of owner/repo: issue number →
// worktree → record. An issue without a worktree is NotStarted.
func ReadIssue(dataDir, owner, repo string, n int) (state.Session, error) {
	return Read(workspace.WorktreePath(dataDir, owner, repo, n))
}

// Read turns the record of a worktree into a state.Session. It is the only
// place that does this.
//
//   - no record: NotStarted
//   - Running with a live runner: Running
//   - Finished with a question: NeedsInput; with done: Ended
//   - Finished with sub_issues: Running. mudi creates the sub-issues and
//     resumes the session (a later goal), so until then the session is
//     in between and not done.
//   - Failed, or Running whose runner died before recording a result (a
//     crash): Ended with outcome Unclear. The session produced no usable
//     answer; showing it among the ended ones tells the user to look, and
//     starting it again is allowed because a dead runner no longer blocks
//     Start. state has no state of its own for this.
func Read(worktree string) (state.Session, error) {
	rec, ok, err := session.Load(worktree)
	if err != nil {
		return nil, err
	}
	if !ok {
		return state.NotStarted(), nil
	}
	switch rec.State {
	case session.Running:
		if session.Alive(rec.PID) {
			return state.Running(), nil
		}
		return state.Ended(state.Unclear)
	case session.Failed:
		return state.Ended(state.Unclear)
	case session.Finished:
		switch r := rec.Result.(type) {
		case result.Question:
			return state.NeedsInput(r.Text)
		case result.SubIssues:
			return state.Running(), nil
		case result.Done:
			return state.Ended(outcome(r.Outcome))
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
