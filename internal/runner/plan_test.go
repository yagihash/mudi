package runner

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	if err != nil || rec.State != session.Written {
		t.Fatal(rec, err)
	}
	if c := fake.Comments(7); len(c) != 1 || !strings.HasPrefix(c[0], "Plan: change a and b") {
		t.Fatalf("comments = %q, want the plan once", c)
	}
	if q, _ := rec.Result.(result.Question); !q.Plan {
		t.Errorf("recorded result %#v lost its plan flag", rec.Result)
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
	if err != nil || rec.State != session.Finished || rec.Error == "" {
		t.Fatalf("%+v, %v", rec, err)
	}
	o.Resume = true
	if rec, err = Run(context.Background(), o); err != nil || rec.State != session.Written {
		t.Fatalf("%+v, %v", rec, err)
	}
	if claudeCalls(dir) != 1 {
		t.Errorf("claude ran %d times", claudeCalls(dir))
	}
	if c := fake.Comments(7); len(c) != 1 {
		t.Errorf("comments = %q", c)
	}
}

func answerPlan(t *testing.T, wt string, o Options, answer string) {
	t.Helper()
	o.Resume, o.Prompt = true, answer
	rec, err := Run(context.Background(), o)
	if err != nil || rec.State != session.Written {
		t.Fatalf("%+v, %v", rec, err)
	}
}

func TestAnswerToAPlanIsCommentedOnceAndClaudeIsResumed(t *testing.T) {
	wt, fake, o := planEnv(t)
	dir := fakeClaudeSeq(t, initLine+"\n"+planLine, resultDone)
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	answerPlan(t, wt, o, "go with option B")

	args := readArgs(t, filepath.Join(dir, "args-2.txt"))
	if i := indexOf(args, "--resume"); i < 0 || args[i+1] != "sess-1" || args[len(args)-1] != "go with option B" {
		t.Fatalf("args = %q, want --resume sess-1 and the answer", args)
	}
	c := fake.Comments(7)
	if len(c) != 3 || !strings.HasPrefix(c[0], "Plan:") || !strings.HasPrefix(c[1], "go with option B") || !strings.HasPrefix(c[2], "ok") {
		t.Fatalf("comments = %q, want plan, answer, done", c)
	}
}

func TestAnswerToAPlanTwiceIsOneComment(t *testing.T) {
	wt, fake, o := planEnv(t)
	fakeClaudeSeq(t, initLine+"\n"+planLine, resultDone, resultDone)
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	// The answer is written, but the session fails: the record is the failed
	// one, and answering again must not write it again. Simulate the second
	// attempt from the same plan record.
	saved, _, _ := session.Load(wt)
	answerPlan(t, wt, o, "B")
	if err := session.Save(wt, saved); err != nil {
		t.Fatal(err)
	}
	answerPlan(t, wt, o, "B")
	n := 0
	for _, c := range fake.Comments(7) {
		if strings.HasPrefix(c, "B\n") || c == "B" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("answer comments = %d, want 1 (%q)", n, fake.Comments(7))
	}
}

func TestAnswerToAPlainQuestionIsNotCommented(t *testing.T) {
	wt, fake, o := planEnv(t)
	fakeClaudeSeq(t, initLine+"\n"+resultQuestion, resultDone)
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	answerPlan(t, wt, o, "B")
	if c := fake.Comments(7); len(c) != 1 || !strings.HasPrefix(c[0], "ok") {
		t.Errorf("comments = %q, want only the done comment", c)
	}
}

func TestAnswerThroughTheQueueIsCommentedOnce(t *testing.T) {
	wt, fake, o := planEnv(t)
	fakeClaudeSeq(t, resultDone)
	// What launch.Queue leaves for a plan answer that waited for a slot.
	rec := session.Record{
		State: session.Queued, SessionID: "sess-1", OutputFile: session.OutputPath(wt),
		Queued: &session.QueuedRun{At: time.Now(), Prompt: "B", SystemPrompt: "s", Resume: true, AnswersPlan: "Plan: change a and b"},
	}
	if err := session.Save(wt, rec); err != nil {
		t.Fatal(err)
	}
	o.Resume, o.Prompt = true, "B"
	for range 2 {
		if _, err := Run(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		if err := session.Save(wt, rec); err != nil { // back to the queued record: do it again
			t.Fatal(err)
		}
	}
	n := 0
	for _, c := range fake.Comments(7) {
		if strings.HasPrefix(c, "B") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("answer comments = %d, want 1 (%q)", n, fake.Comments(7))
	}
}

func TestFailedAnswerWriteStartsNoClaude(t *testing.T) {
	wt, fake, o := planEnv(t)
	dir := fakeClaudeSeq(t, initLine+"\n"+planLine, resultDone)
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	fake.FailNext("POST", "/issues/7/comments", 500)
	o.Resume, o.Prompt = true, "B"
	if _, err := Run(context.Background(), o); err == nil {
		t.Fatal("want an error")
	}
	if claudeCalls(dir) != 1 {
		t.Errorf("claude ran %d times", claudeCalls(dir))
	}
	if loaded, _, _ := session.Load(wt); loaded.State != session.Written {
		t.Errorf("record = %+v, want the plan kept", loaded)
	}
	answerPlan(t, wt, o, "B")
	if claudeCalls(dir) != 2 {
		t.Errorf("claude ran %d times", claudeCalls(dir))
	}
}
