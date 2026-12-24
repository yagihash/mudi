package runner

import (
	"context"
	"crypto/rand"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
)

// subIssuesLine is the result line of session sess-1 that proposes issues,
// each a title and a body.
func subIssuesLine(issues ...[2]string) string {
	var items []string
	for _, is := range issues {
		items = append(items, `{"title":"`+is[0]+`","body":"`+is[1]+`"}`)
	}
	return `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"sub_issues","sub_issues":[` + strings.Join(items, ",") + `]}}`
}

// A comment one character longer than GitHub takes would be refused every time
// it is written, and a result that waits to be written is written again as it
// is, without claude. So the result is refused when it is read: the run fails
// with the reason and nothing is written. Running it again (Queue.Retry asks
// to resume, since there is a session id) runs claude again, whose next result
// is written.
func TestCommentTooLongForGitHubFailsTheRunAndCanBeRetried(t *testing.T) {
	wt := worktree(t)
	dir := fakeClaudeSeq(t,
		initLine+"\n"+doneLine(`"mudi-done"`, strings.Repeat("a", result.MaxComment+1)),
		initLine+"\n"+doneLine(`"mudi-done"`, "finished it"))
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	o := Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)}

	rec, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Failed || rec.SessionID() != "sess-1" {
		t.Fatalf("record = %v %q (session %q), want failed with the session id kept", rec.State(), rec.Error(), rec.SessionID())
	}
	if !strings.Contains(rec.Error(), "comment has") {
		t.Errorf("error %q does not name the comment", rec.Error())
	}
	if loaded, _, _ := session.Load(wt); loaded.State() != session.Failed || loaded.Error() != rec.Error() {
		t.Errorf("recorded %v %q", loaded.State(), loaded.Error())
	}
	if len(fake.Labels(7)) != 0 || len(fake.Comments(7)) != 0 {
		t.Errorf("wrote labels %q and %d comment(s) of a refused result", fake.Labels(7), len(fake.Comments(7)))
	}

	// What Queue.Retry does: it resumes, since the record has a session id.
	if o.Mode, err = session.RetryMode(rec, true, session.ModeFresh); err != nil || o.Mode != session.ModeResume {
		t.Fatalf("retry mode = %+v, %v, want to resume", o.Mode, err)
	}
	rec, err = Run(context.Background(), o)
	if err != nil || rec.State() != session.Written || rec.Error() != "" {
		t.Fatalf("second run: %v %q, %v", rec.State(), rec.Error(), err)
	}
	if n := claudeCalls(dir); n != 2 {
		t.Fatalf("claude ran %d times, want 2", n)
	}
	args := readArgs(t, filepath.Join(dir, "args-2.txt"))
	if i := indexOf(args, "--resume"); i < 0 || args[i+1] != "sess-1" {
		t.Errorf("second call args lack --resume sess-1")
	}
	if c := fake.Comments(7); len(c) != 1 || !strings.HasPrefix(c[0], "finished it\n") {
		t.Errorf("%d comment(s), want the one of the second result", len(c))
	}
	if got := strings.Join(fake.Labels(7), ","); got != "mudi-done" {
		t.Errorf("labels = %q", got)
	}
}

// The longest comment a result may have is written whole. With the mark mudi
// adds it is exactly as long as GitHub's limit: result.MaxComment leaves room
// for the mark of github.AddComment and markKey, and not a character more.
func TestLongestCommentIsExactlyAsLongAsGitHubTakes(t *testing.T) {
	wt := worktree(t)
	// Characters of several bytes: GitHub counts characters.
	fakeClaude(t, []string{initLine, doneLine("", strings.Repeat("あ", result.MaxComment))}, 0)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})

	rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)})
	if err != nil || rec.State() != session.Written || rec.Error() != "" {
		t.Fatalf("%v %q, %v", rec.State(), rec.Error(), err)
	}
	c := fake.Comments(7)
	if len(c) != 1 {
		t.Fatalf("%d comments, want 1", len(c))
	}
	if n := utf8.RuneCountInString(c[0]); n != githubtest.MaxBodyChars {
		t.Errorf("the comment has %d characters with its mark, want %d", n, githubtest.MaxBodyChars)
	}
}

// The same for a proposed sub-issue: the longest title and body are created as
// they are, and the body with its mark is exactly as long as GitHub's limit
// (the mark of github.CreateSubIssue and markKey).
func TestLongestSubIssueIsExactlyAsLongAsGitHubTakes(t *testing.T) {
	wt := worktree(t)
	title, body := strings.Repeat("題", result.MaxSubIssueTitle), strings.Repeat("あ", result.MaxSubIssueBody)
	fakeClaudeSeq(t, initLine+"\n"+subIssuesLine([2]string{title, body}), doneLine("", ""))
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})

	rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)})
	if err != nil || rec.State() != session.Written || rec.Error() != "" {
		t.Fatalf("%v %q, %v", rec.State(), rec.Error(), err)
	}
	created := fake.Created()
	if len(created) != 1 {
		t.Fatalf("%d issues created, want 1", len(created))
	}
	if created[0].Title != title {
		t.Errorf("the title has %d characters, want the %d proposed", utf8.RuneCountInString(created[0].Title), result.MaxSubIssueTitle)
	}
	if n := utf8.RuneCountInString(created[0].Body); n != githubtest.MaxBodyChars {
		t.Errorf("the body has %d characters with its mark, want %d", n, githubtest.MaxBodyChars)
	}
	if fake.Parent(created[0].Number) != 7 {
		t.Errorf("the issue is not a sub-issue of #7")
	}
}

// A proposed sub-issue with one character too many in its title or body fails
// the run when the result is read, before any sub-issue is created: not the
// ones before it in the list either, which would be left without the rest.
func TestSubIssueTooLongForGitHubFailsBeforeAnyIsCreated(t *testing.T) {
	for name, long := range map[string][2]string{
		"title": {strings.Repeat("a", result.MaxSubIssueTitle+1), "b"},
		"body":  {"t", strings.Repeat("a", result.MaxSubIssueBody+1)},
	} {
		t.Run(name, func(t *testing.T) {
			wt := worktree(t)
			dir := fakeClaudeSeq(t, initLine+"\n"+subIssuesLine([2]string{"first", "fits"}, long))
			fake := githubtest.New(t, "o/r")
			fake.SetIssues(githubtest.Issue{Number: 7})

			rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)})
			if err != nil {
				t.Fatal(err)
			}
			if rec.State() != session.Failed || rec.SessionID() != "sess-1" {
				t.Fatalf("record = %v %q (session %q), want failed with the session id kept", rec.State(), rec.Error(), rec.SessionID())
			}
			if !strings.Contains(rec.Error(), "sub_issues[1] "+name) {
				t.Errorf("error %q does not name the %s of the second sub-issue", rec.Error(), name)
			}
			if n := len(fake.Created()); n != 0 {
				t.Errorf("%d issues created of a refused result", n)
			}
			if n := claudeCalls(dir); n != 1 {
				t.Errorf("claude ran %d times, want 1", n)
			}
		})
	}
}

// The same for a draft and the mark of github.CreateIssue.
func TestLongestDraftIsExactlyAsLongAsGitHubTakes(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	body := strings.Repeat("あ", result.MaxDraftBody)
	if _, err := ghClient(t, fake).CreateIssue(context.Background(), testRepo, rand.Text(), time.Now(), "t", body, config.IssueFields{}); err != nil {
		t.Fatal(err)
	}
	made := fake.Created()
	if len(made) != 1 {
		t.Fatalf("%d issues, want 1", len(made))
	}
	if n := utf8.RuneCountInString(made[0].Body); n != githubtest.MaxBodyChars {
		t.Errorf("the body has %d characters with its mark, want %d", n, githubtest.MaxBodyChars)
	}
}
