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

func TestEnsureCloneTwice(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	remote := bareRemote(t)

	a, err := EnsureClone(ctx, data, testRepo, remote)
	if err != nil {
		t.Fatal(err)
	}
	if a != filepath.Join(data, "repos", "o", "r") {
		t.Errorf("path = %q", a)
	}
	if _, err := os.Stat(filepath.Join(a, "README")); err != nil {
		t.Errorf("clone has no checkout: %v", err)
	}
	// A second call must not touch the existing clone, even with a bad URL.
	b, err := EnsureClone(ctx, data, testRepo, "/nonexistent")
	if err != nil || b != a {
		t.Fatalf("second call: %q, %v", b, err)
	}
	entries, _ := os.ReadDir(filepath.Dir(a))
	if len(entries) != 1 {
		t.Errorf("want one clone, got %d entries", len(entries))
	}
}

func TestEnsureCloneRecoversFromPartial(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	partial := ClonePath(data, testRepo) + ".partial"
	if err := os.MkdirAll(partial, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(partial, "junk"), nil, 0o644)
	if _, err := EnsureClone(ctx, data, testRepo, bareRemote(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(partial); !os.IsNotExist(err) {
		t.Errorf("partial dir left behind: %v", err)
	}
}

func setup(t *testing.T) (ctx context.Context, data, clone string) {
	t.Helper()
	ctx = context.Background()
	data = t.TempDir()
	clone, err := EnsureClone(ctx, data, testRepo, bareRemote(t))
	if err != nil {
		t.Fatal(err)
	}
	return ctx, data, clone
}

func TestEnsureWorktreeTwice(t *testing.T) {
	ctx, data, clone := setup(t)
	want := filepath.Join(data, "worktrees", "o", "r", "issue-7")
	for i := 0; i < 2; i++ {
		got, err := EnsureWorktree(ctx, clone, data, testRepo, 7)
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if got != want {
			t.Fatalf("path = %q, want %q", got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(want, "README")); err != nil {
		t.Errorf("worktree not checked out: %v", err)
	}
	list := run(t, clone, "worktree", "list", "--porcelain")
	if n := strings.Count(list, "issue-7"); n != 1 {
		t.Errorf("worktree listed %d times:\n%s", n, list)
	}
	if !strings.Contains(list, "detached") {
		t.Errorf("worktree is not detached:\n%s", list)
	}
}

func TestEnsureWorktreeEmptyDirLeftBehind(t *testing.T) {
	ctx, data, clone := setup(t)
	path := WorktreePath(data, testRepo, 1)
	os.MkdirAll(path, 0o755)
	if _, err := EnsureWorktree(ctx, clone, data, testRepo, 1); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(run(t, clone, "worktree", "list"), "issue-1") {
		t.Error("worktree not registered")
	}
}

func TestEnsureWorktreeUnregisteredDirIsAnError(t *testing.T) {
	ctx, data, clone := setup(t)
	path := WorktreePath(data, testRepo, 2)
	os.MkdirAll(path, 0o755)
	os.WriteFile(filepath.Join(path, "stray"), nil, 0o644)
	_, err := EnsureWorktree(ctx, clone, data, testRepo, 2)
	if err == nil || !strings.Contains(err.Error(), "not a worktree") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(path, "stray")); err != nil {
		t.Errorf("stray file was touched: %v", err)
	}
}

func TestEnsureWorktreeRecreatesAfterDirectoryDeleted(t *testing.T) {
	ctx, data, clone := setup(t)
	path, err := EnsureWorktree(ctx, clone, data, testRepo, 3)
	if err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(path)
	if _, err := EnsureWorktree(ctx, clone, data, testRepo, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(path, "README")); err != nil {
		t.Error(err)
	}
	if n := strings.Count(run(t, clone, "worktree", "list"), "issue-3"); n != 1 {
		t.Errorf("listed %d times", n)
	}
}

func TestExcludeIdempotentAndEffective(t *testing.T) {
	ctx, data, clone := setup(t)
	wt, err := EnsureWorktree(ctx, clone, data, testRepo, 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureWorktree(ctx, clone, data, testRepo, 4); err != nil {
		t.Fatal(err)
	}
	if err := EnsureExclude(ctx, clone); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(clone, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(b), "\n")
	for _, want := range []string{"repos/", ".mudi/"} {
		n := 0
		for _, l := range lines {
			if l == want {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%q appears %d times in:\n%s", want, n, b)
		}
	}
	for _, p := range []string{"repos/x", ".mudi/x"} {
		full := filepath.Join(wt, p)
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte("x"), 0o644)
	}
	if out := run(t, wt, "status", "--porcelain"); out != "" {
		t.Errorf("status not clean:\n%s", out)
	}
}

func TestExcludeKeepsExistingContent(t *testing.T) {
	ctx, _, clone := setup(t)
	file := filepath.Join(clone, ".git", "info", "exclude")
	os.WriteFile(file, []byte("custom"), 0o644)
	if err := EnsureExclude(ctx, clone); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	if string(b) != "custom\nrepos/\n.mudi/\n" {
		t.Errorf("got %q", b)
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

func TestEnsureWorktreeRepairsInterruptedCheckout(t *testing.T) {
	ctx, data, clone := setup(t)
	path, err := EnsureWorktree(ctx, clone, data, testRepo, 5)
	if err != nil {
		t.Fatal(err)
	}
	other, err := EnsureWorktree(ctx, clone, data, testRepo, 6)
	if err != nil {
		t.Fatal(err)
	}
	// Reproduce what a killed `git worktree add` leaves: registered, locked
	// as "initializing", checkout unfinished.
	admin := strings.TrimSpace(run(t, path, "rev-parse", "--path-format=absolute", "--git-dir"))
	if err := os.WriteFile(filepath.Join(admin, "locked"), []byte("initializing"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(path, "README")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "half"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// Another worktree whose directory vanished must not be pruned by this call.
	gone := filepath.Join(data, "gone")
	run(t, clone, "worktree", "add", "-q", "--detach", gone)
	os.RemoveAll(gone)

	for i := 0; i < 2; i++ {
		if _, err := EnsureWorktree(ctx, clone, data, testRepo, 5); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if _, err := os.Stat(filepath.Join(path, "README")); err != nil {
		t.Errorf("checkout not redone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(path, "half")); !os.IsNotExist(err) {
		t.Errorf("half-checked-out file left: %v", err)
	}
	if _, err := os.Stat(filepath.Join(other, "README")); err != nil {
		t.Errorf("other worktree touched: %v", err)
	}
	list := run(t, clone, "worktree", "list", "--porcelain")
	if n := strings.Count(list, "issue-5"); n != 1 {
		t.Errorf("issue-5 listed %d times:\n%s", n, list)
	}
	if strings.Contains(list, "locked") {
		t.Errorf("still locked:\n%s", list)
	}
	if !strings.Contains(list, "/gone") {
		t.Errorf("unrelated registration was pruned:\n%s", list)
	}
}

func TestEnsureCloneNonGitDirExplainsFix(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	dest := ClonePath(data, testRepo)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := EnsureClone(ctx, data, testRepo, bareRemote(t))
	if err == nil || !strings.Contains(err.Error(), dest) || !strings.Contains(err.Error(), "remove or move it") {
		t.Errorf("err = %v", err)
	}
}

func newIssueWorktree(t *testing.T, data string, n int) (clone, wt string) {
	t.Helper()
	ctx := context.Background()
	clone, err := EnsureClone(ctx, data, testRepo, bareRemote(t))
	if err != nil {
		t.Fatal(err)
	}
	wt, err = EnsureWorktree(ctx, clone, data, testRepo, n)
	if err != nil {
		t.Fatal(err)
	}
	return clone, wt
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

	again, err := EnsureWorktree(ctx, clone, data, testRepo, 7)
	if err != nil || again != wt {
		t.Fatalf("recreate: %q, %v", again, err)
	}
	if !registered(t, clone, wt) {
		t.Error("recreated worktree not registered")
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
	if _, err := EnsureClone(context.Background(), data, testRepo, bareRemote(t)); err != nil {
		t.Fatal(err)
	}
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
	wt2, err := EnsureWorktree(ctx, clone, data, testRepo, 2)
	if err != nil {
		t.Fatal(err)
	}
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

func TestEnsureWorktreeLockedAndGoneExplainsUnlock(t *testing.T) {
	ctx, data, clone := setup(t)
	wt, err := EnsureWorktree(ctx, clone, data, testRepo, 8)
	if err != nil {
		t.Fatal(err)
	}
	lockWorktree(t, wt, "on purpose")
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	_, err = EnsureWorktree(ctx, clone, data, testRepo, 8)
	if err == nil || !strings.Contains(err.Error(), "worktree unlock") || !strings.Contains(err.Error(), "on purpose") {
		t.Fatalf("err = %v, want one that explains git worktree unlock", err)
	}
	// After the user unlocks it, mudi repairs it.
	run(t, clone, "worktree", "unlock", wt)
	if _, err := EnsureWorktree(ctx, clone, data, testRepo, 8); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(wt, "README")); err != nil {
		t.Errorf("not re-created: %v", err)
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
	ctx, data, clone := setup(t)
	wt, err := EnsureWorktree(ctx, clone, data, testRepo, 9)
	if err != nil {
		t.Fatal(err)
	}
	lockWorktree(t, wt, "initializing")
	e, ok, err := findWorktree(ctx, clone, wt)
	if err != nil || !ok || e.lockReason != "initializing" {
		t.Fatalf("%+v %v %v", e, ok, err)
	}
	if _, err := git(ctx, clone, "worktree", "add", "--detach", wt); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("git output not in English: %v", err)
	}
}
