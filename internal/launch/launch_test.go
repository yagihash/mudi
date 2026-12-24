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
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/testgate"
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
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\n" + testgate.Wait(gate) + "printf '%s\\n' '" + line + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return gate
}

func release(t *testing.T, gate string) {
	t.Helper()
	testgate.Release(t, gate)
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
// not reach the in-process fake GitHub, so it is kept from GitHub altogether
// (githubtest.Unreachable): a write fails, a session with nothing to write
// does not mind.
func modeOf(resume bool) session.Mode {
	if resume {
		return session.ModeResume
	}
	return session.ModeFresh
}

func opts(t *testing.T, wt string, resume bool) Options {
	stopRunners(t)
	mudi(t) // built before Unreachable, which cuts go build off too
	githubtest.Unreachable(t)
	return Options{Options: runner.Options{Worktree: wt, Repo: config.Repo{Owner: "o", Name: "r"}, Issue: 7, Prompt: "go", SystemPrompt: "sp", Mode: modeOf(resume)}, Exe: mudi(t)}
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

// The directory of the records is the user's alone from the first thing that
// is made in it (the lock a start takes), and so is every file of the session.
func TestStartLeavesItsFilesToTheUserAlone(t *testing.T) {
	old := syscall.Umask(0o022) // the usual one: others may read what is made
	t.Cleanup(func() { syscall.Umask(old) })
	wt := worktree(t)
	gate := fakeClaude(t, question)
	if err := Start(opts(t, wt, false)); err != nil {
		t.Fatal(err)
	}
	release(t, gate)
	waitKind(t, wt, state.KindNeedsInput)

	if fi, err := os.Stat(session.Dir(wt)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the directory: %v, %v; want mode 700", fi.Mode().Perm(), err)
	}
	entries, err := os.ReadDir(session.Dir(wt))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		names[e.Name()] = true
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("%s is %o, want 600", e.Name(), got)
		}
	}
	for _, want := range []string{"launch.lock", filepath.Base(session.Path(wt)), filepath.Base(session.OutputPath(wt))} {
		if !names[want] {
			t.Errorf("no %s in %v", want, names)
		}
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
	reapRunners(testTempRoot(t)) // the runner was killed on purpose: also stop what it started before it died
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
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\nprintf '%s\\n' \"$@\" > '" + argsFile + "'\nprintf '%s\\n' '" + done + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := retry(t, opts(t, wt, false)); err != nil {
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
	if err := retry(t, opts(t, wt2, true)); err != nil {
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
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\nprintf '%s\\n' \"$@\" > '" + argsFile + "'\nprintf '%s\\n' '" + done + "'\n"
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
	if err := retry(t, opts(t, wt, false)); err != nil {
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
	if err := retry(t, opts(t, wt2, false)); err != nil {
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

func TestStartRefusesAQueuedSessionAndFillStartsIt(t *testing.T) {
	wt := worktree(t)
	release(t, fakeClaude(t, done))
	rec := mk(t)(session.NewQueued("", session.OutputPath(wt), session.QueuedRun{At: time.Now(), Prompt: "go", SystemPrompt: "sp"}))
	if err := session.Save(wt, rec); err != nil {
		t.Fatal(err)
	}
	if err := Start(opts(t, wt, false)); !errors.Is(err, ErrQueued) {
		t.Fatalf("Start over a queued record: err = %v, want ErrQueued", err)
	}
	if got, _, _ := session.Load(wt); got.State() != session.Queued {
		t.Errorf("the queued record was changed: %v", got.State())
	}
	// The queue itself starts it.
	if err := start(opts(t, wt, false), true); err != nil {
		t.Fatalf("the queue's own start: %v", err)
	}
	waitRecord(t, wt, session.Written)
}

func TestRetryOfAQueuedSessionKeepsTheRecordAndStartsNothing(t *testing.T) {
	wt := worktree(t)
	gate := fakeClaude(t, done)
	at := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	rec := mk(t)(session.NewQueued("", session.OutputPath(wt), session.QueuedRun{At: at, Prompt: "go", SystemPrompt: "sp", Mode: session.ModeFresh}))
	if err := session.Save(wt, rec); err != nil {
		t.Fatal(err)
	}
	o := opts(t, wt, false)
	data := t.TempDir()
	repo := config.Repo{Owner: "o", Name: "r"}
	link := workspace.WorktreePath(data, repo, 7)
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(wt, link); err != nil {
		t.Fatal(err)
	}
	// Twice: asking again for what is queued changes nothing either.
	for i := 0; i < 2; i++ {
		queued, err := Queue{DataDir: data, Repo: repo, Max: 100, Exe: o.Exe}.Retry(7, o)
		if err != nil || !queued {
			t.Fatalf("Retry of a queued record = %v, %v; want queued", queued, err)
		}
	}
	got, _, err := session.Load(wt)
	if err != nil {
		t.Fatal(err)
	}
	run, ok := got.Queued()
	if got.State() != session.Queued || !ok || !run.At.Equal(at) || run.Prompt != "go" {
		t.Errorf("the queued record changed: state %v, run %+v", got.State(), run)
	}
	// Let a claude that was wrongly started finish, then see it left nothing.
	release(t, gate)
	if _, err := os.Stat(session.OutputPath(wt)); err == nil {
		t.Errorf("claude ran: %s exists", session.OutputPath(wt))
	}
}

// An earlier run left an error in the record. A runner that dies before it
// touches the record must not be taken for one that recorded its failure.
func TestRunnerDyingBeforeTheRecordIsAStartFailureNotTheOldError(t *testing.T) {
	wt := worktree(t)
	fakeClaude(t, done)
	if err := session.Save(wt, mk(t)(session.NewFailed("", session.OutputPath(wt), "old failure"))); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), "dies")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := opts(t, wt, false)
	o.Exe = exe
	err := Start(o)
	if err == nil || !strings.Contains(err.Error(), "before recording itself") {
		t.Fatalf("err = %v, want a start failure", err)
	}
	if got, _, _ := session.Load(wt); got.Error() != "old failure" {
		t.Errorf("record = %+v, want the old one untouched", got)
	}
}

// A runner that fails and records the failure is not a start failure, even
// when the failure reads the same as the one before.
func TestRunnerRecordingTheSameFailureAgainIsNotAStartFailure(t *testing.T) {
	wt := worktree(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for range 2 {
		if err := Start(opts(t, wt, false)); err != nil {
			t.Fatal(err)
		}
		waitKind(t, wt, state.KindEnded)
	}
}

func TestRetryInstructionIsNotAnAnswerButAnAnswerIs(t *testing.T) {
	wt := worktree(t)
	release(t, fakeClaude(t, done))
	if err := session.Save(wt, mk(t)(session.NewFailed("sess-1", session.OutputPath(wt), "died after the session id"))); err != nil {
		t.Fatal(err)
	}
	// The first instruction run again: nothing the user said.
	o := opts(t, wt, false)
	o.Prompt = "the first instruction"
	if err := retry(t, o); err != nil {
		t.Fatal(err)
	}
	waitRecord(t, wt, session.Written)
	if as, _ := session.LoadAnswers(wt); len(as) != 0 {
		t.Fatalf("answers = %v, want none", as)
	}

	// An answer, run again after it failed: one line.
	if err := session.Save(wt, mk(t)(session.NewFailed("sess-1", session.OutputPath(wt), "boom"))); err != nil {
		t.Fatal(err)
	}
	o.Prompt, o.Mode = "my answer", session.ModeAnswer
	for range 2 {
		if err := retry(t, o); err != nil {
			t.Fatal(err)
		}
		waitRecord(t, wt, session.Written)
		if err := session.Save(wt, mk(t)(session.NewFailedForAnswer("sess-1", session.OutputPath(wt), "boom", mustAnswer(t, 1, "x")))); err != nil {
			t.Fatal(err)
		}
	}
	if as, _ := session.LoadAnswers(wt); len(as) != 1 || as[0].Text != "my answer" {
		t.Errorf("answers = %v, want one", as)
	}

	// An answer has nothing to continue without a session id.
	wt2 := worktree(t)
	o2 := opts(t, wt2, false)
	o2.Mode = session.ModeAnswer
	if err := retry(t, o2); err == nil {
		t.Error("an answer with no recorded session was started")
	}
}

// waitRecord polls until the record of the worktree is in state st.
func waitRecord(t *testing.T, wt string, st session.State) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		if rec, ok, err := session.Load(wt); err != nil {
			t.Fatal(err)
		} else if ok && rec.State() == st {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("record never reached %s", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestReadIssueReadsTheRecordOnce(t *testing.T) {
	data := t.TempDir()
	repo := config.Repo{Owner: "o", Name: "r"}
	wt := workspace.WorktreePath(data, repo, 3)
	if err := session.Save(wt, mk(t)(session.NewFailed("", session.OutputPath(wt), "boom"))); err != nil {
		t.Fatal(err)
	}
	s, err := ReadIssue(data, repo, 3)
	if err != nil || s.Kind() != state.KindEnded {
		t.Fatalf("ReadIssue = %v, %v", s, err)
	}
}

func TestFromRecordReadsPlansAndRejections(t *testing.T) {
	m := mk(t)
	plan, err := FromRecord("wt", m(session.NewWritten("sid", "out", result.Question{Text: "the plan", Plan: true})))
	if err != nil {
		t.Fatal(err)
	}
	if !state.PlanActions(state.Issue{Session: plan}) {
		t.Error("a plan question is not a plan")
	}
	if q, _ := state.Question(plan); q != "the plan" {
		t.Errorf("plan text = %q", q)
	}
	ask, err := FromRecord("wt", m(session.NewWritten("sid", "out", result.Question{Text: "which?"})))
	if err != nil {
		t.Fatal(err)
	}
	if state.PlanActions(state.Issue{Session: ask}) {
		t.Error("an ordinary question is a plan")
	}
	rej, err := FromRecord("wt", m(session.NewRejected("sid", "out")))
	if err != nil {
		t.Fatal(err)
	}
	if o, ok := state.OutcomeOf(rej); !ok || o != state.Rejected {
		t.Errorf("outcome = %v, %v", o, ok)
	}
	if state.SectionOf(state.Issue{Session: rej}) != state.Done {
		t.Error("rejected is not Done")
	}
}

// A done result that says what it waits for reads as an ended session with
// it; one without (an older record) waits for nothing.
func TestFromRecordReadsWaitingFor(t *testing.T) {
	m := mk(t)
	s, err := FromRecord("wt", m(session.NewWritten("sid", "out", result.Done{Outcome: result.Commented, WaitingFor: "the release"})))
	if err != nil {
		t.Fatal(err)
	}
	if o, _ := state.OutcomeOf(s); o != state.Commented || state.WaitingFor(s) != "the release" {
		t.Errorf("outcome %v, waiting for %q", o, state.WaitingFor(s))
	}
	if got := state.SectionOf(state.Issue{Session: s}); got != state.OnHold {
		t.Errorf("section = %v, want On hold", got)
	}
	old, err := FromRecord("wt", m(session.NewWritten("sid", "out", result.Done{Outcome: result.Commented})))
	if err != nil {
		t.Fatal(err)
	}
	if state.WaitingFor(old) != "" || state.SectionOf(state.Issue{Session: old}) != state.Done {
		t.Errorf("a done result without waiting_for: waiting for %q, section %v", state.WaitingFor(old), state.SectionOf(state.Issue{Session: old}))
	}
}

func mustAnswer(t *testing.T, seq int, text string) session.AnswerRun {
	t.Helper()
	a, err := session.NewAnswerRun(seq, text)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// retry runs the failed session of o.Worktree again through the queue, the way
// mudi does. The queue finds the worktree by issue number, so the test's
// worktree is linked in where the queue looks for issue 7.
func retry(t *testing.T, o Options) error {
	t.Helper()
	data := t.TempDir()
	repo := config.Repo{Owner: "o", Name: "r"}
	link := workspace.WorktreePath(data, repo, 7)
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(o.Worktree, link); err != nil {
		t.Fatal(err)
	}
	_, err := Queue{DataDir: data, Repo: repo, Max: 100, Exe: o.Exe}.Retry(7, o)
	return err
}

// A lock taken while the holder before removes the worktree (a sweep of a
// Done issue that is being started again) holds the launch.lock that is there
// afterwards, in a worktree that exists, not the removed file.
func TestLockAfterTheWorktreeWasRemovedHoldsTheNewLockFile(t *testing.T) {
	wt := filepath.Join(t.TempDir(), "issue-7")
	unlock, err := lock(wt)
	if err != nil {
		t.Fatal(err)
	}
	opened := make(chan struct{})
	got := make(chan func(), 1)
	go func() {
		close(opened)
		u, err := lock(wt)
		if err != nil {
			t.Error(err)
		}
		got <- u
	}()
	<-opened
	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	unlock()
	u := <-got
	if u == nil {
		return
	}
	defer u()
	f, err := os.OpenFile(filepath.Join(session.Dir(wt), "launch.lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("the lock file is not there: %v", err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		t.Error("the lock file that is there is not held")
	}
}

func TestArgsPassTheSubIssueSettings(t *testing.T) {
	o := runner.Options{Worktree: "/w", Repo: config.Repo{Owner: "o", Name: "r"}, Issue: 1, Prompt: "p",
		SubIssue: config.IssueFields{Labels: []string{"a", "b c"}, Assignees: []string{config.Me}}}
	got := strings.Join(Args(o), "\n")
	if want := "-sub-issue-label\na\n-sub-issue-label\nb c\n-sub-issue-assignee\n@me"; !strings.Contains(got, want) {
		t.Errorf("args = %q, want %q in them", got, want)
	}
	o.SubIssue = config.IssueFields{}
	if got := strings.Join(Args(o), " "); strings.Contains(got, "-sub-issue") {
		t.Errorf("args = %q, want no sub-issue flags", got)
	}
}

func TestAStartFailureSaysWhatTheRunnerSaid(t *testing.T) {
	dir := t.TempDir()
	// Start looks for claude first; the runner here ends before it runs it.
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	exe := filepath.Join(dir, "mudi")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\necho 'no such\033[31m flag' >&2\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	o := opts(t, worktree(t), false)
	o.Exe = exe
	err := Start(o)
	if err == nil || !strings.Contains(err.Error(), "exit status 2: no such[31m flag") {
		t.Errorf("Start = %v", err)
	}
}
