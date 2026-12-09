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

func TestPlanIsCommentedOnceAndAPlainQuestionIsNot(t *testing.T) {
	wt, fake, o := planEnv(t)
	fakeClaude(t, []string{initLine, planLine}, 0)
	rec, err := Run(context.Background(), o)
	if err != nil || rec.State() != session.Written {
		t.Fatal(rec, err)
	}
	if c := fake.Comments(7); len(c) != 1 || !strings.HasPrefix(c[0], "Plan: change a and b") {
		t.Fatalf("comments = %q, want the plan once", c)
	}
	if q, _ := rec.Result().(result.Question); !q.Plan {
		t.Errorf("recorded result %#v lost its plan flag", rec.Result())
	}

	// The same plan again (another worktree, same session) is still one comment.
	wt2 := worktree(t)
	o.Worktree = wt2
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if c := fake.Comments(7); len(c) != 1 {
		t.Errorf("comments = %q, want one", c)
	}
	_ = wt

	// A plain question writes nothing.
	wt3, fake3, o3 := planEnv(t)
	_ = wt3
	fakeClaude(t, []string{initLine, resultQuestion}, 0)
	if _, err := Run(context.Background(), o3); err != nil {
		t.Fatal(err)
	}
	if c := fake3.Comments(7); len(c) != 0 {
		t.Errorf("comments = %q, want none", c)
	}
}

func TestFailedPlanWriteIsRetriedWithoutClaudeOrDoubling(t *testing.T) {
	_, fake, o := planEnv(t)
	dir := fakeClaudeSeq(t, initLine+"\n"+planLine)
	fake.FailNext("POST", "/issues/7/comments", 500)
	rec, err := Run(context.Background(), o)
	if err != nil || rec.State() != session.Finished || rec.Error() == "" {
		t.Fatalf("%+v, %v", rec, err)
	}
	o.Mode = session.ModeResume
	if rec, err = Run(context.Background(), o); err != nil || rec.State() != session.Written {
		t.Fatalf("%+v, %v", rec, err)
	}
	if claudeCalls(dir) != 1 {
		t.Errorf("claude ran %d times", claudeCalls(dir))
	}
	if c := fake.Comments(7); len(c) != 1 {
		t.Errorf("comments = %q", c)
	}
}

func TestAnswerToAPlanWritesNothingToGitHub(t *testing.T) {
	_, fake, o := planEnv(t)
	fakeClaudeSeq(t, initLine+"\n"+planLine, resultDone)
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	o.Mode, o.Prompt = session.ModeResume, "B"
	if rec, err := Run(context.Background(), o); err != nil || rec.State() != session.Written {
		t.Fatal(rec, err)
	}
	// The plan and the done comment; the answer "B" stays in mudi.
	c := fake.Comments(7)
	if len(c) != 2 || !strings.HasPrefix(c[0], "Plan:") || !strings.HasPrefix(c[1], "ok") {
		t.Errorf("comments = %q, want the plan and the done comment only", c)
	}
}
