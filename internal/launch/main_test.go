package launch

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/session"
)

// TestMain puts all temp dirs under one root, and after the tests checks that
// no runner (or the fake claude it started) is left running under it. A leftover
// is stopped and fails the run.
func TestMain(m *testing.M) {
	root, err := os.MkdirTemp("", "mudi-launch-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("TMPDIR", root)
	code := m.Run()
	if left := append(reapRunners(root), leaked...); len(left) > 0 {
		fmt.Fprintf(os.Stderr, "launch tests left runners running (process groups %v); stopped them\n", left)
		code = 1
	}
	os.RemoveAll(root)
	os.Exit(code)
}

// runnerGroups lists the process groups of the runners recorded under root that
// are still alive. A runner is a session leader, so its pid is its group id.
// Only a record that is busy (a live runner works on it) and whose pid really
// leads its own group counts: the pid of a finished session may be reused by an
// unrelated process, which must never be signalled.
func runnerGroups(root string) []int {
	var out []int
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "session.json" || filepath.Base(filepath.Dir(p)) != ".mudi" {
			return nil
		}
		wt := filepath.Dir(filepath.Dir(p))
		if rec, ok, _ := session.Load(wt); ok && rec.Busy() && isGroupLeader(rec.PID()) && syscall.Kill(-rec.PID(), 0) == nil {
			out = append(out, rec.PID())
		}
		return nil
	})
	return out
}

// claudeGroups lists the live process groups led by a process whose command
// line names a file under root, such as the fake claude script. claude leads its
// own group, so it is not in its runner's group; once the runner is killed it is
// no longer anyone's child either, and only the process table shows it.
func claudeGroups(root string) []int {
	out, err := exec.Command("ps", "-axo", "pid=,pgid=,command=").Output()
	if err != nil {
		return nil
	}
	var groups []int
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] != f[1] || !strings.Contains(line, root+string(filepath.Separator)) {
			continue
		}
		if pid, err := strconv.Atoi(f[0]); err == nil && pid != os.Getpid() {
			groups = append(groups, pid)
		}
	}
	return groups
}

// isGroupLeader reports whether pid leads its own process group, as a runner
// (started with Setsid) does.
func isGroupLeader(pid int) bool {
	pgid, err := syscall.Getpgid(pid)
	return err == nil && pgid == pid
}

var (
	leakMu sync.Mutex
	leaked []int
)

// reapRunners stops every runner group under root: SIGTERM, a short wait, then
// SIGKILL, then waits until they are gone. It returns the groups it had to stop.
func reapRunners(root string) []int {
	groups := runnerGroups(root)
	for _, g := range claudeGroups(root) {
		if !slices.Contains(groups, g) {
			groups = append(groups, g)
		}
	}
	for _, g := range groups {
		syscall.Kill(-g, syscall.SIGTERM)
	}
	wait := func(d time.Duration) bool {
		end := time.Now().Add(d)
		for time.Now().Before(end) {
			alive := false
			for _, g := range groups {
				if syscall.Kill(-g, 0) == nil {
					alive = true
				}
			}
			if !alive {
				return true
			}
			time.Sleep(10 * time.Millisecond)
		}
		return false
	}
	if !wait(500 * time.Millisecond) {
		for _, g := range groups {
			syscall.Kill(-g, syscall.SIGKILL)
		}
		wait(5 * time.Second)
	}
	return groups
}

// testTempRoot is the directory that holds all of t's temp dirs.
func testTempRoot(t *testing.T) string {
	t.Helper()
	return filepath.Dir(t.TempDir())
}

// stopRunners registers the cleanup that stops the runners a test started, even
// when it fails or ends early. A runner still alive a moment after the test
// body ended is a leak: it is stopped, and TestMain fails the run.
func stopRunners(t *testing.T) {
	t.Helper()
	// The test's temp dir is removed by one cleanup, registered by the first
	// t.TempDir call. Make that call now so this cleanup, registered after it,
	// runs first: the records that name the runners are still there.
	// Look only under this test's own temp dirs, never at another test's.
	own := testTempRoot(t)
	t.Cleanup(func() {
		end := time.Now().Add(2 * time.Second)
		for len(runnerGroups(own)) > 0 && time.Now().Before(end) {
			time.Sleep(10 * time.Millisecond)
		}
		if g := reapRunners(own); len(g) > 0 {
			leakMu.Lock()
			leaked = append(leaked, g...)
			leakMu.Unlock()
			t.Errorf("runners left running at the end of the test (process groups %v); stopped them", g)
		}
	})
}
