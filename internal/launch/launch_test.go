package launch

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/workspace"
)

const (
	question = `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"question","question":"which?"}}`
	done     = `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"done","outcome":"prs_opened"}}`
	subs     = `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"sub_issues","sub_issues":[{"title":"a","body":"b"}]}}`
)

var (
	buildOnce sync.Once
	mudiBin   string
	buildErr  error
)

// mudi builds the real mudi binary once; the runner is started from it.
func mudi(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "mudi-launch-test")
		if err != nil {
			buildErr = err
			return
		}
		mudiBin = filepath.Join(dir, "mudi")
		out, err := exec.Command("go", "build", "-o", mudiBin, "github.com/yagihash/mudi/cmd/mudi").CombinedOutput()
		if err != nil {
			buildErr = errors.New(string(out))
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return mudiBin
}

// fakeClaude installs a `claude` that waits until the file gate exists, then
// prints line and exits. It returns the gate path; open it with release.
func fakeClaude(t *testing.T, line string) (gate string) {
	t.Helper()
	stopRunners(t)
	dir := t.TempDir()
	gate = filepath.Join(dir, "gate")
	script := "#!/bin/sh\ni=0; while [ ! -e '" + gate + "' ] && [ $i -lt 1500 ]; do sleep 0.02; i=$((i+1)); done\nprintf '%s\\n' '" + line + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return gate
}

func release(t *testing.T, gate string) {
	t.Helper()
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func worktree(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// opts sets up a runner that handles issue 7 of o/r. The runner process can
// not reach the in-process fake GitHub, so it is pointed at a host nothing
// listens on: a write fails, a session with nothing to write does not mind.
func opts(t *testing.T, wt string, resume bool) Options {
	stopRunners(t)
	t.Setenv("GH_HOST", "127.0.0.1:1")
	t.Setenv("GH_TOKEN", "x")
	t.Setenv("GH_ENTERPRISE_TOKEN", "x")
	return Options{Options: runner.Options{Worktree: wt, Repo: config.Repo{Owner: "o", Name: "r"}, Issue: 7, Prompt: "go", SystemPrompt: "sp", Resume: resume}, Exe: mudi(t)}
}

// waitKind polls until the worktree reads back as kind.
func waitKind(t *testing.T, wt string, kind state.Kind) state.Session {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		s, err := Read(wt)
		if err != nil {
			t.Fatal(err)
		}
		if s.Kind() == kind {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("session kind = %v, want %v", s.Kind(), kind)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStartReturnsAtOnceAndStateFollowsTheRecord(t *testing.T) {
	wt := worktree(t)
	gate := fakeClaude(t, question)

	if err := Start(opts(t, wt, false)); err != nil {
		t.Fatal(err)
	}
	// The fake is still waiting: Start did not wait for the session.
	if s, err := Read(wt); err != nil || s.Kind() != state.KindRunning {
		t.Fatalf("Read = %v, %v; want running", s, err)
	}
	rec, _, _ := session.Load(wt)
	if rec.State() != session.Running || !session.Alive(rec.PID()) || rec.PID() == os.Getpid() {
		t.Errorf("record = %+v", rec)
	}
	release(t, gate)
	s := waitKind(t, wt, state.KindNeedsInput)
	if q, _ := state.Question(s); q != "which?" {
		t.Errorf("question = %q", q)
	}
}

func TestAnswerAndResumeEnds(t *testing.T) {
	wt := worktree(t)
	gate := fakeClaude(t, question)
	if err := Start(opts(t, wt, false)); err != nil {
		t.Fatal(err)
	}
	release(t, gate)
	waitKind(t, wt, state.KindNeedsInput)

	// Resume with a claude that ends the work.
	if err := os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	gate = fakeClaude(t, done)
	if err := Start(opts(t, wt, true)); err != nil {
		t.Fatal(err)
	}
	waitKind(t, wt, state.KindRunning) // not NeedsInput while resumed
	release(t, gate)
	s := waitKind(t, wt, state.KindEnded)
	if o, _ := state.OutcomeOf(s); o != state.PRsOpened {
		t.Errorf("outcome = %v", o)
	}
}

func TestSubIssuesThatCannotBeCreatedReadAsFailed(t *testing.T) {
	wt := worktree(t)
	gate := fakeClaude(t, subs)
	if err := Start(opts(t, wt, false)); err != nil {
		t.Fatal(err)
	}
	release(t, gate)
	deadline := time.Now().Add(15 * time.Second)
	for {
		rec, _, _ := session.Load(wt)
		if rec.State() == session.Finished && rec.Error() != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("never finished")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if s, err := Read(wt); err != nil || s.Kind() != state.KindEnded {
		t.Errorf("Read = %v, %v; want ended (failed)", s, err)
	}
}

func TestStartTwiceWhileRunningStartsOnce(t *testing.T) {
	wt := worktree(t)
	gate := fakeClaude(t, question)
	if err := Start(opts(t, wt, false)); err != nil {
		t.Fatal(err)
	}
	first, _, _ := session.Load(wt)
	for i := 0; i < 2; i++ {
		if err := Start(opts(t, wt, false)); !errors.Is(err, runner.ErrAlreadyRunning) {
			t.Errorf("second start: err = %v, want ErrAlreadyRunning", err)
		}
	}
	if again, _, _ := session.Load(wt); again.PID() != first.PID() {
		t.Errorf("pid changed %d -> %d", first.PID(), again.PID())
	}
	release(t, gate)
	waitKind(t, wt, state.KindNeedsInput)
}

func TestConcurrentStartsStartOnce(t *testing.T) {
	wt := worktree(t)
	gate := fakeClaude(t, question)
	o := opts(t, wt, false)
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = Start(o) }()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, runner.ErrAlreadyRunning):
			t.Errorf("err = %v", err)
		}
	}
	if ok != 1 {
		t.Errorf("%d starts succeeded, want 1", ok)
	}
	release(t, gate)
	waitKind(t, wt, state.KindNeedsInput)
}

func TestNoRecordAndNoWorktreeAreNotStarted(t *testing.T) {
	if s, err := Read(worktree(t)); err != nil || s.Kind() != state.KindNotStarted {
		t.Errorf("empty worktree: %v, %v", s, err)
	}
	data := t.TempDir()
	if s, err := ReadIssue(data, config.Repo{Owner: "o", Name: "r"}, 7); err != nil || s.Kind() != state.KindNotStarted {
		t.Errorf("no worktree: %v, %v", s, err)
	}
	wt := workspace.WorktreePath(data, config.Repo{Owner: "o", Name: "r"}, 7)
	rec := mk(t)(session.NewWritten("s", session.OutputPath(wt), mustResult(t, done)))
	if err := session.Save(wt, rec); err != nil {
		t.Fatal(err)
	}
	if s, err := ReadIssue(data, config.Repo{Owner: "o", Name: "r"}, 7); err != nil || s.Kind() != state.KindEnded {
		t.Errorf("issue 7: %v, %v", s, err)
	}
	if s, _ := ReadIssue(data, config.Repo{Owner: "o", Name: "r"}, 8); s.Kind() != state.KindNotStarted {
		t.Errorf("issue 8: %v", s)
	}
}

func TestRunnerThatDiedBeforeItsResultIsEnded(t *testing.T) {
	wt := worktree(t)
	// A runner killed mid-session leaves a Running record with a dead pid.
	if err := session.Save(wt, mk(t)(session.NewRunning(deadPid(t), "sess-1", session.OutputPath(wt)))); err != nil {
		t.Fatal(err)
	}
	s, err := Read(wt)
	if err != nil || s.Kind() != state.KindEnded {
		t.Fatalf("Read = %v, %v", s, err)
	}
	if o, _ := state.OutcomeOf(s); o != state.Failed {
		t.Errorf("outcome = %v", o)
	}
	// The stale record does not block starting again, and resuming works.
	gate := fakeClaude(t, done)
	if err := Start(opts(t, wt, true)); err != nil {
		t.Fatal(err)
	}
	release(t, gate)
	if o, _ := state.OutcomeOf(waitKind(t, wt, state.KindEnded)); o != state.PRsOpened {
		t.Errorf("outcome = %v", o)
	}
}

func TestKilledRunnerReadsBackAsEnded(t *testing.T) {
	wt := worktree(t)
	fakeClaude(t, question) // never released
	if err := Start(opts(t, wt, false)); err != nil {
		t.Fatal(err)
	}
	rec, _, _ := session.Load(wt)
	if err := syscall.Kill(-rec.PID(), syscall.SIGKILL); err != nil { // the group: claude is the runner's child
		t.Fatal(err)
	}
	s := waitKind(t, wt, state.KindEnded)
	if o, _ := state.OutcomeOf(s); o != state.Failed {
		t.Errorf("outcome = %v", o)
	}
	reapRunners(testRoot) // the runner was killed on purpose: also stop what it started before it died
}

func TestFailedSessionReadsBackAsEnded(t *testing.T) {
	wt := worktree(t)
	gate := fakeClaude(t, `{"type":"system"}`) // no result line
	if err := Start(opts(t, wt, false)); err != nil {
		t.Fatal(err)
	}
	release(t, gate)
	s := waitKind(t, wt, state.KindEnded)
	if o, _ := state.OutcomeOf(s); o != state.Failed {
		t.Errorf("outcome = %v", o)
	}
}

func TestResumeWithoutSessionIsRefused(t *testing.T) {
	wt := worktree(t)
	fakeClaude(t, question)
	err := Start(opts(t, wt, true))
	if err == nil || !strings.Contains(err.Error(), "nothing to resume") {
		t.Errorf("err = %v", err)
	}
}

func mustResult(t *testing.T, line string) result.Result {
	t.Helper()
	i := strings.Index(line, `"structured_output":`)
	res, err := result.Parse([]byte(strings.TrimSuffix(line[i+len(`"structured_output":`):], "}")))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestRetryResumesWhenThereIsASessionAndStartsOverOtherwise(t *testing.T) {
	// A crashed runner with a session id: retry resumes.
	wt := worktree(t)
	p := exec.Command("true")
	if err := p.Run(); err != nil {
		t.Fatal(err)
	}
	if err := session.Save(wt, mk(t)(session.NewRunning(p.Process.Pid, "sess-1", session.OutputPath(wt)))); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + argsFile + "'\nprintf '%s\\n' '" + done + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := Retry(opts(t, wt, false)); err != nil {
		t.Fatal(err)
	}
	waitKind(t, wt, state.KindEnded)
	if b, _ := os.ReadFile(argsFile); !strings.Contains(string(b), "--resume\nsess-1\n") {
		t.Errorf("claude args = %q, want --resume sess-1", b)
	}

	// A failed record without a session id: retry starts over.
	wt2 := worktree(t)
	if err := session.Save(wt2, mk(t)(session.NewFailed("", session.OutputPath(wt2), "boom"))); err != nil {
		t.Fatal(err)
	}
	if err := Retry(opts(t, wt2, true)); err != nil {
		t.Fatal(err)
	}
	waitKind(t, wt2, state.KindEnded)
	if b, _ := os.ReadFile(argsFile); strings.Contains(string(b), "--resume") {
		t.Errorf("claude args = %q, want a fresh start", b)
	}
}

func TestUnwrittenResultOfADeadRunnerReadsAsFailedAndRetryOnlyWrites(t *testing.T) {
	// claude must not run: it records its arguments if it does.
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + argsFile + "'\nprintf '%s\\n' '" + done + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	// A result with nothing to write, whose runner died: retry settles it.
	wt := worktree(t)
	rec := mk(t)(session.NewFinished(deadPid(t), "sess-1", session.OutputPath(wt), mustResult(t, done)))
	if err := session.Save(wt, rec); err != nil {
		t.Fatal(err)
	}
	if o, _ := state.OutcomeOf(waitKind(t, wt, state.KindEnded)); o != state.Failed {
		t.Fatalf("outcome = %v, want Failed for an unwritten result", o)
	}
	if err := Retry(opts(t, wt, false)); err != nil {
		t.Fatal(err)
	}
	if o, _ := state.OutcomeOf(waitKind(t, wt, state.KindEnded)); o != state.PRsOpened {
		t.Errorf("outcome = %v, want the result as written", o)
	}

	// A result with a comment, and a GitHub that does not answer: retry
	// leaves it unwritten and says why.
	wt2 := worktree(t)
	commented := mustResult(t, strings.Replace(done, `"outcome":"prs_opened"`, `"outcome":"prs_opened","comment":"hi"`, 1))
	rec = mk(t)(session.NewWriteFailed("sess-1", session.OutputPath(wt2), commented, "earlier"))
	if err := session.Save(wt2, rec); err != nil {
		t.Fatal(err)
	}
	if err := Retry(opts(t, wt2, false)); err != nil {
		t.Fatal(err)
	}
	if o, _ := state.OutcomeOf(waitKind(t, wt2, state.KindEnded)); o != state.Failed {
		t.Errorf("outcome = %v", o)
	}
	got, _, _ := session.Load(wt2)
	if got.State() != session.Finished || got.Error() == "" || got.Error() == "earlier" || got.PID() != 0 {
		t.Errorf("record = %+v, want finished with the new reason", got)
	}
	if _, err := os.Stat(argsFile); err == nil {
		t.Error("claude ran")
	}
}

// deadPid is the pid of a process that has ended. A pid can be reused, so it
// looks for one that is dead right now rather than trusting the first.
func deadPid(t *testing.T) int {
	t.Helper()
	for range 10 {
		p := exec.Command("true")
		if err := p.Run(); err != nil {
			t.Fatal(err)
		}
		if !session.Alive(p.Process.Pid) {
			return p.Process.Pid
		}
	}
	t.Fatal("no dead pid found")
	return 0
}

func TestQueuedRecordReadsBackAsQueued(t *testing.T) {
	wt := worktree(t)
	rec := mk(t)(session.NewQueued("", session.OutputPath(wt),
		session.QueuedRun{At: time.Now(), Prompt: "go", SystemPrompt: "sp"}))
	if err := session.Save(wt, rec); err != nil {
		t.Fatal(err)
	}
	// Reading again (as after reopening mudi) gives the same answer.
	for i := 0; i < 2; i++ {
		if s, err := Read(wt); err != nil || s.Kind() != state.KindQueued {
			t.Fatalf("Read = %v, %v; want queued", s, err)
		}
	}
}

// mk turns a constructor's result into a Record, failing the test on an error:
// mk(t)(session.NewRunning(...)).
func mk(t *testing.T) func(session.Record, error) session.Record {
	t.Helper()
	return func(r session.Record, err error) session.Record {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
}
