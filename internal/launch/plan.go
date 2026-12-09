package launch

import (
	"errors"
	"fmt"
	"strings"

	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/workspace"
)

// ApprovalPrompt is what mudi says to a session whose plan the user approved.
// The user does not type it. The system prompt explains it to claude.
const ApprovalPrompt = "The plan is approved. Go ahead with the sub-issue proposal (status: sub_issues)."

// RevisePrefix starts what mudi says to a session whose plan the user wants
// changed; the user's own words follow it. The system prompt explains it.
const RevisePrefix = "The plan is not approved yet; revise it as described below, and return the revised plan in the same form (a question with plan: true).\n\n"

// ErrNotAPlan is returned by Approve, Revise and Reject for an issue whose
// session is not stopped with a plan.
var ErrNotAPlan = errors.New("launch: the session is not stopped with a plan")

// stoppedWithPlan reports whether rec is a session waiting on its plan. It is
// the one place that decides it for the three plan operations.
func stoppedWithPlan(rec session.Record, ok bool) bool {
	if !ok || rec.State() != session.Written {
		return false
	}
	q, isQ := rec.Result().(result.Question)
	return isQ && q.Plan
}

// Approve resumes the session of issue n, stopped with a plan, with
// ApprovalPrompt as the user's answer. o supplies the system prompt and model;
// the queue's limit and order apply as for any answer.
func (q Queue) Approve(n int, o Options) (queued bool, err error) {
	return q.resumePlan(n, o, ApprovalPrompt)
}

// Revise resumes the session of issue n, stopped with a plan, asking for the
// plan to be changed as text says.
func (q Queue) Revise(n int, o Options, text string) (queued bool, err error) {
	if strings.TrimSpace(text) == "" {
		return false, errors.New("launch: say what to change in the plan")
	}
	return q.resumePlan(n, o, RevisePrefix+text)
}

func (q Queue) resumePlan(n int, o Options, prompt string) (bool, error) {
	mu.Lock()
	defer mu.Unlock()
	wt := workspace.WorktreePath(q.DataDir, q.Repo, n)
	rec, ok, err := session.Load(wt)
	if err != nil {
		return false, err
	}
	if !stoppedWithPlan(rec, ok) {
		return false, ErrNotAPlan
	}
	o.Prompt, o.Resume, o.Answer = prompt, true, true
	return q.begin(n, o)
}

// Reject ends the plan of issue n: claude is not run, nothing is written to
// GitHub, and the record becomes Rejected. Rejecting a rejected plan again
// changes nothing.
func (q Queue) Reject(n int) error {
	mu.Lock()
	defer mu.Unlock()
	wt := workspace.WorktreePath(q.DataDir, q.Repo, n)
	rec, ok, err := session.Load(wt)
	if err != nil {
		return err
	}
	if ok && rec.State() == session.Rejected {
		return nil
	}
	if !stoppedWithPlan(rec, ok) {
		return ErrNotAPlan
	}
	unlock, err := lock(wt)
	if err != nil {
		return err
	}
	defer unlock()
	// Look again under the lock: a start may have run since.
	rec, ok, err = session.Load(wt)
	if err != nil {
		return err
	}
	if ok && rec.State() == session.Rejected {
		return nil
	}
	if !stoppedWithPlan(rec, ok) {
		return ErrNotAPlan
	}
	rej, err := session.NewRejected(rec.SessionID(), rec.OutputFile())
	if err != nil {
		return fmt.Errorf("launch: %w", err)
	}
	return session.Save(wt, rej)
}
