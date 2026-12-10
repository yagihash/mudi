package runner

import (
	"context"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
)

func answerTexts(t *testing.T, wt string) []string {
	t.Helper()
	as, err := session.LoadAnswers(wt)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range as {
		out = append(out, a.Text)
	}
	return out
}

func TestAnInstructionIsNotRecordedAsAnAnswer(t *testing.T) {
	wt := worktree(t)
	fakeClaude(t, []string{initLine, resultQuestion}, 0)
	if _, err := Run(context.Background(), Options{Worktree: wt, Prompt: "the instruction", SystemPrompt: "s"}); err != nil {
		t.Fatal(err)
	}
	// A retry that resumes with the instruction (the first run printed its
	// session id and then died) is not an answer either.
	fakeClaude(t, []string{initLine, resultQuestion}, 0)
	if _, err := Run(context.Background(), Options{Worktree: wt, Prompt: "the instruction", SystemPrompt: "s", Mode: session.ModeResume}); err != nil {
		t.Fatal(err)
	}
	if got := answerTexts(t, wt); len(got) != 0 {
		t.Errorf("answers = %q, want none", got)
	}
}

// Two answers with the same words, one after the other: the second run dies
// before it records its answer. Running it again records the answer once; it
// must not be taken for the retry of the first.
func TestSameAnswerTwiceInARowIsTwoAnswers(t *testing.T) {
	wt := worktree(t)
	o := Options{Worktree: wt, Prompt: "yes", SystemPrompt: "s", Mode: session.ModeAnswer}
	out := session.OutputPath(wt)
	if err := session.AppendAnswer(wt, session.Answer{Seq: 1, At: time.Now(), Text: "yes"}); err != nil {
		t.Fatal(err)
	}
	// The second answer's run died before it wrote its answer.
	dead := mk(t)(session.NewRunning(deadPid(t), "sess-1", out))
	if err := session.Save(wt, mk(t)(session.NewRunningForAnswer(dead.PID(), dead.SessionID(), dead.OutputFile(), mustAnswer(t, 2, "x")))); err != nil {
		t.Fatal(err)
	}
	fakeClaude(t, []string{initLine, resultQuestion}, 0)
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if got := answerTexts(t, wt); strings.Join(got, ",") != "yes,yes" {
		t.Errorf("answers = %q, want two", got)
	}
}

// A run that failed after it recorded its answer is run again for the same
// answer: one line, however many times it is tried.
func TestRetriedAnswerIsRecordedOnce(t *testing.T) {
	wt := worktree(t)
	o := Options{Worktree: wt, Prompt: "yes", SystemPrompt: "s", Mode: session.ModeAnswer}
	if err := session.AppendAnswer(wt, session.Answer{Seq: 1, At: time.Now(), Text: "yes"}); err != nil {
		t.Fatal(err)
	}
	if err := session.AppendAnswer(wt, session.Answer{Seq: 2, At: time.Now(), Text: "yes"}); err != nil {
		t.Fatal(err)
	}
	failed := mk(t)(session.NewFailed("sess-1", session.OutputPath(wt), "boom"))
	if err := session.Save(wt, mk(t)(session.NewFailedForAnswer(failed.SessionID(), failed.OutputFile(), failed.Error(), mustAnswer(t, 2, "x")))); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		fakeClaude(t, []string{initLine}, 1) // fails again
		if rec, err := Run(context.Background(), o); err != nil || rec.State() != session.Failed || rec.Answer().Seq() != 2 {
			t.Fatalf("%+v, %v", rec, err)
		}
	}
	if got := answerTexts(t, wt); strings.Join(got, ",") != "yes,yes" {
		t.Errorf("answers = %q, want two", got)
	}
}

// failingTransport fails the nth POST that creates an issue.
type failingTransport struct {
	next http.RoundTripper
	mu   sync.Mutex
	n    int
	nth  int
}

func (f *failingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/issues") {
		f.mu.Lock()
		f.n++
		fail := f.n == f.nth
		f.mu.Unlock()
		if fail {
			return &http.Response{StatusCode: 500, Status: "500", Body: http.NoBody, Header: http.Header{}, Request: r}, nil
		}
	}
	return f.next.RoundTrip(r)
}

// The creation of the second sub-issue of a round fails. The record keeps the
// round's sub_issues, and running again goes on from there: the first is found,
// the rest created, and claude is resumed once.
func TestSubIssueFailureMidRoundIsContinuedFromTheRecord(t *testing.T) {
	wt := worktree(t)
	dir := fakeClaudeSeq(t,
		initLine+"\n"+subsLine("sess-1", "first", "second", "third"),
		doneLine("", "all done"))
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	gh, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: &failingTransport{next: fake.Transport(), nth: 2}})
	if err != nil {
		t.Fatal(err)
	}
	o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: gh}

	rec, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Finished || rec.Error() == "" || rec.PID() != 0 {
		t.Fatalf("record = %+v, want finished with an error", rec)
	}
	if n := len(fake.Created()); n != 1 {
		t.Fatalf("%d issues created before the failure, want 1", n)
	}
	loaded, _, err := session.Load(wt)
	if err != nil {
		t.Fatal(err)
	}
	if sub, ok := loaded.Result().(result.SubIssues); !ok || len(sub.Issues) != 3 || loaded.State() != session.Finished {
		t.Fatalf("the record does not hold the round's sub_issues: %+v", loaded)
	}
	if claudeCalls(dir) != 1 {
		t.Fatalf("claude ran %d times", claudeCalls(dir))
	}

	o.Mode = session.ModeResume
	rec, err = Run(context.Background(), o)
	if err != nil || rec.State() != session.Written {
		t.Fatalf("retry: %+v, %v", rec, err)
	}
	created := fake.Created()
	if len(created) != 3 || created[0].Title != "first" || created[1].Title != "second" || created[2].Title != "third" {
		t.Fatalf("created = %+v, want each once, in order", created)
	}
	for _, c := range created {
		if fake.Parent(c.Number) != 7 {
			t.Errorf("issue #%d is not linked to #7", c.Number)
		}
	}
	if claudeCalls(dir) != 2 {
		t.Errorf("claude ran %d times, want 2 (the resume only)", claudeCalls(dir))
	}
}

// deadPid is the pid of a process that has ended.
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

func mustAnswer(t *testing.T, seq int, text string) session.AnswerRun {
	t.Helper()
	a, err := session.NewAnswerRun(seq, text)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
