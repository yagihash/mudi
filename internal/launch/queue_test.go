package launch

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/testgate"
	"github.com/yagihash/mudi/internal/workspace"
)

// queueEnv is a data dir plus a fake claude that logs each invocation (its
// arguments, then its worktree as the last line) and, per issue, waits for a gate file before it
// prints the result line.
type queueEnv struct {
	t     *testing.T
	data  string
	dir   string
	clock time.Time
}

func newQueueEnv(t *testing.T, line string) *queueEnv {
	t.Helper()
	stopRunners(t)
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\n" +
		"{ printf 'arg %s\\n' \"$@\"; printf 'call %s\\n' \"$(basename \"$PWD\")\"; } >> '" + filepath.Join(dir, "calls") + "'\n" +
		testgate.WaitInDir(dir+"/gate-") +
		"printf '%s\\n' '" + line + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	mudi(t)                   // built before Unreachable, which cuts go build off too
	githubtest.Unreachable(t) // the runner's GitHub: never needed for these results
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	// A test that does not end every session lets them end here, so no claude is left waiting.
	t.Cleanup(func() {
		gates, _ := filepath.Glob(filepath.Join(data, "worktrees", "o", "r", "issue-*"))
		for _, g := range gates {
			testgate.Release(t, filepath.Join(dir, "gate-"+filepath.Base(g)))
		}
	})
	return &queueEnv{t: t, data: data, dir: dir, clock: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)}
}

func (e *queueEnv) queue(max int) Queue {
	return Queue{DataDir: e.data, Repo: config.Repo{Owner: "o", Name: "r"}, Max: max, Exe: mudi(e.t), Now: func() time.Time {
		e.clock = e.clock.Add(time.Second)
		return e.clock
	}}
}

func (e *queueEnv) begin(q Queue, n int, prompt string, resume bool) bool {
	e.t.Helper()
	queued, err := q.Begin(n, Options{Options: runner.Options{Prompt: prompt, SystemPrompt: "sp", Mode: modeOf(resume)}})
	if err != nil {
		e.t.Fatal(err)
	}
	return queued
}

func (e *queueEnv) wt(n int) string {
	return workspace.WorktreePath(e.data, config.Repo{Owner: "o", Name: "r"}, n)
}

func (e *queueEnv) kind(n int) state.Kind {
	e.t.Helper()
	s, err := ReadIssue(e.data, config.Repo{Owner: "o", Name: "r"}, n)
	if err != nil {
		e.t.Fatal(err)
	}
	return s.Kind()
}

// finish lets issue n's claude end and waits until it reads as ended.
func (e *queueEnv) finish(n int) {
	e.t.Helper()
	release(e.t, filepath.Join(e.dir, "gate-"+filepath.Base(e.wt(n))))
	waitKind(e.t, e.wt(n), state.KindEnded)
}

// calls returns the worktree names claude was started in, in order.
func (e *queueEnv) calls() []string {
	var out []string
	b, _ := os.ReadFile(filepath.Join(e.dir, "calls"))
	for _, l := range strings.Split(string(b), "\n") {
		if w, ok := strings.CutPrefix(l, "call "); ok {
			out = append(out, w)
		}
	}
	return out
}

// waitCalls waits until claude has been started n times, and returns the
// worktree names. (Start returns once the runner recorded itself, slightly
// before it invokes claude.)
func (e *queueEnv) waitCalls(n int) []string {
	e.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for len(e.calls()) < n {
		if time.Now().After(deadline) {
			e.t.Fatalf("claude started %v, want %d times", e.calls(), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return e.calls()
}

func (e *queueEnv) callLog() string {
	b, _ := os.ReadFile(filepath.Join(e.dir, "calls"))
	return string(b)
}

func equal(a, b []string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }

func TestBeyondTheLimitIsQueuedAndFilledWhenASlotFrees(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(2)
	for n := 1; n <= 3; n++ {
		if queued := e.begin(q, n, "go", false); queued != (n == 3) {
			t.Errorf("issue %d: queued = %v", n, queued)
		}
	}
	if e.kind(1) != state.KindRunning || e.kind(2) != state.KindRunning || e.kind(3) != state.KindQueued {
		t.Fatalf("kinds = %v %v %v", e.kind(1), e.kind(2), e.kind(3))
	}
	if c := e.waitCalls(2); len(c) != 2 {
		t.Errorf("claude started %v, want 2 times", c)
	}
	// Reading the records again (mudi reopened) still says queued.
	if e.kind(3) != state.KindQueued {
		t.Errorf("issue 3 not queued after re-read")
	}

	// No free slot: nothing starts.
	if started, err := q.Fill(); err != nil || len(started) != 0 {
		t.Errorf("Fill with no slot = %v, %v", started, err)
	}
	e.finish(1)
	started, err := q.Fill()
	if err != nil || len(started) != 1 || started[0] != e.wt(3) {
		t.Fatalf("Fill = %v, %v", started, err)
	}
	if e.kind(3) != state.KindRunning && e.kind(3) != state.KindEnded {
		t.Errorf("issue 3 = %v", e.kind(3))
	}
	// A second Fill starts nothing twice.
	if started, err := q.Fill(); err != nil || len(started) != 0 {
		t.Errorf("second Fill = %v, %v", started, err)
	}
	if c := e.waitCalls(3); len(c) != 3 {
		t.Errorf("claude started %v, want 3 times", c)
	}
}

func TestQueuedAreStartedOldestFirstAndQueueingTwiceKeepsTheFirstTime(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(1)
	e.begin(q, 5, "go", false)
	e.begin(q, 9, "go", false) // queued first
	e.begin(q, 7, "go", false)
	rec, _, _ := session.Load(e.wt(9))
	qr0, _ := rec.Queued()
	first := qr0.At
	e.begin(q, 9, "go", false) // again: still one entry, same time
	if _, err := q.Begin(9, Options{Options: runner.Options{Prompt: "other prompt", SystemPrompt: "sp", Mode: modeOf(false)}}); !errors.Is(err, ErrAlreadyQueued) {
		t.Errorf("a different request for a queued issue: err = %v, want ErrAlreadyQueued", err)
	}
	rec, _, _ = session.Load(e.wt(9))
	qr, _ := rec.Queued()
	if rec.State() != session.Queued || !qr.At.Equal(first) || qr.Prompt != "go" {
		t.Errorf("record after queueing twice = %+v", qr)
	}

	e.finish(5)
	if started, err := q.Fill(); err != nil || len(started) != 1 || started[0] != e.wt(9) {
		t.Fatalf("Fill = %v, %v; want issue 9", started, err)
	}
	if e.kind(7) != state.KindQueued {
		t.Errorf("issue 7 = %v, want queued", e.kind(7))
	}
	e.finish(9)
	if started, _ := q.Fill(); len(started) != 1 || started[0] != e.wt(7) {
		t.Errorf("Fill = %v; want issue 7", started)
	}
	if c := e.waitCalls(3); !equal(c, []string{"issue-5", "issue-9", "issue-7"}) {
		t.Errorf("calls = %v", c)
	}
}

func TestQueuedResumeKeepsTheAnswerAndSessionID(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(1)
	// Issue 1 asked a question in an earlier session.
	rec := mk(t)(session.NewWritten("sess-1", session.OutputPath(e.wt(1)), mustResult(t, question)))
	if err := session.Save(e.wt(1), rec); err != nil {
		t.Fatal(err)
	}
	e.begin(q, 2, "go", false) // takes the only slot
	if !e.begin(q, 1, "use option B", true) {
		t.Fatal("resume was not queued")
	}
	if e.kind(1) != state.KindQueued {
		t.Fatalf("kind = %v", e.kind(1))
	}
	e.finish(2)
	if started, err := q.Fill(); err != nil || len(started) != 1 {
		t.Fatalf("Fill = %v, %v", started, err)
	}
	waitKind(t, e.wt(1), state.KindRunning)
	e.waitCalls(2)
	if log := e.callLog(); !strings.Contains(log, "arg --resume\narg sess-1\narg stdin\narg use option B\n") {
		t.Errorf("claude args = %q, want --resume sess-1 and the answer", log)
	}
}

func TestQueuedRunKeepsTheSubIssueSettings(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(1)
	e.begin(q, 1, "go", false) // takes the only slot
	sub := config.IssueFields{Labels: []string{"from-mudi"}, Assignees: []string{config.Me, "octocat"}}
	queued, err := q.Begin(2, Options{Options: runner.Options{Prompt: "go", SystemPrompt: "sp", SubIssue: sub}})
	if err != nil || !queued {
		t.Fatalf("Begin = %v, %v", queued, err)
	}
	rec, _, err := session.Load(e.wt(2))
	if err != nil {
		t.Fatal(err)
	}
	run, ok := rec.Queued()
	if !ok || !equal(run.SubIssueLabels, sub.Labels) || !equal(run.SubIssueAssignees, sub.Assignees) {
		t.Errorf("queued run = %+v", run)
	}
}

func TestResumeWithoutSessionIsNotQueued(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(1)
	e.begin(q, 2, "go", false)
	if _, err := q.Begin(1, Options{Options: runner.Options{Prompt: "a", SystemPrompt: "sp", Mode: session.ModeResume}}); err == nil {
		t.Error("queued a resume that has nothing to resume")
	}
	if e.kind(1) != state.KindNotStarted {
		t.Errorf("kind = %v", e.kind(1))
	}
	// Let the running session of issue 2 end, so its runner is not still
	// writing into the directory when the test's cleanup removes it.
	e.finish(2)
}

func TestBeginOnARunningIssueIsNotQueued(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(1)
	e.begin(q, 1, "go", false)
	e.waitCalls(1)
	_, err := q.Begin(1, Options{Options: runner.Options{Prompt: "go", SystemPrompt: "sp"}})
	if err == nil || !strings.Contains(err.Error(), "already running") {
		t.Errorf("err = %v", err)
	}
	if e.kind(1) != state.KindRunning || len(e.calls()) != 1 {
		t.Errorf("kind = %v, calls = %v", e.kind(1), e.calls())
	}
}

func TestRetryKeepsToTheLimit(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(1)
	e.begin(q, 1, "go", false)
	queued, err := q.Retry(2, Options{Options: runner.Options{Prompt: "again", SystemPrompt: "sp", Mode: modeOf(false)}})
	if err != nil || !queued {
		t.Fatalf("Retry at the limit = %v, %v; want queued", queued, err)
	}
	if e.kind(1) != state.KindRunning || e.kind(2) != state.KindQueued {
		t.Fatalf("kinds = %v %v", e.kind(1), e.kind(2))
	}
	e.finish(1)
	queued, err = q.Retry(2, Options{Options: runner.Options{Prompt: "again", SystemPrompt: "sp", Mode: modeOf(false)}})
	if err != nil || !queued {
		t.Fatalf("Retry of a queued issue = %v, %v; want still queued", queued, err)
	}
	if started, err := q.Fill(); err != nil || len(started) != 1 || started[0] != e.wt(2) {
		t.Fatalf("Fill = %v, %v", started, err)
	}
	if c := e.waitCalls(2); len(c) != 2 {
		t.Errorf("claude started %v, want 2 times", c)
	}
}

func TestRetryAtTheLimitWaitsAndKeepsWhatTheRetryNeeds(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(1)
	e.begin(q, 1, "go", false)
	o := Options{Options: runner.Options{Prompt: "again", SystemPrompt: "sp"}}

	// A failed answer run waits for a slot like any other start, and keeps the
	// answer's number: the answers file already holds it.
	fa, err := session.NewFailedForAnswer("sid", session.OutputPath(e.wt(2)), "boom", mustAnswer(t, 1, "yes"))
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(e.wt(2), 0o755)
	if err := session.Save(e.wt(2), fa); err != nil {
		t.Fatal(err)
	}
	if err := session.AppendAnswer(e.wt(2), session.Answer{Seq: 1, At: time.Now(), Text: "yes"}); err != nil {
		t.Fatal(err)
	}
	oa := Options{Options: runner.Options{Prompt: "yes", SystemPrompt: "sp", Mode: session.ModeAnswer}}
	if queued, err := q.Retry(2, oa); err != nil || !queued {
		t.Fatalf("Retry of a failed answer at the limit = %v, %v; want queued", queued, err)
	}
	got, _, _ := session.Load(e.wt(2))
	run, ok := got.Queued()
	if got.State() != session.Queued || !ok || run.Answer.Seq() != 1 || run.Answer.Text() != "yes" || !run.Mode.Answers() || run.Prompt != "yes" {
		t.Fatalf("record = %v, queued run %+v", got.State(), run)
	}
	e.finish(1)
	if started, err := q.Fill(); err != nil || len(started) != 1 || started[0] != e.wt(2) {
		t.Fatalf("Fill = %v, %v", started, err)
	}
	e.finish(2)
	waitKind(t, e.wt(2), state.KindEnded)
	if !strings.Contains(e.callLog(), "arg yes\n") {
		t.Errorf("the answer was not sent again:\n%s", e.callLog())
	}
	if answers, _ := session.LoadAnswers(e.wt(2)); len(answers) != 1 {
		t.Errorf("answers = %+v, want the one answer kept once", answers)
	}

	// A result that was not written is written again, without claude.
	wf, err := session.NewWriteFailed("sid", session.OutputPath(e.wt(3)), result.Done{Outcome: result.Commented}, "github down")
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(e.wt(3), 0o755)
	if err := session.Save(e.wt(3), wf); err != nil {
		t.Fatal(err)
	}
	if queued, err := q.Retry(3, o); err != nil || queued {
		t.Fatalf("Retry of an unwritten result = %v, %v; want started", queued, err)
	}
	if got, _, _ := session.Load(e.wt(3)); got.State() == session.Queued {
		t.Error("the unwritten result was queued")
	}
	if c := e.calls(); len(c) > 2 {
		t.Errorf("claude was started for the unwritten result: %v", c)
	}
}

// Proposed sub-issues that were not created are created by a retry, and then
// claude is resumed in the same runner (runner's
// TestSubIssueFailureIsRetriedWithoutDoublingAnything). So that retry needs a
// slot: at the limit it is refused and the result is kept, and it starts once
// a session has ended.
func TestRetryOfUncreatedSubIssuesKeepsToTheLimit(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(1)
	e.begin(q, 1, "go", false)
	proposed := result.SubIssues{Issues: []result.SubIssue{{Title: "a", Body: "b"}}}
	wf, err := session.NewWriteFailed("sid", session.OutputPath(e.wt(2)), proposed, "github down")
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(e.wt(2), 0o755)
	if err := session.Save(e.wt(2), wf); err != nil {
		t.Fatal(err)
	}
	before := touch(e.wt(2))
	o := Options{Options: runner.Options{Prompt: "again", SystemPrompt: "sp"}}
	if queued, err := q.Retry(2, o); !errors.Is(err, ErrNoSlot) || queued {
		t.Fatalf("Retry at the limit = %v, %v; want ErrNoSlot", queued, err)
	}
	got, _, _ := session.Load(e.wt(2))
	if _, subs := got.Result().(result.SubIssues); touch(e.wt(2)) != before || got.State() != session.Finished || !subs || got.PID() != 0 {
		t.Fatalf("the record changed: %v, pid %d, result %+v", got.State(), got.PID(), got.Result())
	}
	if started, err := q.Fill(); err != nil || len(started) != 0 {
		t.Errorf("Fill = %v, %v; want nothing started", started, err)
	}

	e.finish(1)
	if queued, err := q.Retry(2, o); err != nil || queued {
		t.Fatalf("Retry with a free slot = %v, %v; want started", queued, err)
	}
}

func TestAWorktreeLockDoesNotHoldUpTheQueueOfOtherIssues(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(3)
	inside, release := make(chan struct{}), make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_ = WithLock(e.wt(1), func() error { // a sweep removing a worktree
			close(inside)
			<-release
			return nil
		})
	}()
	<-inside
	began := make(chan error, 1)
	go func() {
		_, err := q.Begin(2, Options{Options: runner.Options{Prompt: "go", SystemPrompt: "sp"}})
		began <- err
	}()
	select {
	case err := <-began:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Error("Begin of another issue waited for the lock of issue 1")
	}
	close(release)
	<-finished
}

// A request for changes that waits for a slot keeps the follow-up heading in
// its queued run, and a run queued before mudi added the heading (its prompt
// is the user's words alone) is still sent as it was recorded.
func TestQueuedFixKeepsTheFollowUpHeadingAndAnOldQueuedRunIsSentAsItIs(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(1)
	for _, n := range []int{1, 3} {
		rec := mk(t)(session.NewWritten("sess-1", session.OutputPath(e.wt(n)), mustResult(t, done)))
		if err := session.Save(e.wt(n), rec); err != nil {
			t.Fatal(err)
		}
	}
	e.begin(q, 2, "go", false) // takes the only slot
	queued, err := q.Fix(1, Options{Options: runner.Options{Prompt: "Handle issue 1.", SystemPrompt: "sp"}}, "also rename x")
	if err != nil || !queued {
		t.Fatalf("Fix = %v, %v; want queued", queued, err)
	}
	got, _, _ := session.Load(e.wt(1))
	if run, ok := got.Queued(); !ok || run.Prompt != session.FollowUp("also rename x") || !run.Mode.Answers() {
		t.Fatalf("queued run = %+v, want the words after the follow-up heading, as an answer", run)
	}
	// What an older mudi queued for issue 3: the words alone.
	old, err := session.NewQueued("sess-1", session.OutputPath(e.wt(3)), session.QueuedRun{At: time.Now(), Prompt: "old words", SystemPrompt: "sp", Mode: session.ModeAnswer})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Save(e.wt(3), old); err != nil {
		t.Fatal(err)
	}
	e.finish(2)
	if started, err := q.Fill(); err != nil || len(started) != 1 || started[0] != e.wt(1) {
		t.Fatalf("Fill = %v, %v; want issue 1", started, err)
	}
	e.waitCalls(2)
	e.finish(1)
	if started, err := q.Fill(); err != nil || len(started) != 1 || started[0] != e.wt(3) {
		t.Fatalf("Fill = %v, %v; want issue 3", started, err)
	}
	e.waitCalls(3)
	log := e.callLog()
	if !strings.Contains(log, "arg --resume\narg sess-1\narg stdin\narg "+session.FollowUp("also rename x")+"\n") {
		t.Errorf("claude args = %q, want the queued fix after the follow-up heading", log)
	}
	if !strings.Contains(log, "arg --resume\narg sess-1\narg stdin\narg old words\n") {
		t.Errorf("claude args = %q, want the old queued run's words as they were", log)
	}
}

// The broken record of one issue is reported, and does not keep the others
// from starting.
func TestABrokenRecordDoesNotHoldUpTheQueue(t *testing.T) {
	e := newQueueEnv(t, done)
	if err := session.MakeDir(e.wt(1)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(session.Path(e.wt(1)), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := mk(t)(session.NewQueued("", session.OutputPath(e.wt(2)), session.QueuedRun{At: time.Now(), Prompt: "go", SystemPrompt: "sp"}))
	if err := session.Save(e.wt(2), rec); err != nil {
		t.Fatal(err)
	}
	started, err := e.queue(1).Fill()
	if err == nil || len(started) != 1 || filepath.Base(started[0]) != filepath.Base(e.wt(2)) {
		t.Errorf("Fill = %v, %v; want issue 2 started and the error of issue 1", started, err)
	}
	e.finish(2)
	e.waitCalls(1)
}
