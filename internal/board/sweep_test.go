package board_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/board"
	"github.com/yagihash/mudi/internal/done"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/workspace"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, errb.String())
	}
	return out.String()
}

func bareRemote(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join(root, "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, src, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(src, "README"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, src, "add", ".")
	git(t, src, "commit", "-q", "-m", "init")
	bare := filepath.Join(root, "remote.git")
	git(t, root, "clone", "-q", "--bare", src, bare)
	return bare
}

// mudi makes the worktree of an issue as a plain directory, and no clone at
// workspace.ClonePath. workspace.RemoveWorktree also drops the registration
// of a worktree that is a git worktree of such a clone, so these tests make
// the clone and register their worktrees in it, and check that the
// registration goes with the directory.

// newClone makes a git repository at workspace.ClonePath and returns its path.
func newClone(t *testing.T, data string) string {
	t.Helper()
	clone := workspace.ClonePath(data, repo)
	if err := os.MkdirAll(filepath.Dir(clone), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, filepath.Dir(clone), "clone", "-q", bareRemote(t), clone)
	return clone
}

// worktreeWith makes the worktree of issue n, a git worktree of clone, holding
// record r.
func worktreeWith(t *testing.T, data, clone string, n int, r session.Record, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	wt := workspace.WorktreePath(data, repo, n)
	if err := os.MkdirAll(filepath.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, clone, "worktree", "add", "-q", "--detach", wt)
	if err := session.Save(wt, r); err != nil {
		t.Fatal(err)
	}
	return wt
}

func registered(t *testing.T, clone, wt string) bool {
	t.Helper()
	real, _ := filepath.EvalSymlinks(wt)
	for _, l := range strings.Split(git(t, clone, "worktree", "list", "--porcelain"), "\n") {
		p, ok := strings.CutPrefix(l, "worktree ")
		if !ok {
			continue
		}
		if rp, _ := filepath.EvalSymlinks(p); p == wt || (rp != "" && rp == real) {
			return true
		}
	}
	return false
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestSweep(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	clone := newClone(t, data)
	prs := result.Done{Outcome: result.PRsOpened}

	type c struct {
		name   string
		subs   []githubtest.SubIssue
		rec    func() (session.Record, error)
		remove bool
	}
	cases := []c{
		{name: "commented", remove: true, rec: func() (session.Record, error) {
			return session.NewWritten("sid", "out", result.Done{Outcome: result.Commented})
		}},
		{name: "prs closed", remove: true, subs: []githubtest.SubIssue{closedSub(100)}, rec: func() (session.Record, error) {
			return session.NewWritten("sid", "out", prs)
		}},
		{name: "on hold", subs: []githubtest.SubIssue{closedSub(100), openSub(101)}, rec: func() (session.Record, error) {
			return session.NewWritten("sid", "out", prs)
		}},
		{name: "rejected", remove: true, rec: func() (session.Record, error) { return session.NewRejected("sid", "out") }},
		{name: "needs input", rec: func() (session.Record, error) {
			return session.NewWritten("sid", "out", result.Question{Text: "which?"})
		}},
		{name: "running", rec: func() (session.Record, error) { return session.NewRunning(os.Getpid(), "sid", "out") }},
		{name: "failed", rec: func() (session.Record, error) { return session.NewFailed("sid", "out", "boom") }},
		// A session the user stopped is In progress: its worktree keeps the
		// work done so far for the next instruction.
		{name: "stopped", rec: func() (session.Record, error) { return session.NewStopped("sid", "out") }},
		{name: "stopped before it had an id", rec: func() (session.Record, error) { return session.NewStopped("", "out") }},
	}
	fake := githubtest.New(t, repo.String())
	var in []githubtest.Issue
	wts := map[int]string{}
	for i, tc := range cases {
		n := i + 1
		in = append(in, githubtest.Issue{Number: n, Title: tc.name, URL: fmt.Sprintf("https://github.com/o/r/issues/%d", n), SubIssues: tc.subs})
		r, err := tc.rec()
		wts[n] = worktreeWith(t, data, clone, n, r, err)
	}
	fake.SetIssues(in...)
	cl, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	list := func() []state.Issue {
		t.Helper()
		got, err := board.List(ctx, cl, data, repo, "")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	check := func(label string) {
		t.Helper()
		for i, tc := range cases {
			n := i + 1
			if has := exists(wts[n]); has == tc.remove {
				t.Errorf("%s: %s: worktree exists = %v", label, tc.name, has)
			}
			if has := registered(t, clone, wts[n]); has == tc.remove {
				t.Errorf("%s: %s: registered = %v", label, tc.name, has)
			}
		}
	}

	if err := board.Sweep(ctx, data, repo, list()); err != nil {
		t.Fatal(err)
	}
	check("first")
	after := list()
	if s := state.SectionOf(after[0]); s != state.Done {
		t.Errorf("commented: section %v, want Done", s)
	}
	if s := state.SectionOf(after[1]); s != state.Done {
		t.Errorf("prs closed: section %v, want Done", s)
	}
	if s := state.SectionOf(after[2]); s != state.OnHold {
		t.Errorf("on hold: section %v", s)
	}
	// The rejected issue (the 4th) stays Done, as Rejected, from its Done record.
	if s := state.SectionOf(after[3]); s != state.Done {
		t.Errorf("rejected: section %v, want Done", s)
	}
	if o, _ := state.OutcomeOf(after[3].Session); o != state.Rejected {
		t.Errorf("rejected: outcome %v", o)
	}
	if rec, ok, err := done.Load(data, repo, 4); err != nil || !ok || rec.Outcome() != state.Rejected || rec.SessionID() != "sid" {
		t.Errorf("rejected: done record %+v %v %v", rec, ok, err)
	}

	// Again: the same state.
	if err := board.Sweep(ctx, data, repo, after); err != nil {
		t.Fatal(err)
	}
	check("second")
	if s := state.SectionOf(list()[0]); s != state.Done {
		t.Errorf("section after second sweep = %v", s)
	}
}

func TestSweepSettlesAfterCrashBetweenRecordAndRemoval(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	clone := newClone(t, data)
	r, err := session.NewWritten("sid", "out", result.Done{Outcome: result.Commented})
	wt := worktreeWith(t, data, clone, 1, r, err)
	// The record was written, the worktree was not removed yet.
	rec, _ := done.New("sid", state.Commented, time.Now())
	if err := done.Save(data, repo, 1, rec); err != nil {
		t.Fatal(err)
	}
	fake := githubtest.New(t, repo.String())
	fake.SetIssues(githubtest.Issue{Number: 1, Title: "t", URL: "https://github.com/o/r/issues/1"})
	cl, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	got, err := board.List(ctx, cl, data, repo, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := board.Sweep(ctx, data, repo, got); err != nil {
		t.Fatal(err)
	}
	if exists(wt) || registered(t, clone, wt) {
		t.Fatal("worktree is still there")
	}
	if _, ok, err := done.Load(data, repo, 1); err != nil || !ok {
		t.Fatalf("done record: %v %v", ok, err)
	}
	got, _ = board.List(ctx, cl, data, repo, "")
	if s := state.SectionOf(got[0]); s != state.Done {
		t.Fatalf("section = %v", s)
	}
}

func TestSweepKeepsGoingAfterAFailureAndNamesIt(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	clone := newClone(t, data)
	r, err := session.NewWritten("sid", "out", result.Done{Outcome: result.Commented})
	wt1 := worktreeWith(t, data, clone, 1, r, err)
	r, err = session.NewWritten("sid", "out", result.Done{Outcome: result.Commented})
	wt2 := worktreeWith(t, data, clone, 2, r, err)
	// Issue 1 is Done in the list, but its record now says a session runs.
	is := []state.Issue{{Number: 1}, {Number: 2}}
	for i := range is {
		s, _ := state.Ended(state.Commented)
		is[i].Session = s
	}
	rr, err := session.NewRunning(os.Getpid(), "sid", "out")
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Save(wt1, rr); err != nil {
		t.Fatal(err)
	}
	err = board.Sweep(ctx, data, repo, is)
	if err == nil || !strings.Contains(err.Error(), "#1") {
		t.Fatalf("err = %v, want one naming #1", err)
	}
	if !exists(wt1) {
		t.Error("running worktree was removed")
	}
	if exists(wt2) {
		t.Error("the other worktree was not swept")
	}
	if _, ok, _ := done.Load(data, repo, 1); ok {
		t.Error("a Done record was written for a running session")
	}
}

func TestSweepKeepsWorktreeWhoseRecordChangedAfterList(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	clone := newClone(t, data)
	r, err := session.NewWritten("sid", "out", result.Done{Outcome: result.Commented})
	wt := worktreeWith(t, data, clone, 1, r, err)
	fake := githubtest.New(t, repo.String())
	fake.SetIssues(githubtest.Issue{Number: 1, Title: "t", URL: "https://github.com/o/r/issues/1"})
	cl, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	got, err := board.List(ctx, cl, data, repo, "")
	if err != nil || state.SectionOf(got[0]) != state.Done {
		t.Fatalf("setup: %v %v", state.SectionOf(got[0]), err)
	}
	// The session asks a question after the list was read.
	q, err := session.NewWritten("sid", "out", result.Question{Text: "which?"})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Save(wt, q); err != nil {
		t.Fatal(err)
	}
	if err := board.Sweep(ctx, data, repo, got); err == nil {
		t.Error("sweep of a changed record succeeded")
	}
	if !exists(wt) || !registered(t, clone, wt) {
		t.Error("worktree was removed")
	}
	if _, ok, err := done.Load(data, repo, 1); ok || err != nil {
		t.Errorf("a Done record was written: %v %v", ok, err)
	}
}

// A start of the issue that holds the worktree's locks wins over a sweep that
// began with an older record: the sweep reads again under the locks.
func TestSweepWaitsForAStartAndKeepsItsWorktree(t *testing.T) {
	ctx := context.Background()
	data := t.TempDir()
	clone := newClone(t, data)
	r, err := session.NewWritten("sid", "out", result.Done{Outcome: result.Commented})
	wt := worktreeWith(t, data, clone, 1, r, err)
	fake := githubtest.New(t, repo.String())
	fake.SetIssues(githubtest.Issue{Number: 1, Title: "t", URL: "https://github.com/o/r/issues/1"})
	cl, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	got, err := board.List(ctx, cl, data, repo, "")
	if err != nil || state.SectionOf(got[0]) != state.Done {
		t.Fatalf("setup: %v %v", state.SectionOf(got[0]), err)
	}
	swept := make(chan error, 1)
	err = launch.WithLock(wt, func() error {
		go func() { swept <- board.Sweep(ctx, data, repo, got) }()
		// Wait until the sweep is blocked in flock on the lock this function
		// holds: only then is the record written, so the sweep can only see the
		// started session by having waited for the lock.
		waitBlockedOnLock(t)
		select {
		case err := <-swept:
			t.Errorf("sweep returned while the start held the lock: %v", err)
		default:
		}
		q, err := session.NewQueued("sid", "out", session.QueuedRun{At: time.Now(), Prompt: "go", SystemPrompt: "sp"})
		if err != nil {
			return err
		}
		return session.Save(wt, q)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-swept; err == nil {
		t.Error("sweep of a session that started meanwhile succeeded")
	}
	if !exists(wt) || !registered(t, clone, wt) {
		t.Error("the worktree of a started session was removed")
	}
	if _, ok, err := done.Load(data, repo, 1); ok || err != nil {
		t.Errorf("a Done record was written: %v %v", ok, err)
	}
}

func TestSweepReadLeavesARecordWrittenAfterTheRead(t *testing.T) {
	data := t.TempDir()
	clone := t.TempDir()
	git(t, clone, "clone", "-q", bareRemote(t), "r")
	clone = filepath.Join(clone, "r")
	rec, err := session.NewWritten("sid", "out", result.Done{Outcome: result.Commented})
	wt := worktreeWith(t, data, clone, 1, rec, err)
	issues := []state.Issue{{Number: 1, Session: mustEnded(t, state.Commented)}}

	before := time.Now().Add(-time.Hour)
	p, err := board.PendingSweeps(data, repo, issues)
	if err != nil || !p.Newer(before) {
		t.Fatalf("Newer = %v, %v; want true", p.Newer(before), err)
	}
	if err := board.SweepRead(context.Background(), data, repo, issues, before); err != nil {
		t.Fatal(err)
	}
	if !exists(wt) {
		t.Fatal("a worktree whose record is newer than the read was removed")
	}
	if err := board.SweepRead(context.Background(), data, repo, issues, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if exists(wt) {
		t.Error("a worktree whose record is older than the read was kept")
	}
}

func mustEnded(t *testing.T, o state.Outcome) state.Session {
	t.Helper()
	s, err := state.Ended(o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// waitBlockedOnLock waits until a goroutine of the process is blocked in the
// flock of the launch lock, which the goroutine dump shows from outside.
func waitBlockedOnLock(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	buf := make([]byte, 1<<20)
	for !strings.Contains(string(buf[:runtime.Stack(buf, true)]), "syscall.Flock") {
		if time.Now().After(deadline) {
			t.Fatal("the sweep never blocked on the lock")
		}
		runtime.Gosched()
	}
}
