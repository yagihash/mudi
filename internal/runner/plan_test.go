package runner

import (
	"context"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
)

const planLine = `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"question","question":"Plan: change a and b","plan":true}}`

func planEnv(t *testing.T) (wt string, fake *githubtest.Server, o Options) {
	t.Helper()
	wt = worktree(t)
	fake = githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	return wt, fake, Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)}
}

func TestPlanWritesNothingToGitHub(t *testing.T) {
	_, fake, o := planEnv(t)
	fakeClaude(t, []string{initLine, planLine}, 0)
	rec, err := Run(context.Background(), o)
	if err != nil || rec.State() != session.Written {
		t.Fatal(rec, err)
	}
	if c := fake.Comments(7); len(c) != 0 {
		t.Fatalf("comments = %q, want none", c)
	}
	if q, _ := rec.Result().(result.Question); !q.Plan {
		t.Errorf("recorded result %#v lost its plan flag", rec.Result())
	}
}

func TestAnswerToAPlanWritesOnlyTheDoneComment(t *testing.T) {
	_, fake, o := planEnv(t)
	fakeClaudeSeq(t, initLine+"\n"+planLine, resultDone)
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if c := fake.Comments(7); len(c) != 0 {
		t.Fatalf("comments = %q after the plan, want none", c)
	}
	o.Mode, o.Prompt = session.ModeResume, "B"
	if rec, err := Run(context.Background(), o); err != nil || rec.State() != session.Written {
		t.Fatal(rec, err)
	}
	// The answer "B" stays in mudi.
	c := fake.Comments(7)
	if len(c) != 1 || !strings.HasPrefix(c[0], "ok") {
		t.Errorf("comments = %q, want the done comment only", c)
	}
}
