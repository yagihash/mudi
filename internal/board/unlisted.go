package board

import (
	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/workspace"
)

// Unlisted returns the numbers of the issues that have a session running or
// queued under dataDir but are not in issues, in issue-number order. An issue
// leaves the list when it is closed or no longer matches the query, but its
// worktree stays, and the queue counts every worktree (launch.Queue.Fill): a
// session of such an issue goes on holding a slot, and a queued one is still
// started, where the list can not show it. A record that can not be read is
// left out; the queue reports it.
func Unlisted(dataDir string, repo config.Repo, issues []state.Issue) (running, queued []int, err error) {
	wts, err := workspace.IssueWorktrees(dataDir, repo)
	if err != nil {
		return nil, nil, err
	}
	listed := make(map[int]bool, len(issues))
	for _, is := range issues {
		listed[is.Number] = true
	}
	for _, w := range wts {
		if listed[w.Number] {
			continue
		}
		rec, ok, err := session.Load(w.Path)
		switch {
		case err != nil || !ok:
		case rec.State() == session.Queued:
			queued = append(queued, w.Number)
		case rec.Busy():
			running = append(running, w.Number)
		}
	}
	return running, queued, nil
}
