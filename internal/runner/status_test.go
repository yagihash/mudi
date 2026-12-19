package runner

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
)

// stateOf stands in for launch.FromRecord, which the runner's tests can not
// import, for the records a run ends with.
func stateOf(rec session.Record) (state.Session, error) {
	if rec.State() != session.Written {
		return state.Ended(state.Failed)
	}
	switch r := rec.Result().(type) {
	case result.Question:
		return state.NeedsInput(r.Text)
	case result.Done:
		switch r.Outcome {
		case result.PRsOpened:
			return state.Ended(state.PRsOpened)
		case result.Commented:
			return state.Ended(state.Commented)
		case result.NeedsHuman:
			return state.Ended(state.NeedsHuman)
		}
		return state.Ended(state.Unclear)
	}
	return state.Ended(state.Failed)
}

func outcomeLine(outcome string) string {
	return `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"done","outcome":"` + outcome + `","labels":[],"comment":""}}`
}

func TestStatusFollowsTheRun(t *testing.T) {
	for _, c := range []struct {
		line, want string
		sets       int
	}{
		{outcomeLine("prs_opened"), "In review", 2},
		{outcomeLine("commented"), "In review", 2},
		{outcomeLine("needs_human"), "Backlog", 2},
		{outcomeLine("unclear"), "Backlog", 2},
		// A question leaves it in progress: written once, at the start.
		{resultQuestion, "In progress", 1},
	} {
		wt := worktree(t)
		fakeClaude(t, []string{initLine, c.line}, 0)
		fake := githubtest.New(t, "o/r")
		fake.SetIssues(githubtest.Issue{Number: 7, Status: "Todo"})
		o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake), StateOf: stateOf}
		if rec, err := Run(context.Background(), o); err != nil || rec.State() != session.Written {
			t.Fatal(rec, err)
		}
		if got := fake.Status(7); got != c.want {
			t.Errorf("%s: status = %q, want %q", c.line, got, c.want)
		}
		if got := fake.StatusSets(); len(got) != c.sets || got[0] != 7 {
			t.Errorf("%s: written %v, want %d writes of #7", c.line, got, c.sets)
		}
	}
}

// A failed claude leaves the issue in progress, as set when it started.
func TestStatusOfAFailedRunIsInProgress(t *testing.T) {
	wt := worktree(t)
	fakeClaude(t, []string{initLine}, 1)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake), StateOf: stateOf}
	if rec, _ := Run(context.Background(), o); rec.State() != session.Failed {
		t.Fatalf("record = %+v", rec)
	}
	if got := fake.Status(7); got != "In progress" {
		t.Errorf("status = %q", got)
	}
}

// Sub-issues the session creates get the parent's status, and follow it to
// the end; a closed one is not touched.
func TestSubIssuesFollowTheStatus(t *testing.T) {
	wt := worktree(t)
	fakeClaudeSeq(t, initLine+"\n"+subsLine("sess-1", "first"), doneLine("", "done"))
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7, SubIssues: []githubtest.SubIssue{{Number: 3, State: githubtest.IssueClosed, Status: "Done"}}})
	o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake), StateOf: stateOf}
	if rec, err := Run(context.Background(), o); err != nil || rec.State() != session.Written {
		t.Fatal(rec, err)
	}
	created := fake.Created()
	if len(created) != 1 {
		t.Fatalf("created = %+v", created)
	}
	if got := fake.Status(created[0].Number); got != "In review" {
		t.Errorf("sub-issue status = %q, want In review", got)
	}
	if fake.Status(3) != "Done" || !fake.Closed(3) {
		t.Errorf("the closed sub-issue was changed: %q", fake.Status(3))
	}
	// It got In progress on the resume after it was made, before the end.
	n, sets := created[0].Number, fake.StatusSets()
	count := 0
	for _, s := range sets {
		if s == n {
			count++
		}
	}
	if count != 2 {
		t.Errorf("sub-issue #%d written %d times, want 2 (In progress, In review); all %v", n, count, sets)
	}
}

// A status that can not be set does not stop the run or the other writes; the
// session log says so.
func TestStatusFailureIsANoticeOnly(t *testing.T) {
	wt := worktree(t)
	fakeClaude(t, []string{initLine, doneLine(`"mudi-done"`, "finished")}, 0)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	fake.SetRaw(githubtest.OpIssueStatus, `{"errors":[{"message":"boom"}]}`)
	o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake), StateOf: stateOf}
	rec, err := Run(context.Background(), o)
	if err != nil || rec.State() != session.Written || rec.Error() != "" {
		t.Fatal(rec, err)
	}
	if got := strings.Join(fake.Labels(7), ","); got != "mudi-done" {
		t.Errorf("labels = %q", got)
	}
	if len(fake.Comments(7)) != 1 {
		t.Errorf("comments = %q", fake.Comments(7))
	}
	out, _ := os.ReadFile(session.OutputPath(wt))
	if got := strings.Count(string(out), `"type":"mudi_notice"`); got != 2 {
		t.Errorf("output has %d notices, want 2 (start and end):\n%s", got, out)
	}
	if !strings.Contains(string(out), "could not set the issue status") || !strings.Contains(string(out), "boom") {
		t.Errorf("output lacks the reason:\n%s", out)
	}
	times, err := session.LoadLineTimes(wt)
	if err != nil || len(times) != strings.Count(string(out), "\n") {
		t.Errorf("times %d for %d lines (%v)", len(times), strings.Count(string(out), "\n"), err)
	}
}
