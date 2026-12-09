package launch

import (
	"os"
	"syscall"
	"testing"

	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
)

// A record of a session that ended must not make the reaper signal the
// process whose pid it names: pids are reused.
func TestRunnerGroupsIgnoresRecordsThatAreNotARunner(t *testing.T) {
	if pgid, err := syscall.Getpgid(os.Getpid()); err == nil && pgid == os.Getpid() {
		t.Skip("the test process leads its group, so it looks like a runner")
	}
	root := t.TempDir()
	wt := root + "/wt"
	out := session.OutputPath(wt)
	for name, rec := range map[string]session.Record{
		"running, pid not a group leader":  mk(t)(session.NewRunning(os.Getpid(), "s", out)),
		"finished, pid not a group leader": mk(t)(session.NewFinished(os.Getpid(), "s", out, result.Done{Outcome: result.PRsOpened})),
		"failed":                           mk(t)(session.NewFailed("s", out, "boom")),
	} {
		if err := session.Save(wt, rec); err != nil {
			t.Fatal(err)
		}
		if got := runnerGroups(root); len(got) != 0 {
			t.Errorf("%s: runnerGroups = %v, want none", name, got)
		}
	}
}
