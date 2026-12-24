package reload_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/yagihash/mudi/internal/actions"
	"github.com/yagihash/mudi/internal/board"
	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/done"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/reload"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/testgate"
	"github.com/yagihash/mudi/internal/tui"
	"github.com/yagihash/mudi/internal/workspace"
)

const (
	question = `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"question","question":"which?"}}`
	finish   = `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"done","outcome":"commented"}}`
)

var repo = config.Repo{Owner: "o", Name: "r"}

var (
	buildOnce sync.Once
	mudiBin   string
	buildErr  error
)

func mudi(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "mudi-reload-test")
		if err != nil {
			buildErr = err
			return
		}
		mudiBin = filepath.Join(dir, "mudi")
		if out, err := exec.Command("go", "build", "-o", mudiBin, "github.com/yagihash/mudi/cmd/mudi").CombinedOutput(); err != nil {
			buildErr = errors.New(string(out))
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return mudiBin
}

// world is a data dir, a fake GitHub and a fake claude. The fake logs the
// worktree it runs in, waits for that worktree's gate file, then prints the
// contents of the file "out".
type world struct {
	t     *testing.T
	data  string
	dir   string
	fake  *githubtest.Server
	gh    *github.Client
	clock time.Time
}

func newWorld(t *testing.T) *world {
	t.Helper()
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\necho \"$(basename \"$PWD\")\" >> '" + dir + "/calls'\n" +
		testgate.WaitInDir(dir+"/gate-") +
		"cat '" + dir + "/out'\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	mudi(t)                   // built before Unreachable, which cuts go build off too
	githubtest.Unreachable(t) // the runners' GitHub: never reached, their results write nothing
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	fake := githubtest.New(t, repo.String())
	cl, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, data: data, dir: dir, fake: fake, gh: cl, clock: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)}
	w.output(question)
	t.Cleanup(func() { // let every claude end, so no runner outlives the test
		for n := 1; n <= 9; n++ {
			w.release(n)
		}
		w.waitNoneBusy()
	})
	return w
}

// waitNoneBusy waits until no session of the world is being worked on: every
// claude has printed its result and its runner has recorded the end.
func (w *world) waitNoneBusy() {
	deadline := time.Now().Add(10 * time.Second)
	for {
		var busy []string
		wts, _ := workspace.IssueWorktrees(w.data, repo)
		for _, wt := range wts {
			if rec, ok, _ := session.Load(wt.Path); ok && rec.Busy() {
				busy = append(busy, fmt.Sprintf("#%d (%s)", wt.Number, rec.State()))
			}
		}
		if len(busy) == 0 {
			return
		}
		if time.Now().After(deadline) {
			w.t.Errorf("sessions still busy after 10s: %s", strings.Join(busy, ", "))
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (w *world) output(line string) {
	if err := os.WriteFile(filepath.Join(w.dir, "out"), []byte(line+"\n"), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) release(n int) {
	testgate.Release(w.t, filepath.Join(w.dir, "gate-issue-"+itoa(n)))
}

func itoa(n int) string { return string(rune('0' + n)) }

func (w *world) calls() []string {
	b, _ := os.ReadFile(filepath.Join(w.dir, "calls"))
	return strings.Fields(string(b))
}

// waitCalls waits until claude has been started n times (a start returns when
// the runner recorded itself, a moment before it runs claude).
func (w *world) waitCalls(n int) {
	w.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for len(w.calls()) < n {
		if time.Now().After(deadline) {
			w.t.Fatalf("claude ran %v, want %d times", w.calls(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (w *world) issues(n int) {
	var in []githubtest.Issue
	for i := 1; i <= n; i++ {
		in = append(in, githubtest.Issue{Number: i, Title: "issue " + itoa(i), URL: "https://github.com/o/r/issues/" + itoa(i)})
	}
	w.fake.SetIssues(in...)
}

func (w *world) reloader(max int, githubEvery time.Duration) *reload.Reloader {
	return &reload.Reloader{
		GitHub: w.gh, Query: "is:open", GitHubEvery: githubEvery,
		Queue: launch.Queue{DataDir: w.data, Repo: repo, Max: max, Exe: mudi(w.t)},
	}
}

// screen drives the model like the Bubble Tea runtime, one command at a time.
type screen struct {
	t       *testing.T
	m       tea.Model
	pending []tea.Cmd
}

func newScreen(t *testing.T, w *world, r *reload.Reloader, max int) *screen {
	acts := actions.Actions{Queue: r.Queue, SystemPrompt: "sp"}
	m := tui.New(r.Load, tui.Options{Repo: repo, Query: "is:open", MaxSessions: max, Actions: acts, Interval: 5 * time.Millisecond})
	s := &screen{t: t, m: m}
	s.pending = append(s.pending, m.Init())
	return s
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

func (s *screen) view() string { return ansi.ReplaceAllString(s.m.View().Content, "") }

func (s *screen) send(msg tea.Msg) {
	next, cmd := s.m.Update(msg)
	s.m = next
	s.pending = append(s.pending, cmd)
}

func (s *screen) key(k string) {
	if k == "enter" {
		s.send(tea.KeyPressMsg{Code: tea.KeyEnter})
		return
	}
	s.send(tea.KeyPressMsg{Code: rune(k[0]), Text: k})
}

func (s *screen) typeText(text string) {
	for _, r := range text {
		s.key(string(r))
	}
}

// until runs commands until the screen shows all of want.
func (s *screen) until(want ...string) {
	s.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		v := s.view()
		ok := true
		for _, w := range want {
			ok = ok && strings.Contains(v, w)
		}
		if ok {
			return
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("the screen never showed %q:\n%s", want, v)
		}
		if len(s.pending) == 0 {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		cmd := s.pending[0]
		s.pending = s.pending[1:]
		if cmd == nil {
			continue
		}
		if msg := cmd(); msg != nil {
			s.send(msg)
		}
	}
}

func TestStartAnswerDoneAndTheWorktreeIsCleared(t *testing.T) {
	w := newWorld(t)
	w.issues(2)
	w.release(1)
	r := w.reloader(3, time.Hour)
	s := newScreen(t, w, r, 3)

	s.until("Not started 2")
	s.key("enter") // opens the start screen
	s.until("How should Claude handle it?")
	s.key("enter") // an empty policy starts it
	s.until("Started a session for #1.")
	s.until("1 needs input", "In progress 1", "Not started 1")

	s.key("enter") // answer
	s.typeText("use B")
	w.output(finish)
	s.key("enter")
	s.until("Sent the answer for #1.")
	s.until("Done 1", "Not started 1")
	// The sweep removed the worktree and kept the Done record, so #1 stays Done.
	wt := workspace.WorktreePath(w.data, repo, 1)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(wt); errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the worktree of the Done issue is still there")
		}
		s.until("Done 1")
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok, err := done.Load(w.data, repo, 1); err != nil || !ok {
		t.Errorf("Done record = %v, %v", ok, err)
	}
	s.until("Done 1", "Not started 1")
	if got := w.calls(); len(got) != 2 {
		t.Errorf("claude ran %v, want twice (start, answer) in issue-1", got)
	}
	// The periodic reads reuse the issues of GitHub: the first search, and one
	// more that the sweep of the Done issue needed to be sure of its section.
	if n := len(w.fake.Searches()); n != 2 {
		t.Errorf("GitHub was searched %d times, want 2", n)
	}
}

func TestAtTheLimitTheSecondIsQueuedAndStartsWhenTheFirstEnds(t *testing.T) {
	w := newWorld(t)
	w.issues(2)
	r := w.reloader(1, time.Hour)
	s := newScreen(t, w, r, 1)

	s.until("Not started 2")
	s.key("enter") // opens the start screen
	s.until("How should Claude handle it?")
	s.key("enter") // #1 runs (its claude waits at its gate)
	s.until("Started a session for #1.", "1/1 running")
	s.key("k") // the screen lists Not started (#2) above In progress (#1)
	s.key("enter")
	s.until("How should Claude handle it?")
	s.key("enter")
	s.until("Queued a session for #2.", "1/1 running, 1 queued")
	w.waitCalls(1)
	if got := w.calls(); len(got) != 1 {
		t.Fatalf("claude ran %v, want only issue-1", got)
	}

	w.release(1) // #1 asks its question; its slot is free
	s.until("1 needs input", "1/1 running")
	// The periodic read started #2 into the free slot.
	deadline := time.Now().Add(5 * time.Second)
	for len(w.calls()) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("claude ran %v, want issue-2 after issue-1", w.calls())
		}
		s.until("1 needs input")
		time.Sleep(10 * time.Millisecond)
	}
	if got := w.calls(); got[0] != "issue-1" || got[1] != "issue-2" {
		t.Errorf("claude ran %v", got)
	}
	w.release(2)
	s.until("2 needs input")
}

func TestRReadsGitHubAtOnceAndTheTimerDoesNot(t *testing.T) {
	w := newWorld(t)
	w.issues(1)
	r := w.reloader(3, time.Hour)
	s := newScreen(t, w, r, 3)
	s.until("Not started 1")

	w.issues(2) // GitHub changed
	for i := 0; i < 5; i++ {
		s.until("Not started 1")
		time.Sleep(10 * time.Millisecond)
	}
	if n := len(w.fake.Searches()); n != 1 {
		t.Fatalf("GitHub was searched %d times while the timer ran, want 1", n)
	}
	s.key("r")
	s.until("Not started 2")
	if n := len(w.fake.Searches()); n != 2 {
		t.Errorf("GitHub was searched %d times, want 2", n)
	}
}

func TestAFailedReadOfGitHubKeepsTheLastIssuesAndSaysSo(t *testing.T) {
	w := newWorld(t)
	w.issues(1)
	r := w.reloader(3, 0) // every read goes to GitHub
	s := newScreen(t, w, r, 3)
	s.until("Not started 1")

	w.fake.FailNext("POST", "/graphql", 500)
	s.key("r")
	s.until("could not read", "Not started 1")
	s.key("r")
	s.until("reloaded: 1 issues")
}

// The last listed issue left the list, and another step of the same read
// fails (here Fill, on the broken record of an issue that is not listed).
// What was read is a list without issues: the screen shows that and the
// error, not the issue it had.
func TestAnEmptyListReadWithAnotherErrorIsShownEmpty(t *testing.T) {
	w := newWorld(t)
	w.issues(1)
	r := w.reloader(3, time.Hour)
	s := newScreen(t, w, r, 3)
	s.until("Not started 1")

	w.issues(0)
	wt := workspace.WorktreePath(w.data, repo, 9)
	if err := os.MkdirAll(session.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(session.Path(wt), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.key("r")
	s.until("could not read")
	if v := s.view(); strings.Contains(v, "Not started") || strings.Contains(v, "issue 1") {
		t.Errorf("the screen still shows an issue that is no longer listed:\n%s", v)
	}
}

// Only a read that fails before GitHub was read once has no list, and says so
// with a *tui.NoListError. After a good read a failed one comes with the
// issues of that read, also when it had none.
func TestOnlyAFailedReadBeforeTheFirstGoodOneIsNoList(t *testing.T) {
	w := newWorld(t)
	w.issues(0)
	r := w.reloader(3, 0) // every read goes to GitHub
	var noList *tui.NoListError

	w.fake.FailNext("POST", "/graphql", 500)
	if _, err := r.Load(context.Background()); !errors.As(err, &noList) {
		t.Fatalf("the failed first read = %v, want a NoListError", err)
	}
	if issues, err := r.Load(context.Background()); err != nil || len(issues) != 0 {
		t.Fatalf("Load = %v, %v; want no issues and no error", issues, err)
	}
	w.fake.FailNext("POST", "/graphql", 500)
	if _, err := r.Load(context.Background()); err == nil || errors.As(err, &noList) {
		t.Errorf("a failed read after a good one without issues = %v, want an error that is not a NoListError", err)
	}
}

// An issue GitHub's answer can not be read whole for (here: more sub-issues
// than mudi reads) is left out, and the others are shown with an error that
// names it. The error stays while those issues are shown, also on the reads
// that do not go to GitHub, and goes when the issue can be read again.
func TestAnIssueThatCanNotBeReadIsLeftOutAndTheOthersAreShown(t *testing.T) {
	w := newWorld(t)
	many := githubtest.Issue{Number: 2, Title: "issue 2", URL: "https://github.com/o/r/issues/2"}
	for n := 100; n <= 150; n++ {
		many.SubIssues = append(many.SubIssues, githubtest.SubIssue{Number: n, Title: "s", State: githubtest.IssueOpen})
	}
	w.fake.SetIssues(
		githubtest.Issue{Number: 1, Title: "issue 1", URL: "https://github.com/o/r/issues/1"},
		many,
		githubtest.Issue{Number: 3, Title: "issue 3", URL: "https://github.com/o/r/issues/3"},
	)
	r := w.reloader(3, time.Hour)
	const said = "left out of the list: issue #2: 51 sub-issues"
	for i := 0; i < 3; i++ { // the first reads GitHub, the others do not
		issues, err := r.Load(context.Background())
		if err == nil || !strings.Contains(err.Error(), said) {
			t.Fatalf("Load %d: err = %v, want it to say %q", i, err, said)
		}
		if len(issues) != 2 || issues[0].Number != 1 || issues[1].Number != 3 {
			t.Fatalf("Load %d: issues = %+v, want 1 and 3", i, issues)
		}
	}
	if n := len(w.fake.Searches()); n != 1 {
		t.Errorf("GitHub was searched %d times, want 1", n)
	}
	s := newScreen(t, w, r, 3)
	s.until("Not started 2", "could not read: "+said)

	many.SubIssues = many.SubIssues[:1]
	w.fake.SetIssues(many)
	s.key("r")
	s.until("reloaded: 1 issues")
}

// endedWithPRs puts a Written record that says prs_opened in the worktree of issue n.
func (w *world) endedWithPRs(n int) string {
	w.t.Helper()
	wt := workspace.WorktreePath(w.data, repo, n)
	rec, err := session.NewWritten("sess-1", session.OutputPath(wt), result.Done{Outcome: result.PRsOpened})
	if err != nil {
		w.t.Fatal(err)
	}
	if err := session.Save(wt, rec); err != nil {
		w.t.Fatal(err)
	}
	// Set the record's time itself: the file system's own may be coarser than
	// the time a read started, which would make the record look older.
	now := time.Now()
	if err := os.Chtimes(session.Path(wt), now, now); err != nil {
		w.t.Fatal(err)
	}
	return wt
}

func TestSweepDoesNotActOnStaleSubIssuesOfGitHub(t *testing.T) {
	w := newWorld(t)
	w.issues(1)
	r := w.reloader(3, time.Hour)
	if _, err := r.Load(context.Background()); err != nil { // warms the cache: #1 has no sub-issues
		t.Fatal(err)
	}
	// The run created sub-issues on GitHub and then ended with prs_opened.
	w.fake.SetIssues(githubtest.Issue{Number: 1, Title: "issue 1", URL: "https://github.com/o/r/issues/1",
		SubIssues: []githubtest.SubIssue{{Number: 2, Title: "sub", State: githubtest.IssueOpen}}})
	wt := w.endedWithPRs(1)

	issues, err := r.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("the worktree of an issue on hold was removed: %v", err)
	}
	// Its open sub-issue has no pull request: On hold, not Done.
	if len(issues) != 1 || state.SectionOf(issues[0]) != state.OnHold {
		t.Errorf("issues = %+v, want #1 on hold", issues)
	}
	if n := len(w.fake.Searches()); n != 2 {
		t.Errorf("GitHub was searched %d times, want 2 (the sweep needed a fresh read)", n)
	}

	// Once its sub-issue is closed by a merged pull request the issue is Done and is swept.
	w.fake.SetIssues(githubtest.Issue{Number: 1, Title: "issue 1", URL: "https://github.com/o/r/issues/1",
		SubIssues: []githubtest.SubIssue{{Number: 2, Title: "sub", State: githubtest.IssueClosed,
			ClosedBy: []githubtest.PR{{URL: "https://github.com/o/r/pull/9", State: githubtest.PRMerged, Merged: true}}}}})
	ctx := tui.WithRefresh(context.Background())
	if _, err := r.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the worktree of a Done issue is still there: %v", err)
	}
}

// A session that says which pull requests it opened, on an issue without any
// sub-issue, is not swept as Done: mudi can not see those pull requests, so
// it does not know they are merged, and the worktree is what a fix is asked
// in. Once a sub-issue leads to the merged pull request the issue is Done.
func TestIssueWithPullRequestsNoSubIssueLeadsToIsNotSwept(t *testing.T) {
	w := newWorld(t)
	w.issues(1)
	wt := workspace.WorktreePath(w.data, repo, 1)
	rec, err := session.NewWritten("sess-1", session.OutputPath(wt),
		result.Done{Outcome: result.PRsOpened, PRURLs: []string{"https://github.com/o/app/pull/9"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Save(wt, rec); err != nil {
		t.Fatal(err)
	}
	r := w.reloader(3, 0)
	for i := 0; i < 2; i++ {
		issues, err := r.Load(tui.WithRefresh(context.Background()))
		if err != nil {
			t.Fatal(err)
		}
		if len(issues) != 1 || state.SectionOf(issues[0]) != state.InReview {
			t.Fatalf("issues = %+v, want #1 in review", issues)
		}
		if got := state.UntrackedPRs(issues[0]); len(got) != 1 {
			t.Errorf("untracked = %q, want the reported pull request", got)
		}
		if _, err := os.Stat(wt); err != nil {
			t.Fatalf("the worktree was removed: %v", err)
		}
	}

	w.fake.SetIssues(githubtest.Issue{Number: 1, Title: "issue 1", URL: "https://github.com/o/r/issues/1",
		SubIssues: []githubtest.SubIssue{{Number: 2, Title: "sub", State: githubtest.IssueClosed,
			ClosedBy: []githubtest.PR{{URL: "https://github.com/o/app/pull/9", State: githubtest.PRMerged, Merged: true}}}}})
	if _, err := r.Load(tui.WithRefresh(context.Background())); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the worktree of a Done issue is still there: %v", err)
	}
}

func TestNothingIsSweptWhenGitHubCannotBeReadFresh(t *testing.T) {
	w := newWorld(t)
	w.issues(1)
	r := w.reloader(3, time.Hour)
	if _, err := r.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	wt := w.endedWithPRs(1) // cached #1 has no sub-issues: it reads as Done
	w.fake.FailNext("POST", "/graphql", 500)
	if _, err := r.Load(context.Background()); err == nil {
		t.Error("the failed read was not reported")
	}
	if _, err := os.Stat(wt); err != nil {
		t.Errorf("a worktree was removed on stale issues: %v", err)
	}
	if _, err := r.Load(context.Background()); err != nil { // GitHub is back: now it is swept
		t.Fatal(err)
	}
	if _, err := os.Stat(wt); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the Done issue was not swept once GitHub could be read: %v", err)
	}
}

// afterRead is a GitHub whose read is followed by hook, as a run that ends
// while the list is being read.
type afterRead struct {
	board.Lister
	hook func()
}

func (a afterRead) ListIssues(ctx context.Context, r config.Repo, q string) ([]state.Issue, error) {
	issues, err := a.Lister.ListIssues(ctx, r, q)
	if err == nil && a.hook != nil {
		a.hook()
	}
	return issues, err
}

func TestARecordWrittenDuringTheReadIsNotSweptOnItsSubIssues(t *testing.T) {
	w := newWorld(t)
	w.issues(1)
	var wt string
	r := w.reloader(3, time.Hour)
	r.GitHub = afterRead{Lister: w.gh, hook: func() {
		// The run creates a sub-issue and ends, after GitHub was read.
		w.fake.SetIssues(githubtest.Issue{Number: 1, Title: "issue 1", URL: "https://github.com/o/r/issues/1",
			SubIssues: []githubtest.SubIssue{{Number: 2, Title: "sub", State: githubtest.IssueOpen}}})
		wt = w.endedWithPRs(1)
	}}
	for i := 0; i < 2; i++ {
		if _, err := r.Load(context.Background()); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(wt); err != nil {
			t.Fatalf("load %d: the worktree of an issue on hold was removed: %v", i+1, err)
		}
	}
	if n := len(w.fake.Searches()); n != 2 {
		t.Errorf("GitHub was searched %d times, want 2 (the second Load read it again for the newer record)", n)
	}
}

func TestADoneIssueThatCannotBeSweptDoesNotForceGitHubReads(t *testing.T) {
	w := newWorld(t)
	w.issues(1)
	r := w.reloader(3, time.Hour)
	if _, err := r.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	wt := w.endedWithPRs(1)
	// The Done record can not be written: a file is where its directory goes.
	donePath := workspace.DonePath(w.data, repo, 1)
	if err := os.MkdirAll(filepath.Dir(filepath.Dir(donePath)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Dir(donePath), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Load(context.Background()); err == nil { // the forced read, and the sweep that fails
		t.Fatal("the failed sweep was not reported")
	}
	for i := 0; i < 5; i++ {
		_, _ = r.Load(context.Background())
	}
	if n := len(w.fake.Searches()); n != 2 {
		t.Errorf("GitHub was searched %d times, want 2 (one forced read, none after it)", n)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Errorf("the worktree is gone: %v", err)
	}
}

// A query that matches more issues than one read holds shows the ones read
// and says that others are missing, for as long as that list is shown.
func TestAQueryThatMatchesMoreThanIsReadShowsTheFirstAndSaysSo(t *testing.T) {
	w := newWorld(t)
	var in []githubtest.Issue
	for i := 1; i <= 101; i++ {
		in = append(in, githubtest.Issue{Number: i, Title: "t", URL: fmt.Sprintf("https://github.com/o/r/issues/%d", i)})
	}
	w.fake.SetIssues(in...)
	r := w.reloader(0, time.Hour)
	for i := range 2 {
		issues, err := r.Load(context.Background())
		var more *github.MoreMatchesError
		if !errors.As(err, &more) || more.Matches != 101 {
			t.Fatalf("load %d: err = %v, want a *github.MoreMatchesError for 101 matches", i, err)
		}
		if len(issues) != 100 {
			t.Fatalf("load %d: %d issues, want the first 100", i, len(issues))
		}
	}
	if n := len(w.fake.Searches()); n != 1 {
		t.Errorf("%d searches, want 1: a cut list is a good read and is cached like one", n)
	}
	w.issues(3)
	issues, err := r.Load(tui.WithRefresh(context.Background()))
	if err != nil || len(issues) != 3 {
		t.Fatalf("after the query matches 3: %d issues, %v", len(issues), err)
	}
}

// watched is a reloader that asks the watch before a due read, on a clock
// the test moves.
func (w *world) watched() (*reload.Reloader, func(time.Duration)) {
	now := w.clock
	r := w.reloader(3, 30*time.Second)
	r.Watch, r.Now = w.gh, func() time.Time { return now }
	return r, func(d time.Duration) { now = now.Add(d) }
}

// With a watch, a due read is made only when it can differ from the last:
// GitHub says an issue changed, a change is recent enough that the search may
// not have followed it yet (Settle), or the last read is FullEvery old. In
// between, the watch's 304 answers keep the list, at no cost in rate limit.
func TestTheWatchSparesReadsWhileNothingChanges(t *testing.T) {
	w := newWorld(t)
	w.issues(1)
	r, pass := w.watched()
	load := func(ctx context.Context, wantIssues, wantSearches int, why string) {
		t.Helper()
		issues, err := r.Load(ctx)
		if err != nil {
			t.Fatalf("%s: %v", why, err)
		}
		if len(issues) != wantIssues {
			t.Errorf("%s: %d issues, want %d", why, len(issues), wantIssues)
		}
		if n := len(w.fake.Searches()); n != wantSearches {
			t.Errorf("%s: GitHub was searched %d times, want %d", why, n, wantSearches)
		}
	}
	bg := context.Background()
	load(bg, 1, 1, "the first read")
	load(bg, 1, 1, "not due")
	// The first answer of the watch counts as a change, so the reads go on
	// for Settle (90 s).
	pass(31 * time.Second)
	load(bg, 1, 2, "due, 31 s after a change")
	pass(31 * time.Second)
	load(bg, 1, 3, "due, 62 s after a change")
	for i := 0; i < 5; i++ {
		pass(31 * time.Second)
		load(bg, 1, 3, "due, settled and unchanged")
	}
	// r and the read after an issue was created ask for a read: the watch is not obeyed.
	load(tui.WithRefresh(bg), 1, 4, "asked for")

	w.issues(2)
	load(bg, 1, 4, "changed, but not due")
	pass(31 * time.Second)
	load(bg, 2, 5, "due and changed")
	pass(31 * time.Second)
	load(bg, 2, 6, "due, 31 s after the change")
	pass(31 * time.Second)
	load(bg, 2, 7, "due, 62 s after the change")
	pass(31 * time.Second)
	load(bg, 2, 7, "due, settled")

	// What the watch can not see (a pull request of another repository) is
	// read every FullEvery.
	pass(reload.FullEvery)
	load(bg, 2, 8, "FullEvery after the last read")
	pass(31 * time.Second)
	load(bg, 2, 8, "due after that read, unchanged")

	answers := w.fake.Watches()
	spared := 0
	for _, same := range answers {
		if same {
			spared++
		}
	}
	// Reads 2, 3, 4, 6, 7 and 8 were made although the watch said 304.
	if want := 5 + 1 + 1 + 6; spared != want {
		t.Errorf("the watch answered 304 %d times of %d, want %d", spared, len(answers), want)
	}
}

// A watch that fails spares nothing and breaks nothing: the read is made.
func TestAFailingWatchDoesNotKeepTheListFromBeingRead(t *testing.T) {
	w := newWorld(t)
	w.issues(1)
	r, pass := w.watched()
	if _, err := r.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	pass(10 * time.Minute)
	if _, err := r.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	pass(2 * time.Minute) // settled, and FullEvery is not over
	before := len(w.fake.Searches())
	w.fake.FailNext("GET", "/issues", 500)
	if issues, err := r.Load(context.Background()); err != nil || len(issues) != 1 {
		t.Fatalf("Load = %v, %v; want the issue and no error", issues, err)
	}
	if n := len(w.fake.Searches()); n != before+1 {
		t.Errorf("GitHub was searched %d times after the watch failed, want %d", n, before+1)
	}
}

// The watch says a change once. When the read after it fails, the 304 answers
// that follow do not mean that the list is the current one.
func TestAChangeWhoseReadFailedIsReadLater(t *testing.T) {
	w := newWorld(t)
	w.issues(1)
	r, pass := w.watched()
	bg := context.Background()
	if _, err := r.Load(bg); err != nil {
		t.Fatal(err)
	}
	pass(2 * time.Minute)
	if _, err := r.Load(bg); err != nil {
		t.Fatal(err)
	}
	w.issues(2)
	pass(31 * time.Second)
	w.fake.FailNext("POST", "/graphql", 500)
	if issues, err := r.Load(bg); err == nil || len(issues) != 1 {
		t.Fatalf("the failed read = %d issues, %v", len(issues), err)
	}
	pass(2 * time.Minute) // over Settle, under FullEvery
	if issues, err := r.Load(bg); err != nil || len(issues) != 2 {
		t.Errorf("after it: %d issues, %v; want 2", len(issues), err)
	}
}

// A GitHub that fails is not asked on every Load: the error is repeated until
// the next read is due, or is asked for.
func TestAfterAFailedReadGitHubIsLeftAloneForAWhile(t *testing.T) {
	w := newWorld(t)
	w.issues(1)
	now := w.clock
	r := w.reloader(3, 30*time.Second)
	r.Now = func() time.Time { return now }
	bg := context.Background()
	w.fake.FailNext("POST", "/graphql", 500)
	var noList *tui.NoListError
	for i := range 3 {
		if _, err := r.Load(bg); !errors.As(err, &noList) {
			t.Fatalf("Load %d = %v, want the error of the failed read", i, err)
		}
	}
	if issues, err := r.Load(tui.WithRefresh(bg)); err != nil || len(issues) != 1 {
		t.Fatalf("asked for: %d issues, %v", len(issues), err)
	}
	now = now.Add(31 * time.Second)
	w.fake.FailNext("POST", "/graphql", 500)
	if _, err := r.Load(bg); err == nil {
		t.Fatal("want the error of the failed read")
	}
	now = now.Add(31 * time.Second)
	if issues, err := r.Load(bg); err != nil || len(issues) != 1 {
		t.Errorf("when it is due: %d issues, %v", len(issues), err)
	}
}
