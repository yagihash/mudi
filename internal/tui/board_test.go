package tui_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/yagihash/mudi/internal/board"
	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/tui"
	"github.com/yagihash/mudi/internal/workspace"
)

var ansi = regexp.MustCompile("\x1b\\[[0-9;:]*[A-Za-z]|\x1b\\]8;;[^\x1b]*\x1b\\\\")

// TestScreenFromTheFakeGitHubAndWorktreeRecords builds the list the way the
// real program does (board.List over the fake GitHub and the session records
// of worktrees in a temporary directory) and checks the screen.
func TestScreenFromTheFakeGitHubAndWorktreeRecords(t *testing.T) {
	repo := config.Repo{Owner: "o", Name: "r"}
	data := t.TempDir()
	fake := githubtest.New(t, repo.String())
	fake.SetIssues(
		githubtest.Issue{Number: 7, URL: "https://github.com/o/r/issues/7", Title: "a fresh issue"},
		githubtest.Issue{Number: 123, URL: "https://github.com/o/r/issues/123", Title: "needs an answer " + strings.Repeat("very long ", 20)},
		githubtest.Issue{Number: 124, URL: "https://github.com/o/r/issues/124", Title: "in review", SubIssues: []githubtest.SubIssue{
			{Number: 900, Title: "s", State: githubtest.IssueClosed},
			{Number: 901, Title: "s", State: githubtest.IssueOpen,
				ClosedBy: []githubtest.PR{{URL: "https://github.com/o/x/pull/1", State: githubtest.PROpen}}},
		}},
	)
	rec, err := session.NewWritten("sid", "out", result.Question{Text: "which?"})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Save(workspace.WorktreePath(data, repo, 123), rec); err != nil {
		t.Fatal(err)
	}
	rec, err = session.NewWritten("sid", "out", result.Done{Outcome: result.PRsOpened})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Save(workspace.WorktreePath(data, repo, 124), rec); err != nil {
		t.Fatal(err)
	}
	cl, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	list := func(ctx context.Context) ([]state.Issue, error) {
		return board.List(ctx, cl, data, repo, config.DefaultQuery)
	}

	var m tea.Model = tui.New(list, tui.Options{Repo: repo, Query: config.DefaultQuery, MaxSessions: 3})
	m, _ = m.Update(m.Init()())
	m, _ = m.Update(tea.WindowSizeMsg{Width: 164, Height: 16})
	raw := m.View().Content
	plain := ansi.ReplaceAllString(raw, "")
	// the margin: a line above and below, two columns at the left
	rows := strings.Split(plain, "\n")
	if len(rows) != 16 || rows[0] != "" || rows[15] != "" || !strings.HasPrefix(rows[1], "  mudi") {
		t.Fatalf("no margin around the screen:\n%s", plain)
	}
	for i, l := range rows[1:15] {
		rows[i+1] = strings.TrimPrefix(l, "  ")
	}
	plain = strings.Join(rows[1:15], "\n")

	order := []string{"mudi", "o/r", "1 needs input", "0/3 running",
		"In review 1", "#124", "Not started 1", "#7", "In progress 1", "#123", "…", "◐ needs input"}
	last := -1
	for _, w := range order {
		i := strings.Index(plain[max(last, 0):], w)
		if i < 0 {
			t.Fatalf("%q not found in order in:\n%s", w, plain)
		}
		last += i + 1
	}
	for _, l := range strings.Split(plain, "\n") {
		if w := len([]rune(l)); w > 160 {
			t.Errorf("line of %d runes: %q", w, l)
		}
	}
	// #7 and #123 start their title at the same column
	col := func(title string) int {
		for _, l := range strings.Split(plain, "\n") {
			if i := strings.Index(l, title); i >= 0 {
				return len([]rune(l[:i]))
			}
		}
		return -1
	}
	if a, b := col("a fresh issue"), col("needs an answer"); a < 0 || a != b {
		t.Errorf("titles start at %d and %d:\n%s", a, b, plain)
	}
	if !strings.Contains(raw, "\x1b[") || !strings.Contains(raw, "48;5;220") {
		t.Errorf("colored screen has no yellow ground for needs input")
	}
	// the cursor starts on #124 (In review), enter is request fix
	if last := strings.Split(plain, "\n"); !strings.HasPrefix(last[len(last)-1], "enter request fix") {
		t.Errorf("key line = %q", last[len(last)-1])
	}
}
