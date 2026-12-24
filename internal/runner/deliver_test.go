package runner

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/config"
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
	sb.WriteString("#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\ncd '" + dir + "'\nn=$(cat count 2>/dev/null || echo 0)\nn=$((n+1))\necho $n > count\nprintf '%s\\n' \"$@\" > args-$n.txt\ncase $n in\n")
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
	if rec.State() != session.Written || rec.Error() != "" {
		t.Fatalf("record = %+v, want written", rec)
	}
	if got := strings.Join(fake.Labels(7), ","); got != "docs,mudi-done" {
		t.Errorf("labels = %q", got)
	}
	if c := fake.Comments(7); len(c) != 1 || !strings.HasPrefix(c[0], "finished it\n") {
		t.Errorf("comments = %q", c)
	}
	loaded, _, _ := session.Load(wt)
	if loaded.State() != session.Written {
		t.Errorf("recorded %+v", loaded)
	}
}

func TestDoneWithoutLabelsOrCommentWritesNothing(t *testing.T) {
	wt := worktree(t)
	fakeClaude(t, []string{initLine, doneLine("", "")}, 0)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)})
	if err != nil || rec.State() != session.Written {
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
	if err != nil || rec.State() != session.Written {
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
	if rec.State() != session.Finished || rec.PID() != 0 || rec.Error() == "" || rec.Result() == nil {
		t.Fatalf("record = %+v, want finished with no runner and an error", rec)
	}
	if loaded, _, _ := session.Load(wt); loaded.Error() != rec.Error() || loaded.State() != session.Finished {
		t.Errorf("recorded %+v", loaded)
	}
	if rec.Busy() {
		t.Error("a failed write reads as busy")
	}
	if claudeCalls(dir) != 1 {
		t.Fatalf("claude ran %d times", claudeCalls(dir))
	}

	// Running again writes what is left and does not run claude (Queue.Retry
	// asks to resume, since there is a session id).
	o.Mode = session.ModeResume
	rec, err = Run(context.Background(), o)
	if err != nil || rec.State() != session.Written || rec.Error() != "" {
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
	o.Mode = session.ModeResume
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
	rec := mk(t)(session.NewFinished(os.Getpid(), "sess-1", session.OutputPath(wt), result.Question{Text: "q"}))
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

func subsLine(session string, titles ...string) string {
	var items []string
	for _, t := range titles {
		items = append(items, `{"title":"`+t+`","body":"body of `+t+`"}`)
	}
	return `{"type":"result","subtype":"success","is_error":false,"session_id":"` + session + `","structured_output":{"status":"sub_issues","sub_issues":[` + strings.Join(items, ",") + `]}}`
}

func TestSubIssuesAreCreatedThenTheSessionIsResumed(t *testing.T) {
	wt := worktree(t)
	dir := fakeClaudeSeq(t,
		initLine+"\n"+subsLine("sess-1", "first", "second"),
		doneLine(`"mudi-done"`, "all done"))
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)}

	rec, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Written || rec.Error() != "" {
		t.Fatalf("record = %+v", rec)
	}
	created := fake.Created()
	if len(created) != 2 || created[0].Title != "first" || created[1].Title != "second" {
		t.Fatalf("created = %+v", created)
	}
	for _, c := range created {
		if fake.Parent(c.Number) != 7 {
			t.Errorf("issue #%d is a sub-issue of #%d, want #7", c.Number, fake.Parent(c.Number))
		}
	}
	args := readArgs(t, filepath.Join(dir, "args-2.txt"))
	if i := indexOf(args, "--resume"); i < 0 || args[i+1] != "sess-1" {
		t.Fatalf("second call args = %q, want --resume sess-1", args)
	}
	prompt := strings.Join(args[indexOf(args, "--resume")+2:], "\n")
	for _, c := range created {
		if !strings.Contains(prompt, "/issues/"+strconv.Itoa(c.Number)) {
			t.Errorf("prompt %q lacks the url of #%d", prompt, c.Number)
		}
	}
	if got := strings.Join(fake.Labels(7), ","); got != "mudi-done" {
		t.Errorf("labels = %q", got)
	}
	if c := fake.Comments(7); len(c) != 1 {
		t.Errorf("comments = %q", c)
	}
	out, _ := os.ReadFile(session.OutputPath(wt))
	if got := strings.Count(string(out), `"type":"result"`); got != 2 {
		t.Errorf("output has %d result lines, want 2", got)
	}
}

func TestSubIssuesGetTheConfiguredLabelsAndAssignees(t *testing.T) {
	wt := worktree(t)
	fakeClaudeSeq(t,
		initLine+"\n"+subsLine("sess-1", "first", "second"),
		doneLine(`"mudi-done"`, "all done"))
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake),
		SubIssue: config.IssueFields{Labels: []string{"from-mudi"}, Assignees: []string{config.Me}}}
	if _, err := Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	created := fake.Created()
	if len(created) != 2 {
		t.Fatalf("created = %+v", created)
	}
	for _, c := range created {
		labels, assignees := fake.CreatedWith(c.Number)
		if strings.Join(labels, ",") != "from-mudi" || strings.Join(assignees, ",") != githubtest.Login {
			t.Errorf("issue #%d: labels = %q, assignees = %q", c.Number, labels, assignees)
		}
	}
}

func TestSubIssueFailureIsRetriedWithoutDoublingAnything(t *testing.T) {
	wt := worktree(t)
	dir := fakeClaudeSeq(t,
		initLine+"\n"+subsLine("sess-1", "first", "second"),
		doneLine("", "all done"))
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)}

	// Linking the first sub-issue fails after it was created.
	fake.FailNext("POST", "/issues/7/sub_issues", 500)
	rec, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Finished || rec.Error() == "" || rec.PID() != 0 {
		t.Fatalf("record = %+v, want finished with an error", rec)
	}
	if claudeCalls(dir) != 1 {
		t.Fatalf("claude ran %d times", claudeCalls(dir))
	}

	o.Mode = session.ModeResume
	rec, err = Run(context.Background(), o)
	if err != nil || rec.State() != session.Written {
		t.Fatalf("retry: %+v, %v", rec, err)
	}
	if claudeCalls(dir) != 2 {
		t.Errorf("claude ran %d times, want 2 (the resume only)", claudeCalls(dir))
	}
	created := fake.Created()
	if len(created) != 2 {
		t.Fatalf("%d issues created, want 2", len(created))
	}
	for _, c := range created {
		if fake.Parent(c.Number) != 7 {
			t.Errorf("issue #%d is not linked to #7", c.Number)
		}
	}
	if c := fake.Comments(7); len(c) != 1 {
		t.Errorf("comments = %q", c)
	}
}

func TestSubIssuesProposedForeverStops(t *testing.T) {
	wt := worktree(t)
	var seq []string
	for range maxSubIssueRounds + 2 {
		seq = append(seq, subsLine("sess-1", "again"))
	}
	dir := fakeClaudeSeq(t, seq...)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)})
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Finished || rec.Error() == "" {
		t.Errorf("record = %+v, want a stopped, unwritten result", rec)
	}
	if got := claudeCalls(dir); got != maxSubIssueRounds+1 {
		t.Errorf("claude ran %d times, want %d", got, maxSubIssueRounds+1)
	}
	// The same proposal each time is one sub-issue.
	if n := len(fake.Created()); n != 1 {
		t.Errorf("%d issues created, want 1", n)
	}
}

func TestClaudeFailingAfterSubIssuesIsAFailedRecord(t *testing.T) {
	wt := worktree(t)
	fakeClaudeSeq(t, initLine+"\n"+subsLine("sess-1", "first"), initLine) // second call: no result
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)})
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Failed || rec.SessionID() != "sess-1" {
		t.Errorf("record = %+v, want failed with the session id kept", rec)
	}
}

// mk turns a constructor's result into a Record, failing the test on an error:
// mk(t)(session.NewRunning(...)).
func mk(t *testing.T) func(session.Record, error) session.Record {
	t.Helper()
	return func(r session.Record, err error) session.Record {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
}

// Sub-issues are not only proposed at the start: a session resumed later (a
// follow-up after its pull requests were opened, or "go on to the next step")
// may propose more. They are created as new sub-issues of the same issue,
// next to the ones made before, and the same session goes on with their URLs.
func TestSubIssuesProposedAfterAResumeAreAddedAndTheSessionGoesOn(t *testing.T) {
	wt := worktree(t)
	dir := fakeClaudeSeq(t,
		initLine+"\n"+subsLine("sess-1", "first"),
		doneLine("", ""),
		subsLine("sess-1", "second"),
		doneLine("", ""))
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)}
	if rec, err := Run(context.Background(), o); err != nil || rec.State() != session.Written {
		t.Fatalf("first run: %+v, %v", rec, err)
	}

	o.Prompt, o.Mode = session.FollowUp("sub-issue を切って PR を足して"), session.ModeAnswer
	rec, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Written || rec.Error() != "" || rec.SessionID() != "sess-1" {
		t.Fatalf("record = %+v, want written in sess-1", rec)
	}
	if got := claudeCalls(dir); got != 4 {
		t.Fatalf("claude ran %d times, want 4", got)
	}
	created := fake.Created()
	if len(created) != 2 || created[0].Title != "first" || created[1].Title != "second" {
		t.Fatalf("created = %+v", created)
	}
	for _, c := range created {
		if fake.Parent(c.Number) != 7 {
			t.Errorf("issue #%d is a sub-issue of #%d, want #7", c.Number, fake.Parent(c.Number))
		}
	}
	args := readArgs(t, filepath.Join(dir, "args-4.txt"))
	i := indexOf(args, "--resume")
	if i < 0 || args[i+1] != "sess-1" {
		t.Fatalf("fourth call args = %q, want --resume sess-1", args)
	}
	prompt := strings.Join(args[i+2:], "\n")
	if !strings.Contains(prompt, "/issues/"+strconv.Itoa(created[1].Number)) {
		t.Errorf("prompt %q lacks the url of the new sub-issue #%d", prompt, created[1].Number)
	}
	if strings.Contains(prompt, "/issues/"+strconv.Itoa(created[0].Number)+"\n") {
		t.Errorf("prompt %q names the earlier sub-issue #%d as created again", prompt, created[0].Number)
	}
}

// A follow-up that proposes a sub-issue with the same text as one made in an
// earlier run of the session (redoing a pull request that was closed) gets a
// new sub-issue, not the old one. A retry of that run, whose linking failed,
// still finds the one it made.
func TestSameSubIssueTextInALaterFollowUpIsANewSubIssue(t *testing.T) {
	wt := worktree(t)
	dir := fakeClaudeSeq(t,
		initLine+"\n"+subsLine("sess-1", "redo"),
		doneLine("", ""),
		subsLine("sess-1", "redo"),
		doneLine("", ""))
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)}
	if rec, err := Run(context.Background(), o); err != nil || rec.State() != session.Written {
		t.Fatalf("first run: %+v, %v", rec, err)
	}

	o.Prompt, o.Mode = session.FollowUp("閉じた PR を作り直して"), session.ModeAnswer
	fake.FailNext("POST", "/issues/7/sub_issues", 500)
	rec, err := Run(context.Background(), o)
	if err != nil || rec.State() != session.Finished || rec.Error() == "" {
		t.Fatalf("follow-up: %+v, %v, want finished with an error", rec, err)
	}
	o.Mode = session.ModeResume
	if rec, err = Run(context.Background(), o); err != nil || rec.State() != session.Written {
		t.Fatalf("retry: %+v, %v", rec, err)
	}
	if got := claudeCalls(dir); got != 4 {
		t.Errorf("claude ran %d times, want 4", got)
	}
	created := fake.Created()
	if len(created) != 2 {
		t.Fatalf("%d issues created, want 2: %+v", len(created), created)
	}
	for _, c := range created {
		if fake.Parent(c.Number) != 7 {
			t.Errorf("issue #%d is not linked to #7", c.Number)
		}
	}
	prompt := strings.Join(readArgs(t, filepath.Join(dir, "args-4.txt")), "\n")
	if !strings.Contains(prompt, "/issues/"+strconv.Itoa(created[1].Number)) {
		t.Errorf("prompt %q lacks the url of the new sub-issue #%d", prompt, created[1].Number)
	}
}
