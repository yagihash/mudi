package actions

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/tui"
	"github.com/yagihash/mudi/internal/workspace"
)

type statusCall struct {
	n int
	s state.IssueStatus
}

// fakeStatus records the statuses set, and fails with err when it is set.
type fakeStatus struct {
	mu    sync.Mutex
	calls []statusCall
	err   error
}

func (f *fakeStatus) SetIssueStatus(_ context.Context, _ config.Repo, n int, s state.IssueStatus) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, statusCall{n, s})
	return f.err
}

func (f *fakeStatus) got() []statusCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]statusCall(nil), f.calls...)
}

// holdSlot makes issue n count as running, so the limit of one holds.
func holdSlot(t *testing.T, a Actions, n int) {
	t.Helper()
	wt := workspace.WorktreePath(a.Queue.DataDir, a.Queue.Repo, n)
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	rec, err := session.NewRunning(os.Getpid(), "sess-1", session.OutputPath(wt))
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Save(wt, rec); err != nil {
		t.Fatal(err)
	}
}

// A queued session is in progress at once: its runner, which sets the status
// of a session that runs, does not run yet.
func TestQueuedStartSetsInProgress(t *testing.T) {
	e := newEnv(t)
	e.output(question)
	st := &fakeStatus{}
	a := e.actions(1)
	a.Status = st
	holdSlot(t, a, 1)
	q, err := a.Start(context.Background(), 2, "", "the body")
	if err != nil || !q {
		t.Fatalf("Start = %v, %v; want queued", q, err)
	}
	if got := st.got(); len(got) != 1 || got[0] != (statusCall{2, state.StatusInProgress}) {
		t.Errorf("status calls = %v, want #2 In progress", got)
	}
}

// A session that runs gets its status from its runner, not from here.
func TestStartThatRunsSetsNoStatusHere(t *testing.T) {
	e := newEnv(t)
	e.output(question)
	st := &fakeStatus{}
	a := e.actions(3)
	a.Status = st
	if q, err := a.Start(context.Background(), 7, "", "the body"); err != nil || q {
		t.Fatalf("Start = %v, %v", q, err)
	}
	e.waitKind(7, state.KindNeedsInput)
	if got := st.got(); len(got) != 0 {
		t.Errorf("status calls = %v, want none", got)
	}
}

// A status that can not be set is a *tui.StatusError, and the session is
// queued all the same.
func TestQueuedStartWithAFailingStatusIsStillQueued(t *testing.T) {
	e := newEnv(t)
	e.output(question)
	st := &fakeStatus{err: errors.New("boom")}
	a := e.actions(1)
	a.Status = st
	holdSlot(t, a, 1)
	q, err := a.Start(context.Background(), 2, "", "the body")
	var se *tui.StatusError
	if !q || !errors.As(err, &se) {
		t.Fatalf("Start = %v, %v; want queued with a StatusError", q, err)
	}
	if k := e.read(2).Kind(); k != state.KindQueued {
		t.Errorf("issue 2 = %v, want queued", k)
	}
}
