package launch

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
)

// stopWith saves a record for issue n that stopped with res.
func (e *queueEnv) stopWith(n int, res result.Result) {
	e.t.Helper()
	wt := e.wt(n)
	if err := os.MkdirAll(session.Dir(wt), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := session.Save(wt, mk(e.t)(session.NewWritten("sess-1", session.OutputPath(wt), res))); err != nil {
		e.t.Fatal(err)
	}
}

func planOpts() Options {
	return Options{Options: runner.Options{SystemPrompt: "sp"}}
}

func TestApproveResumesWithTheApprovalPrompt(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(2)
	e.stopWith(1, result.Question{Text: "plan", Plan: true})
	release(t, filepath.Join(e.dir, "gate-"+filepath.Base(e.wt(1))))

	if queued, err := q.Approve(1, planOpts()); err != nil || queued {
		t.Fatalf("Approve = %v, %v", queued, err)
	}
	e.waitCalls(1)
	waitKind(t, e.wt(1), state.KindEnded)
	log := e.callLog()
	for _, want := range []string{"arg --resume\n", "arg sess-1\n", "arg " + ApprovalPrompt + "\n"} {
		if !strings.Contains(log, want) {
			t.Errorf("claude args lack %q:\n%s", want, log)
		}
	}
	if as, _ := session.LoadAnswers(e.wt(1)); len(as) != 1 || as[0].Text != ApprovalPrompt {
		t.Errorf("answers = %v", as)
	}
}

func TestApproveThatReturnsSubIssuesAdvancesTheRecord(t *testing.T) {
	e := newQueueEnv(t, subs)
	e.stopWith(1, result.Question{Text: "plan", Plan: true})
	release(t, filepath.Join(e.dir, "gate-"+filepath.Base(e.wt(1))))
	if _, err := e.queue(2).Approve(1, planOpts()); err != nil {
		t.Fatal(err)
	}
	e.waitCalls(1)
	// GitHub is unreachable from the runner, so the write fails: the record
	// left the plan all the same.
	waitKind(t, e.wt(1), state.KindEnded)
}

func TestReviseSendsThePrefixAndTheUsersWords(t *testing.T) {
	e := newQueueEnv(t, question)
	e.stopWith(1, result.Question{Text: "plan", Plan: true})
	release(t, filepath.Join(e.dir, "gate-"+filepath.Base(e.wt(1))))
	q := e.queue(2)
	if _, err := q.Revise(1, planOpts(), "  "); err == nil {
		t.Error("an empty revision was accepted")
	}
	if _, err := q.Revise(1, planOpts(), "also touch repo b"); err != nil {
		t.Fatal(err)
	}
	e.waitCalls(1)
	// A plan answer would be recorded on GitHub, which the runner can not
	// reach here; an ordinary question stands in for the revised plan.
	waitKind(t, e.wt(1), state.KindNeedsInput)
	if !strings.Contains(e.callLog(), RevisePrefix+"also touch repo b") {
		t.Errorf("claude args lack the prefix and the words:\n%s", e.callLog())
	}
}

func TestApproveOverTheLimitIsQueued(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(1)
	e.begin(q, 2, "busy", false) // takes the only slot; its claude waits on the gate
	e.waitCalls(1)
	e.stopWith(1, result.Question{Text: "plan", Plan: true})
	queued, err := q.Approve(1, planOpts())
	if err != nil || !queued {
		t.Fatalf("Approve = %v, %v; want queued", queued, err)
	}
	if e.kind(1) != state.KindQueued {
		t.Errorf("kind = %v", e.kind(1))
	}
	e.finish(2)
	release(t, filepath.Join(e.dir, "gate-"+filepath.Base(e.wt(1))))
	if _, err := q.Fill(); err != nil {
		t.Fatal(err)
	}
	waitKind(t, e.wt(1), state.KindEnded)
	if !strings.Contains(e.callLog(), "arg "+ApprovalPrompt+"\n") {
		t.Errorf("the queued approval lost its prompt:\n%s", e.callLog())
	}
}

func TestRejectEndsWithoutClaudeAndTwiceIsTheSame(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(2)
	e.stopWith(1, result.Question{Text: "plan", Plan: true})
	for range 2 {
		if err := q.Reject(1); err != nil {
			t.Fatal(err)
		}
		s, _ := Read(e.wt(1))
		if o, ok := state.OutcomeOf(s); !ok || o != state.Rejected {
			t.Fatalf("state = %v", s)
		}
		rec, _, _ := session.Load(e.wt(1))
		if rec.State() != session.Rejected || rec.SessionID() != "sess-1" {
			t.Errorf("record = %+v", rec)
		}
	}
	// Start returns only once the runner has replaced the record with its own,
	// so a Reject that started anything would not have left the Rejected record
	// above; and a started runner leaves the output file, a started claude the
	// calls file, at once. None of them exists, however late a start could be.
	for _, p := range []string{session.OutputPath(e.wt(1)), filepath.Join(e.dir, "calls")} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s exists after Reject (err = %v): claude was started", p, err)
		}
	}
	if c := e.calls(); len(c) != 0 {
		t.Errorf("claude was run: %v", c)
	}
}

func TestPlanOperationsRefuseAnythingButAPlan(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(2)
	wt := e.wt(1)
	if err := os.MkdirAll(session.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	out := session.OutputPath(wt)
	records := map[string]session.Record{
		"running":  mk(t)(session.NewRunning(os.Getpid(), "sess-1", out)),
		"queued":   mk(t)(session.NewQueued("", out, session.QueuedRun{At: time.Now(), Prompt: "go"})),
		"question": mk(t)(session.NewWritten("sess-1", out, result.Question{Text: "which?"})),
		"done":     mk(t)(session.NewWritten("sess-1", out, result.Done{Outcome: result.PRsOpened})),
		"failed":   mk(t)(session.NewFailed("sess-1", out, "boom")),
	}
	for name, rec := range records {
		if err := session.Save(wt, rec); err != nil {
			t.Fatal(err)
		}
		if _, err := q.Approve(1, planOpts()); !errors.Is(err, ErrNotAPlan) {
			t.Errorf("%s: Approve err = %v", name, err)
		}
		if _, err := q.Revise(1, planOpts(), "change it"); !errors.Is(err, ErrNotAPlan) {
			t.Errorf("%s: Revise err = %v", name, err)
		}
		if err := q.Reject(1); !errors.Is(err, ErrNotAPlan) {
			t.Errorf("%s: Reject err = %v", name, err)
		}
		if got, _, _ := session.Load(wt); got.State() != rec.State() {
			t.Errorf("%s: the record changed to %v", name, got.State())
		}
	}
	// No record at all.
	if err := q.Reject(9); !errors.Is(err, ErrNotAPlan) {
		t.Errorf("no record: Reject err = %v", err)
	}
	if c := e.calls(); len(c) != 0 {
		t.Errorf("claude was run: %v", c)
	}
}

func TestApproveAfterAnotherProcessRejectedDoesNotResume(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(2)
	e.stopWith(1, result.Question{Text: "plan", Plan: true})
	wt := e.wt(1)

	// Another mudi process holds the worktree's lock and rejects the plan
	// while this one is deciding to approve it.
	locked, release := make(chan struct{}), make(chan struct{})
	go func() {
		_ = WithLock(wt, func() error {
			close(locked)
			<-release
			rej, err := session.NewRejected("sess-1", session.OutputPath(wt))
			if err != nil {
				return err
			}
			return session.Save(wt, rej)
		})
	}()
	<-locked
	errc := make(chan error, 1)
	go func() { _, err := q.Approve(1, planOpts()); errc <- err }()
	select {
	case err := <-errc:
		t.Fatalf("Approve did not wait for the lock: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := <-errc; !errors.Is(err, ErrNotAPlan) {
		t.Fatalf("Approve err = %v, want ErrNotAPlan", err)
	}
	if rec, _, _ := session.Load(wt); rec.State() != session.Rejected {
		t.Errorf("record = %v, want it to stay rejected", rec.State())
	}
	if c := e.calls(); len(c) != 0 {
		t.Errorf("claude was run: %v", c)
	}
}

func TestNothingStartsOverARejectedPlan(t *testing.T) {
	e := newQueueEnv(t, done)
	q := e.queue(2)
	e.stopWith(1, result.Question{Text: "plan", Plan: true})
	if err := q.Reject(1); err != nil {
		t.Fatal(err)
	}
	for name, o := range map[string]Options{
		"fresh":  {Options: runner.Options{Prompt: "go", SystemPrompt: "sp"}},
		"answer": {Options: runner.Options{Prompt: "yes", SystemPrompt: "sp", Mode: session.ModeAnswer}},
	} {
		if _, err := q.Begin(1, o); !errors.Is(err, ErrRejected) {
			t.Errorf("%s: Begin err = %v, want ErrRejected", name, err)
		}
		if _, err := q.Retry(1, o); !errors.Is(err, ErrRejected) {
			t.Errorf("%s: Retry err = %v, want ErrRejected", name, err)
		}
	}
	if rec, _, _ := session.Load(e.wt(1)); rec.State() != session.Rejected {
		t.Errorf("record = %v", rec.State())
	}
}
