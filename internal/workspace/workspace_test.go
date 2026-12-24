package workspace

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/config"
)

var testRepo = config.Repo{Owner: "o", Name: "r"}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, stderr.String())
	}
	return stdout.String()
}

// bareRemote makes a bare repository with one commit and returns its path.
func bareRemote(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join(root, "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, src, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(src, "README"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, src, "add", ".")
	run(t, src, "commit", "-q", "-m", "init")
	bare := filepath.Join(root, "remote.git")
	run(t, root, "clone", "-q", "--bare", src, bare)
	return bare
}

func TestDataDir(t *testing.T) {
	if got := DataDir("/xdg", "/home/u"); got != "/xdg/mudi" {
		t.Errorf("with XDG_DATA_HOME: %q", got)
	}
	if got := DataDir("", "/home/u"); got != "/home/u/.local/share/mudi" {
		t.Errorf("without XDG_DATA_HOME: %q", got)
	}
}

func TestDefaultDataDirReadsEnv(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "/xdg")
	got, err := DefaultDataDir()
	if err != nil || got != "/xdg/mudi" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestIssueWorktreesListsIssueDirsInNumberOrder(t *testing.T) {
	data := t.TempDir()
	if got, err := IssueWorktrees(data, testRepo); err != nil || len(got) != 0 {
		t.Fatalf("none: %v, %v", got, err)
	}
	for _, n := range []int{10, 2, 7} {
		if err := os.MkdirAll(WorktreePath(data, testRepo, n), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Things that are not issue worktrees are skipped.
	base := filepath.Dir(WorktreePath(data, testRepo, 1))
	_ = os.MkdirAll(filepath.Join(base, "issue-x"), 0o755)
	_ = os.WriteFile(filepath.Join(base, "issue-3"), nil, 0o644)
	got, err := IssueWorktrees(data, testRepo)
	want := []IssueWorktree{{2, WorktreePath(data, testRepo, 2)}, {7, WorktreePath(data, testRepo, 7)}, {10, WorktreePath(data, testRepo, 10)}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v; want %v", got, err, want)
	}
}

// mudi makes the worktree of an issue as a plain directory, and no clone at
// ClonePath. RemoveWorktree also drops a git registration of the worktree in
// such a clone, so the tests of that make both with git.

// newClone makes a git repository at ClonePath and returns its path.
func newClone(t *testing.T, data string) string {
	t.Helper()
	clone := ClonePath(data, testRepo)
	if err := os.MkdirAll(filepath.Dir(clone), 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, filepath.Dir(clone), "clone", "-q", bareRemote(t), clone)
	return clone
}

// addWorktree makes the worktree of issue n a detached git worktree of clone.
func addWorktree(t *testing.T, clone, data string, n int) string {
	t.Helper()
	wt := WorktreePath(data, testRepo, n)
	if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, clone, "worktree", "add", "-q", "--detach", wt)
	return wt
}

func newIssueWorktree(t *testing.T, data string, n int) (clone, wt string) {
	t.Helper()
	clone = newClone(t, data)
	return clone, addWorktree(t, clone, data, n)
}

func registered(t *testing.T, clone, wt string) bool {
	t.Helper()
	_, ok, err := findWorktree(context.Background(), clone, wt)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestRemoveWorktree(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	clone, wt := newIssueWorktree(t, data, 7)
	inner := filepath.Join(wt, "repos", "x", "y")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, inner, "init", "-q")
	if err := os.MkdirAll(filepath.Join(wt, ".mudi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, ".mudi", "session.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ { // the second call finds nothing to do
		if err := RemoveWorktree(ctx, data, testRepo, 7); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("worktree still there: %v", err)
	}
	if strings.Contains(run(t, clone, "worktree", "list"), "issue-7") {
		t.Error("worktree still listed")
	}

	// git adds it again without --force: nothing of the old one is left.
	if again := addWorktree(t, clone, data, 7); again != wt || !registered(t, clone, wt) {
		t.Errorf("recreate: %q, registered = %v", again, registered(t, clone, wt))
	}
}

func TestRemoveWorktreeNothingThere(t *testing.T) {
	data := t.TempDir()
	if err := RemoveWorktree(context.Background(), data, testRepo, 3); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveWorktreeRegistrationOnly(t *testing.T) {
	data := t.TempDir()
	clone, wt := newIssueWorktree(t, data, 4)
	other := filepath.Join(data, "keep")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	if err := RemoveWorktree(context.Background(), data, testRepo, 4); err != nil {
		t.Fatal(err)
	}
	if registered(t, clone, wt) {
		t.Error("registration remains")
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("unrelated directory touched: %v", err)
	}
}

func TestRemoveWorktreeDirectoryOnly(t *testing.T) {
	data := t.TempDir()
	newClone(t, data)
	wt := WorktreePath(data, testRepo, 5)
	if err := os.MkdirAll(filepath.Join(wt, "repos"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RemoveWorktree(context.Background(), data, testRepo, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("directory remains: %v", err)
	}
}

func TestRemoveWorktreeHalfRemoved(t *testing.T) {
	data := t.TempDir()
	clone, wt := newIssueWorktree(t, data, 6)
	if err := os.Remove(filepath.Join(wt, ".git")); err != nil { // checkout partly gone
		t.Fatal(err)
	}
	if err := RemoveWorktree(context.Background(), data, testRepo, 6); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) || registered(t, clone, wt) {
		t.Error("not fully removed")
	}
}

func TestRemoveWorktreeLeavesOtherIssues(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	clone, wt1 := newIssueWorktree(t, data, 1)
	wt2 := addWorktree(t, clone, data, 2)
	if err := RemoveWorktree(ctx, data, testRepo, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt2); err != nil || !registered(t, clone, wt2) || registered(t, clone, wt1) {
		t.Errorf("issue 2 disturbed: %v", err)
	}
}

func TestRemoveWorktreeRejectsBadNumber(t *testing.T) {
	data := t.TempDir()
	for _, n := range []int{0, -1} {
		if err := RemoveWorktree(context.Background(), data, testRepo, n); err == nil {
			t.Errorf("n=%d accepted", n)
		}
	}
}

func lockWorktree(t *testing.T, wt, reason string) {
	t.Helper()
	admin := strings.TrimSpace(run(t, wt, "rev-parse", "--path-format=absolute", "--git-dir"))
	if err := os.WriteFile(filepath.Join(admin, "locked"), []byte(reason), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveWorktreeLockedInitializing(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	clone, wt := newIssueWorktree(t, data, 3)
	lockWorktree(t, wt, "initializing")
	for i := 0; i < 2; i++ {
		if err := RemoveWorktree(ctx, data, testRepo, 3); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
	if registered(t, clone, wt) {
		t.Error("registration left behind")
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("worktree still there: %v", err)
	}
}

func TestRemoveWorktreeLockedForAnotherReason(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	clone, wt := newIssueWorktree(t, data, 4)
	lockWorktree(t, wt, "on a usb stick")
	if err := RemoveWorktree(ctx, data, testRepo, 4); err != nil {
		t.Fatal(err)
	}
	if registered(t, clone, wt) {
		t.Error("registration left behind")
	}
}

func TestGitRunsUntranslated(t *testing.T) {
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	t.Setenv("LANGUAGE", "de")
	// The test means something only where git can speak German.
	probe := exec.Command("git", "rev-parse", "--git-dir")
	probe.Dir = t.TempDir()
	probe.Env = append(os.Environ(), "GIT_CEILING_DIRECTORIES="+filepath.Dir(probe.Dir))
	if out, _ := probe.CombinedOutput(); strings.Contains(string(out), "not a git repository") {
		t.Skip("git has no German translation (or the de_DE locale is missing) here, so it would be English anyway")
	}
	clone, wt := newIssueWorktree(t, t.TempDir(), 9)
	if _, err := git(context.Background(), clone, "worktree", "add", "--detach", wt); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("git output not in English: %v", err)
	}
}
