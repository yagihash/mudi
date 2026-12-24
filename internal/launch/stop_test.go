package launch

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/testgate"
)

const initLine = `{"type":"system","subtype":"init","session_id":"sess-1"}`

// namedFirst makes the env's claude print its session id before it waits on
// its gate, as a real one does at once. It prints it before it logs its call,
// so once waitCalls sees the call the id is in the runner's pipe: the runner
// reads it before the end of a stop.
func (e *queueEnv) namedFirst(line string) {
	e.t.Helper()
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\n" +
		"printf '%s\\n' '" + initLine + "'\n" +
		"{ printf 'arg %s\\n' \"$@\"; printf 'call %s\\n' \"$(basename \"$PWD\")\"; } >> '" + filepath.Join(e.dir, "calls") + "'\n" +
		testgate.WaitInDir(e.dir+"/gate-") +
		"printf '%s\\n' '" + line + "'\n"
	if err := os.WriteFile(filepath.Join(e.dir, "claude"), []byte(script), 0o755); err != nil {
		e.t.Fatal(err)
	}
}

func (e *queueEnv) outcome(n int) state.Outcome {
	e.t.Helper()
	s, err := Read(e.wt(n))
	if err != nil {
		e.t.Fatal(err)
	}
	o, _ := state.OutcomeOf(s)
	return o
}

// Stopping a running session stops claude through its runner: the record is
// Stopped with the session id, the issue stays In progress, and continuing it
// resumes the same session with the user's words.
func TestStopOfARunningSessionAndContinueResumesIt(t *testing.T) {
	e := newQueueEnv(t, done)
	e.namedFirst(done)
	q := e.queue(2)
	e.begin(q, 1, "go", false)
	e.waitCalls(1)

	if err := q.Stop(1); err != nil {
		t.Fatal(err)
	}
	rec, ok, err := session.Load(e.wt(1))
	if err != nil || !ok || rec.State() != session.Stopped || rec.SessionID() != "sess-1" {
		t.Fatalf("record = %+v, %v, %v; want Stopped with sess-1", rec, ok, err)
	}
	if o := e.outcome(1); o != state.Stopped {
		t.Fatalf("outcome = %v, want Stopped", o)
	}
	if _, err := os.Stat(e.wt(1)); err != nil {
		t.Fatalf("the worktree is gone: %v", err)
	}
	// Stopping again changes nothing.
	if err := q.Stop(1); err != nil {
		t.Fatalf("second Stop: %v", err)
	}

	if _, err := q.Continue(1, Options{Options: runner.Options{Prompt: "Handle issue 1.", SystemPrompt: "sp"}}, "do only the docs"); err != nil {
		t.Fatal(err)
	}
	e.waitCalls(2)
	if log := e.callLog(); !strings.Contains(log, "arg --resume\narg sess-1\narg stdin\narg "+session.FollowUpHeading+"\ndo only the docs\n") {
		t.Errorf("claude args = %q, want --resume sess-1 and the user's words after the follow-up heading", log)
	}
	e.finish(1)
	if o := e.outcome(1); o != state.PRsOpened {
		t.Errorf("outcome = %v, want the continued run's", o)
	}
}

// A session stopped before claude named it has nothing to resume: Continue
// starts over from the first instruction the caller made.
func TestContinueWithoutASessionIDStartsOver(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(2)
	wt := e.wt(1)
	if err := os.MkdirAll(session.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := session.Save(wt, mk(t)(session.NewStopped("", session.OutputPath(wt)))); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Continue(1, Options{Options: runner.Options{Prompt: "Handle issue 1.\n\npolicy: next", SystemPrompt: "sp"}}, "next"); err != nil {
		t.Fatal(err)
	}
	e.waitCalls(1)
	log := e.callLog()
	if strings.Contains(log, "arg --resume") || !strings.Contains(log, "arg Handle issue 1.") {
		t.Errorf("claude args = %q, want a fresh start with the first instruction", log)
	}
	e.finish(1)
}

// A queued session is taken out of the queue: it is Stopped, and filling the
// queue no longer starts it.
func TestStopOfAQueuedSessionTakesItOutOfTheQueue(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(1)
	e.begin(q, 1, "go", false)
	if !e.begin(q, 2, "go", false) {
		t.Fatal("issue 2 was not queued")
	}
	if err := q.Stop(2); err != nil {
		t.Fatal(err)
	}
	rec, _, err := session.Load(e.wt(2))
	if err != nil || rec.State() != session.Stopped || rec.SessionID() != "" {
		t.Fatalf("record = %+v, %v; want Stopped", rec, err)
	}
	if e.kind(1) != state.KindRunning {
		t.Errorf("issue 1 kind = %v; stopping issue 2 touched it", e.kind(1))
	}
	e.waitCalls(1)
	e.finish(1)
	if started, err := q.Fill(); err != nil || len(started) != 0 {
		t.Fatalf("Fill = %v, %v; want nothing started", started, err)
	}
	if c := e.calls(); len(c) != 1 || c[0] != filepath.Base(e.wt(1)) {
		t.Errorf("claude ran in %v, want only issue 1's worktree", c)
	}
}

// A queued run that was to continue a session keeps its id when stopped; a
// fresh start that waited does not resume the old one.
func TestStopOfAQueuedResumeKeepsTheSessionID(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(1)
	wt := e.wt(1)
	if err := os.MkdirAll(session.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := session.Save(wt, mk(t)(session.NewWritten("sess-1", session.OutputPath(wt), mustResult(t, question)))); err != nil {
		t.Fatal(err)
	}
	e.begin(q, 2, "go", false) // takes the only slot
	if !e.begin(q, 1, "use B", true) {
		t.Fatal("the resume was not queued")
	}
	if err := q.Stop(1); err != nil {
		t.Fatal(err)
	}
	if rec, _, _ := session.Load(wt); rec.State() != session.Stopped || rec.SessionID() != "sess-1" {
		t.Errorf("record = %+v, want Stopped with sess-1", rec)
	}
	e.waitCalls(1)
	e.finish(2)
}

// Stop refuses what neither runs nor waits, and changes nothing: no session,
// an ended one, and a running record whose runner is gone (it reads as Failed).
func TestStopRefusesWhatIsNotRunningOrQueued(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(2)
	if err := q.Stop(1); !errors.Is(err, ErrNotStoppable) {
		t.Errorf("no session: Stop = %v, want ErrNotStoppable", err)
	}
	for n, rec := range map[int]session.Record{
		2: mk(t)(session.NewWritten("sess-1", session.OutputPath(e.wt(2)), mustResult(t, done))),
		3: mk(t)(session.NewRunning(deadPid(t), "sess-1", session.OutputPath(e.wt(3)))),
	} {
		if err := os.MkdirAll(session.Dir(e.wt(n)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := session.Save(e.wt(n), rec); err != nil {
			t.Fatal(err)
		}
		if err := q.Stop(n); !errors.Is(err, ErrNotStoppable) {
			t.Errorf("#%d: Stop = %v, want ErrNotStoppable", n, err)
		}
		if got, _, _ := session.Load(e.wt(n)); got.State() != rec.State() {
			t.Errorf("#%d: record became %v", n, got.State())
		}
		if session.StopRequested(e.wt(n)) {
			t.Errorf("#%d: a stop was asked of no runner", n)
		}
	}
}

// When the session ends on its own before the stop reaches it, its end is
// kept and Stop says so.
func TestWaitStoppedKeepsAnEndThatCameFirst(t *testing.T) {
	wt := worktree(t)
	if err := session.Save(wt, mk(t)(session.NewWritten("sess-1", session.OutputPath(wt), mustResult(t, done)))); err != nil {
		t.Fatal(err)
	}
	if err := waitStopped(wt); !errors.Is(err, ErrEndedFirst) {
		t.Errorf("waitStopped = %v, want ErrEndedFirst", err)
	}
	if err := session.Save(wt, mk(t)(session.NewStopped("sess-1", session.OutputPath(wt)))); err != nil {
		t.Fatal(err)
	}
	if err := waitStopped(wt); err != nil {
		t.Errorf("waitStopped = %v, want nil for a Stopped record", err)
	}
}

// A request to stop left from before does not stop the next run.
func TestALeftoverStopRequestDoesNotStopTheNextRun(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(2)
	if err := session.RequestStop(e.wt(1)); err != nil {
		t.Fatal(err)
	}
	e.begin(q, 1, "go", false)
	if session.StopRequested(e.wt(1)) {
		t.Error("the start left the old request")
	}
	e.waitCalls(1)
	e.finish(1)
	if o := e.outcome(1); o != state.PRsOpened {
		t.Errorf("outcome = %v, want the run's own", o)
	}
}

// Continue refuses a session that is not stopped, and words that say nothing.
func TestContinueRefusesWhatIsNotStopped(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(2)
	o := Options{Options: runner.Options{Prompt: "Handle issue 1.", SystemPrompt: "sp"}}
	if _, err := q.Continue(1, o, "next"); !errors.Is(err, ErrNotStopped) {
		t.Errorf("no session: Continue = %v, want ErrNotStopped", err)
	}
	wt := e.wt(1)
	if err := os.MkdirAll(session.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := session.Save(wt, mk(t)(session.NewStopped("sess-1", session.OutputPath(wt)))); err != nil {
		t.Fatal(err)
	}
	if _, err := q.Continue(1, o, "  \n"); err == nil {
		t.Error("Continue accepted blank words")
	}
	if c := e.calls(); len(c) != 0 {
		t.Errorf("claude was run: %v", c)
	}
}
