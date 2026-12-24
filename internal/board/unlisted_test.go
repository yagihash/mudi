package board_test

import (
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/board"
	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/workspace"
)

// An issue that left the list (closed, or no longer matching the query) keeps
// its worktree, and the queue goes by the worktrees: its running session
// holds a slot and its queued one is started. Unlisted names those issues.
func TestUnlistedNamesTheSessionsOfIssuesThatAreNotListed(t *testing.T) {
	data := t.TempDir()
	repo := config.Repo{Owner: "o", Name: "r"}
	save := func(n int, rec session.Record, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if err := session.Save(workspace.WorktreePath(data, repo, n), rec); err != nil {
			t.Fatal(err)
		}
	}
	out := func(n int) string { return session.OutputPath(workspace.WorktreePath(data, repo, n)) }
	queuedRun := session.QueuedRun{At: time.Now(), Prompt: "go", SystemPrompt: "sp"}
	for _, n := range []int{1, 2} { // 1 is listed, 2 is not
		rec, err := session.NewRunning(os.Getpid(), "s", out(n))
		save(n, rec, err)
	}
	for _, n := range []int{3, 4} { // 3 is listed, 4 is not
		rec, err := session.NewQueued("", out(n), queuedRun)
		save(n, rec, err)
	}
	// Not listed, and nothing of them runs or waits: a stopped session, a
	// runner that died, a broken record, a worktree without a record.
	rec, err := session.NewStopped("s", out(5))
	save(5, rec, err)
	rec, err = session.NewRunning(1<<30, "s", out(6))
	save(6, rec, err)
	save(7, rec, nil)
	if err := os.WriteFile(session.Path(workspace.WorktreePath(data, repo, 7)), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workspace.WorktreePath(data, repo, 8), 0o755); err != nil {
		t.Fatal(err)
	}

	listed := []state.Issue{{Number: 1}, {Number: 3}, {Number: 9}}
	running, queued, err := board.Unlisted(data, repo, listed)
	if err != nil || !reflect.DeepEqual(running, []int{2}) || !reflect.DeepEqual(queued, []int{4}) {
		t.Fatalf("Unlisted = %v, %v, %v; want [2], [4]", running, queued, err)
	}

	// What makes them worth naming: the queue counts the session of the
	// unlisted issue 2, so with a limit of 2 nothing that waits is started.
	if err := os.Remove(session.Path(workspace.WorktreePath(data, repo, 7))); err != nil { // Fill stops at a broken record
		t.Fatal(err)
	}
	q := launch.Queue{DataDir: data, Repo: repo, Max: 2}
	if started, err := q.Fill(); err != nil || len(started) != 0 {
		t.Errorf("Fill = %v, %v; want nothing started at the limit", started, err)
	}

	if running, queued, err := board.Unlisted(t.TempDir(), repo, nil); err != nil || running != nil || queued != nil {
		t.Errorf("Unlisted without worktrees = %v, %v, %v", running, queued, err)
	}
}
