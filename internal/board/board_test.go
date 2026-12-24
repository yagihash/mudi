package board_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/board"
	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/done"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/workspace"
)

var repo = config.Repo{Owner: "o", Name: "r"}

func save(t *testing.T, data string, n int, r session.Record, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Save(workspace.WorktreePath(data, repo, n), r); err != nil {
		t.Fatal(err)
	}
}

// deadPID is the pid of a process that has exited.
func deadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

func closedSub(n int) githubtest.SubIssue {
	return githubtest.SubIssue{Number: n, Title: "s", State: githubtest.IssueClosed}
}

func openSub(n int) githubtest.SubIssue {
	return githubtest.SubIssue{Number: n, Title: "s", State: githubtest.IssueOpen}
}

func TestList(t *testing.T) {
	data := t.TempDir()
	prs := result.Done{Outcome: result.PRsOpened}

	type c struct {
		name    string
		subs    []githubtest.SubIssue
		record  func() (session.Record, error) // nil: no worktree
		section state.Section
		action  state.Action
	}
	cases := []c{
		{name: "no worktree", section: state.NotStartedSection, action: state.ActionStart},
		{
			name: "queued",
			record: func() (session.Record, error) {
				return session.NewQueued("", "out", session.QueuedRun{At: time.Now(), Prompt: "p", SystemPrompt: "s"})
			},
			section: state.InProgress, action: state.ActionNone,
		},
		{
			name:    "running with a live runner",
			record:  func() (session.Record, error) { return session.NewRunning(os.Getpid(), "sid", "out") },
			section: state.InProgress, action: state.ActionNone,
		},
		{
			name: "question",
			record: func() (session.Record, error) {
				return session.NewWritten("sid", "out", result.Question{Text: "which?"})
			},
			section: state.InProgress, action: state.ActionAnswer,
		},
		{
			// The open sub-issue has no pull request yet: it waits.
			name:    "prs opened, sub-issues partly closed",
			subs:    []githubtest.SubIssue{closedSub(100), openSub(101)},
			record:  func() (session.Record, error) { return session.NewWritten("sid", "out", prs) },
			section: state.OnHold, action: state.ActionRequestFix,
		},
		{
			name:    "prs opened, all sub-issues closed",
			subs:    []githubtest.SubIssue{closedSub(100), closedSub(101)},
			record:  func() (session.Record, error) { return session.NewWritten("sid", "out", prs) },
			section: state.Done, action: state.ActionRestart,
		},
		{
			name: "commented",
			record: func() (session.Record, error) {
				return session.NewWritten("sid", "out", result.Done{Outcome: result.Commented})
			},
			section: state.Done, action: state.ActionRestart,
		},
		{
			name:    "dead runner",
			record:  func() (session.Record, error) { return session.NewRunning(deadPID(t), "sid", "out") },
			section: state.InProgress, action: state.ActionRetry,
		},
	}

	fake := githubtest.New(t, repo.String())
	var in []githubtest.Issue
	for i, tc := range cases {
		n := i + 1
		in = append(in, githubtest.Issue{Number: n, Title: tc.name, URL: fmt.Sprintf("https://github.com/o/r/issues/%d", n), SubIssues: tc.subs})
		if tc.record != nil {
			r, err := tc.record()
			save(t, data, n, r, err)
		}
	}
	fake.SetIssues(in...)
	cl, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}

	got, err := board.List(context.Background(), cl, data, repo, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(cases) {
		t.Fatalf("got %d issues, want %d", len(got), len(cases))
	}
	for i, tc := range cases {
		is := got[i]
		if is.Number != i+1 {
			t.Fatalf("%s: issue %d at position %d", tc.name, is.Number, i)
		}
		if s := state.SectionOf(is); s != tc.section {
			t.Errorf("%s: section = %v, want %v", tc.name, s, tc.section)
		}
		if a := state.EnterAction(is); a != tc.action {
			t.Errorf("%s: action = %v, want %v", tc.name, a, tc.action)
		}
	}

	// Reading again gives the same list.
	again, err := board.List(context.Background(), cl, data, repo, "")
	if err != nil || len(again) != len(got) {
		t.Fatalf("second read: %d issues, %v", len(again), err)
	}
	for i := range got {
		if again[i].Number != got[i].Number || state.SectionOf(again[i]) != state.SectionOf(got[i]) {
			t.Errorf("second read: position %d is #%d in %v, was #%d in %v", i,
				again[i].Number, state.SectionOf(again[i]), got[i].Number, state.SectionOf(got[i]))
		}
	}
}

func TestBrokenRecordLeavesOutOnlyThatIssue(t *testing.T) {
	data := t.TempDir()
	fake := githubtest.New(t, repo.String())
	fake.SetIssues(
		githubtest.Issue{Number: 1, Title: "ok", URL: "https://github.com/o/r/issues/1"},
		githubtest.Issue{Number: 2, Title: "broken", URL: "https://github.com/o/r/issues/2"},
		githubtest.Issue{Number: 3, Title: "ok too", URL: "https://github.com/o/r/issues/3"},
	)
	wt := workspace.WorktreePath(data, repo, 2)
	if err := os.MkdirAll(session.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(session.Dir(wt), "session.json"), []byte("{not json\x1b[2J\u202e"), 0o644); err != nil {
		t.Fatal(err)
	}
	cl, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}

	got, err := board.List(context.Background(), cl, data, repo, "")
	if err == nil || !strings.Contains(err.Error(), "#2") {
		t.Fatalf("err = %v, want one naming issue #2", err)
	}
	for _, r := range err.Error() {
		if r == 0x1b || r == 0x202e {
			t.Errorf("error carries %U: %q", r, err)
		}
	}
	if len(got) != 2 || got[0].Number != 1 || got[1].Number != 3 {
		t.Fatalf("got %+v, want issues 1 and 3", got)
	}
	for _, is := range got {
		if state.SectionOf(is) != state.NotStartedSection {
			t.Errorf("issue %d: not in Not started", is.Number)
		}
	}
}

func saveDone(t *testing.T, data string, n int, o state.Outcome) {
	t.Helper()
	rec, err := done.New("sid", o, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := done.Save(data, repo, n, rec); err != nil {
		t.Fatal(err)
	}
}

func TestDoneRecordWithoutWorktree(t *testing.T) {
	data := t.TempDir()
	fake := githubtest.New(t, repo.String())
	fake.SetIssues(
		githubtest.Issue{Number: 1, Title: "commented", URL: "https://github.com/o/r/issues/1"},
		githubtest.Issue{Number: 2, Title: "needs human", URL: "https://github.com/o/r/issues/2"},
		githubtest.Issue{Number: 3, Title: "unclear", URL: "https://github.com/o/r/issues/3"},
		githubtest.Issue{Number: 4, Title: "prs closed", URL: "https://github.com/o/r/issues/4", SubIssues: []githubtest.SubIssue{closedSub(100)}},
		githubtest.Issue{Number: 5, Title: "prs open", URL: "https://github.com/o/r/issues/5", SubIssues: []githubtest.SubIssue{openSub(101)}},
		githubtest.Issue{Number: 6, Title: "both", URL: "https://github.com/o/r/issues/6"},
		githubtest.Issue{Number: 7, Title: "neither", URL: "https://github.com/o/r/issues/7"},
		githubtest.Issue{Number: 8, Title: "broken", URL: "https://github.com/o/r/issues/8"},
	)
	saveDone(t, data, 1, state.Commented)
	saveDone(t, data, 2, state.NeedsHuman)
	saveDone(t, data, 3, state.Unclear)
	saveDone(t, data, 4, state.PRsOpened)
	saveDone(t, data, 5, state.PRsOpened)
	// The worktree record (a question) wins over the Done record.
	saveDone(t, data, 6, state.Commented)
	r, err := session.NewWritten("sid", "out", result.Question{Text: "which?"})
	save(t, data, 6, r, err)
	p := workspace.DonePath(data, repo, 8)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{not json\x1b[2J\u202e"), 0o644); err != nil {
		t.Fatal(err)
	}
	cl, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	got, err := board.List(context.Background(), cl, data, repo, "")
	if err == nil || !strings.Contains(err.Error(), "#8") {
		t.Fatalf("err = %v, want one naming issue #8", err)
	}
	want := map[int]state.Section{
		1: state.Done, 2: state.Done, 3: state.Done, 4: state.Done,
		5: state.OnHold, 6: state.InProgress, 7: state.NotStartedSection,
	}
	if len(got) != len(want) {
		t.Fatalf("got %d issues, want %d", len(got), len(want))
	}
	for _, is := range got {
		if s := state.SectionOf(is); s != want[is.Number] {
			t.Errorf("issue %d: section %v, want %v", is.Number, s, want[is.Number])
		}
	}
}

func TestAQueryThatMatchesMoreThanIsReadListsTheFirstAndSaysSo(t *testing.T) {
	fake := githubtest.New(t, repo.String())
	var in []githubtest.Issue
	for i := 1; i <= 101; i++ {
		in = append(in, githubtest.Issue{Number: i, Title: "t", URL: fmt.Sprintf("https://github.com/o/r/issues/%d", i)})
	}
	fake.SetIssues(in...)
	gh, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "t", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	got, err := board.List(context.Background(), gh, t.TempDir(), repo, "is:open")
	var more *github.MoreMatchesError
	if !errors.As(err, &more) || len(got) != 100 {
		t.Fatalf("got %d issues, %v; want the first 100 and a *github.MoreMatchesError", len(got), err)
	}
}
