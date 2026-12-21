package launch

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/workspace"
)

// ErrNotStoppable is returned by Stop for an issue whose session neither
// runs nor waits in the queue.
var ErrNotStoppable = errors.New("launch: the session is not running or queued")

// ErrEndedFirst is returned by Stop when the session ended on its own before
// the stop reached it: its end (a result, a failure) is kept.
var ErrEndedFirst = errors.New("launch: the session ended before it could be stopped")

// ErrNotStopped is returned by Continue for an issue whose session the user
// did not stop.
var ErrNotStopped = errors.New("launch: the session is not stopped")

// stopWait bounds how long Stop waits for the runner to stop: a poll of the
// request, SIGTERM, killGrace and SIGKILL of claude's group take a few
// seconds, but a runner may be in a GitHub call (up to the runner's 30 s
// status timeout) before it starts claude and looks at the request. A runner
// that is writing a result to GitHub may take longer, and then its result
// wins. stopTick paces the wait. Variables for tests.
var (
	stopWait = 45 * time.Second
	stopTick = 50 * time.Millisecond
)

// Stop stops the session of issue n. It is the one place that decides how:
//
//   - Queued: the record becomes Stopped at once; the queue no longer starts
//     it. The session id is kept only when the queued run was to continue it.
//   - Running, or Finished while its runner writes the result: the runner is
//     asked to stop (session.RequestStop). It stops claude's process group
//     and records the session as Stopped; Stop waits for that. A session
//     that ends on its own first keeps its end, and Stop returns ErrEndedFirst.
//   - Stopped already: nothing changes.
//   - Anything else (no session, an ended one, a runner that is gone):
//     ErrNotStoppable, and nothing changes.
//
// Nothing is written to GitHub, and the worktree stays.
func (q Queue) Stop(n int) error {
	asked, err := q.locked(n, func(wt string, rec session.Record, ok bool) (bool, error) {
		switch {
		case !ok:
			return false, ErrNotStoppable
		case rec.State() == session.Stopped:
			return false, nil
		case rec.State() == session.Queued:
			run, _ := rec.Queued()
			id := ""
			if run.Mode.Resumes() {
				id = rec.SessionID()
			}
			st, err := session.NewStopped(id, rec.OutputFile())
			if err != nil {
				return false, fmt.Errorf("launch: %w", err)
			}
			return false, session.Save(wt, st)
		case rec.Busy():
			return true, session.RequestStop(wt)
		}
		return false, ErrNotStoppable
	})
	if err != nil || !asked {
		return err
	}
	return waitStopped(workspace.WorktreePath(q.DataDir, q.Repo, n))
}

// waitStopped waits until no runner works on the record of worktree, and
// says whether the session ended as Stopped.
func waitStopped(worktree string) error {
	deadline := time.Now().Add(stopWait)
	tick := time.NewTicker(stopTick)
	defer tick.Stop()
	for {
		rec, ok, err := session.Load(worktree)
		if err != nil {
			return err
		}
		if !ok || !rec.Busy() {
			if ok && rec.State() == session.Stopped {
				return nil
			}
			return ErrEndedFirst
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("launch: the runner did not stop within %s; it is still asked to", stopWait)
		}
		<-tick.C
	}
}

// Continue gives the session of issue n, which the user stopped, its next
// instruction, text. A session with a session id is continued with text after
// session.FollowUpHeading (as an answer, so the Session log shows the words); one without (stopped before claude
// named it, or while it waited in the queue to start) starts over from
// o.Prompt, the first instruction, which the caller made with text in it. It
// waits in the queue like Begin.
func (q Queue) Continue(n int, o Options, text string) (queued bool, err error) {
	if strings.TrimSpace(text) == "" {
		return false, errors.New("launch: say what the session should do next")
	}
	return q.act(n, func(prev session.Record, hasPrev bool) (Options, error) {
		if !hasPrev || prev.State() != session.Stopped {
			return o, ErrNotStopped
		}
		if prev.SessionID() != "" {
			o.Prompt, o.Mode = session.FollowUp(text), session.ModeAnswer
		} else {
			o.Mode = session.ModeFresh
		}
		return o, nil
	})
}
