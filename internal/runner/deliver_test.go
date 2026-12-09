package runner

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
)

func doneLine(labels, comment string) string {
	return `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"done","outcome":"prs_opened","labels":[` + labels + `],"comment":"` + comment + `"}}`
}

// fakeClaudeSeq installs a `claude` whose nth call prints the nth of results
// and records its arguments in args-n.txt in the returned directory.
func fakeClaudeSeq(t *testing.T, results ...string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	var sb strings.Builder
	sb.WriteString("#!/bin/sh\ncd '" + dir + "'\nn=$(cat count 2>/dev/null || echo 0)\nn=$((n+1))\necho $n > count\nprintf '%s\\n' \"$@\" > args-$n.txt\ncase $n in\n")
	for i, r := range results {
		sb.WriteString(strconv.Itoa(i+1) + ") printf '%s\\n' '" + r + "';;\n")
	}
	sb.WriteString("esac\n")
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(sb.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func claudeCalls(dir string) int {
	b, err := os.ReadFile(filepath.Join(dir, "count"))
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

func TestDoneWritesLabelsAndCommentOnce(t *testing.T) {
	wt := worktree(t)
	fakeClaude(t, []string{initLine, doneLine(`"mudi-done","docs"`, "finished it")}, 0)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)}

	rec, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State != session.Written || rec.Error != "" {
		t.Fatalf("record = %+v, want written", rec)
	}
	if got := strings.Join(fake.Labels(7), ","); got != "docs,mudi-done" {
		t.Errorf("labels = %q", got)
	}
	if c := fake.Comments(7); len(c) != 1 || !strings.HasPrefix(c[0], "finished it\n") {
		t.Errorf("comments = %q", c)
	}
	loaded, _, _ := session.Load(wt)
	if loaded.State != session.Written {
		t.Errorf("recorded %+v", loaded)
	}
}

func TestDoneWithoutLabelsOrCommentWritesNothing(t *testing.T) {
	wt := worktree(t)
	fakeClaude(t, []string{initLine, doneLine("", "")}, 0)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)})
	if err != nil || rec.State != session.Written {
		t.Fatal(rec, err)
	}
	if len(fake.Labels(7)) != 0 || len(fake.Comments(7)) != 0 {
		t.Errorf("wrote labels %q comments %q", fake.Labels(7), fake.Comments(7))
	}
}

func TestQuestionWritesNothingToGitHub(t *testing.T) {
	wt := worktree(t)
	fakeClaude(t, []string{initLine, resultQuestion}, 0)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	// Any request at all would be an injected failure.
	fake.FailNext("POST", "/issues/7/labels", 500)
	fake.FailNext("POST", "/issues/7/comments", 500)
	rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)})
	if err != nil || rec.State != session.Written {
		t.Fatal(rec, err)
	}
	if len(fake.Labels(7)) != 0 || len(fake.Comments(7)) != 0 {
		t.Errorf("wrote labels %q comments %q", fake.Labels(7), fake.Comments(7))
	}
}

func TestFailedWriteIsKeptAndRetriedWithoutClaude(t *testing.T) {
	wt := worktree(t)
	dir := fakeClaudeSeq(t, initLine+"\n"+doneLine(`"mudi-done"`, "finished it"))
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)}

	// The labels go in; the comment fails.
	fake.FailNext("POST", "/issues/7/comments", 500)
	rec, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State != session.Finished || rec.PID != 0 || rec.Error == "" || rec.Result == nil {
		t.Fatalf("record = %+v, want finished with no runner and an error", rec)
	}
	if loaded, _, _ := session.Load(wt); loaded.Error != rec.Error || loaded.State != session.Finished {
		t.Errorf("recorded %+v", loaded)
	}
	if rec.Busy() {
		t.Error("a failed write reads as busy")
	}
	if claudeCalls(dir) != 1 {
		t.Fatalf("claude ran %d times", claudeCalls(dir))
	}

	// Running again writes what is left and does not run claude (launch.Retry
	// asks to resume, since there is a session id).
	o.Resume = true
	rec, err = Run(context.Background(), o)
	if err != nil || rec.State != session.Written || rec.Error != "" {
		t.Fatalf("%+v, %v", rec, err)
	}
	if claudeCalls(dir) != 1 {
		t.Errorf("claude ran %d times, want 1", claudeCalls(dir))
	}
	if got := fake.Labels(7); len(got) != 1 {
		t.Errorf("labels = %q", got)
	}
	if c := fake.Comments(7); len(c) != 1 {
		t.Errorf("comments = %q, want exactly one", c)
	}
}

func TestSameResultWrittenTwiceIsOneState(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	for range 2 {
		wt := worktree(t)
		fakeClaude(t, []string{initLine, doneLine(`"a"`, "same")}, 0)
		if _, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)}); err != nil {
			t.Fatal(err)
		}
	}
	if c := fake.Comments(7); len(c) != 1 {
		t.Errorf("comments = %q, want one", c)
	}
}

func TestDoneAfterReworkIsAnotherComment(t *testing.T) {
	wt := worktree(t)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)}
	fakeClaude(t, []string{initLine, doneLine("", "first")}, 0)
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	fakeClaude(t, []string{initLine, doneLine("", "second")}, 0)
	o.Resume = true
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if c := fake.Comments(7); len(c) != 2 {
		t.Errorf("comments = %q, want two", c)
	}
}

func TestFinishedRecordOfALiveRunnerBlocksARun(t *testing.T) {
	wt := worktree(t)
	dir := fakeClaudeSeq(t, resultQuestion)
	rec := session.Record{State: session.Finished, PID: os.Getpid(), SessionID: "sess-1", OutputFile: session.OutputPath(wt), Result: result.Question{Text: "q"}}
	if err := session.Save(wt, rec); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p"}); err != ErrAlreadyRunning {
		t.Errorf("err = %v, want ErrAlreadyRunning", err)
	}
	if claudeCalls(dir) != 0 {
		t.Error("claude ran")
	}
}
