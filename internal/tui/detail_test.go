package tui_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/yagihash/mudi/internal/board"
	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/sessionlog"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/tui"
	"github.com/yagihash/mudi/internal/workspace"
)

const (
	readLine = `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/x/README.md"}}]}}`
	editLine = `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Edit","input":{"file_path":"/x/main.go"}}]}}`
	askLine  = `{"type":"result","subtype":"success","is_error":false,"structured_output":{"status":"question","question":"which repo?"}}`
)

// detailScreen builds the screen over the fake GitHub and worktrees: #5 has
// sub-issues with two pull requests (open and merged), a long title and a
// body; #6 waits for an answer after a short log; #7 has no worktree.
func detailScreen(t *testing.T, width, height int) tea.Model {
	t.Helper()
	return detailScreenWith(t, width, height, "docs: note the new go-gh")
}

// detailScreenWith is detailScreen with the title of the open pull request of #5.
func detailScreenWith(t *testing.T, width, height int, prTitle string) tea.Model {
	t.Helper()
	repo := config.Repo{Owner: "o", Name: "r"}
	data := t.TempDir()
	fake := githubtest.New(t, repo.String())
	fake.SetIssues(
		githubtest.Issue{Number: 5, URL: "https://github.com/o/r/issues/5",
			Title: "a title that is long enough to wrap onto a second line of the right side",
			Body:  "first paragraph of the body\n\nsecond paragraph",
			SubIssues: []githubtest.SubIssue{
				{Number: 90, Title: "s", State: githubtest.IssueOpen,
					ClosedBy: []githubtest.PR{{URL: "https://github.com/o/x/pull/12", Title: prTitle, State: githubtest.PROpen}}},
				{Number: 91, Title: "s", State: githubtest.IssueClosed,
					ClosedBy: []githubtest.PR{{URL: "https://github.com/o/y/pull/3", Title: "chore(deps): bump go-gh", State: githubtest.PRMerged}}},
			}},
		githubtest.Issue{Number: 6, URL: "https://github.com/o/r/issues/6", Title: "asks", Body: "b6"},
		githubtest.Issue{Number: 7, URL: "https://github.com/o/r/issues/7", Title: "no worktree", Body: "b7"},
	)
	write := func(n int, rec session.Record, lines ...string) {
		wt := workspace.WorktreePath(data, repo, n)
		if err := session.Save(wt, rec); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(session.OutputPath(wt), []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rec, err := session.NewWritten("sid", "out", result.Done{Outcome: result.PRsOpened})
	if err != nil {
		t.Fatal(err)
	}
	write(5, rec, readLine, editLine)
	rec, err = session.NewWritten("sid", "out", result.Question{Text: "which repo?"})
	if err != nil {
		t.Fatal(err)
	}
	write(6, rec, readLine, askLine)

	cl, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	list := func(ctx context.Context) ([]state.Issue, error) {
		return board.List(ctx, cl, data, repo, config.DefaultQuery)
	}
	opts := tui.Options{Repo: repo, Query: config.DefaultQuery, MaxSessions: 3,
		Log: func(is state.Issue) ([]sessionlog.Entry, error) {
			return sessionlog.Load(workspace.WorktreePath(data, repo, is.Number))
		}}
	var m tea.Model = tui.New(list, opts)
	m = settle(m, m.Init())
	m, _ = m.Update(tea.WindowSizeMsg{Width: width + 4, Height: height + 2})
	return m
}

// right is the right side of every line of the screen, without escapes.
func right(m tea.Model) string {
	var out []string
	lines := strings.Split(ansi.ReplaceAllString(m.View().Content, ""), "\n")
	for _, l := range lines[2 : len(lines)-3] {
		if _, r, ok := strings.Cut(l, " │ "); ok {
			out = append(out, strings.TrimRight(r, " "))
		}
	}
	return strings.Join(out, "\n")
}

// settle feeds the messages of cmd back to m, like the Bubble Tea runtime. The
// screens of these tests have no timer, so every command ends.
func settle(m tea.Model, cmd tea.Cmd) tea.Model {
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			m = settle(m, c)
		}
	default:
		var next tea.Cmd
		m, next = m.Update(msg)
		m = settle(m, next)
	}
	return m
}

func key(m tea.Model, k tea.KeyPressMsg) tea.Model {
	m, cmd := m.Update(k)
	return settle(m, cmd)
}

func TestRightSideTitleWrapsAndPRsAreOSC8Links(t *testing.T) {
	m := detailScreen(t, 120, 24)
	r := right(m)
	for _, part := range []string{"#5 a title that is long enough", "second line", "right side"} {
		if !strings.Contains(r, part) {
			t.Fatalf("title lacks %q:\n%s", part, r)
		}
	}
	if strings.Count(strings.SplitN(r, "Session log", 2)[0], "\n") < 3 { // title (2+ lines) and PRs above the tabs
		t.Errorf("title did not wrap:\n%s", r)
	}
	raw := m.View().Content
	link := func(url string) int { return strings.Index(raw, "\x1b]8;;"+url+"\x1b\\") }
	i, j := link("https://github.com/o/x/pull/12"), link("https://github.com/o/y/pull/3")
	if i < 0 || j < 0 {
		t.Fatalf("no OSC 8 links in %q", raw)
	}
	if !strings.Contains(raw[i:i+80], "38;5;39") {
		t.Errorf("open PR is not blue: %q", raw[i:i+80])
	}
	if !strings.Contains(raw[j:j+80], "38;5;42") {
		t.Errorf("merged PR is not green: %q", raw[j:j+80])
	}
	if !strings.Contains(raw[i:], "\x1b[4;38;5;39") || !strings.Contains(raw[j:], "\x1b[4;38;5;42") {
		t.Errorf("the links are not underlined")
	}
	for _, want := range []string{"Pull requests", "○ open    x#12  docs: note the new go-gh", "✓ merged  y#3   chore(deps): bump go-gh"} {
		if !strings.Contains(r, want) {
			t.Errorf("lacks %q:\n%s", want, r)
		}
	}
	if k := strings.Index(raw, "docs: note"); k < 0 || !strings.Contains(raw[max(k-12, 0):k], "38;5;244m") {
		t.Errorf("title is not gray")
	}
	if strings.Contains(r, "o/x") {
		t.Errorf("owner is shown:\n%s", r)
	}
}

func TestTabSwitchesBetweenSessionLogAndBody(t *testing.T) {
	m := detailScreen(t, 120, 24)
	r := right(m)
	for _, w := range []string{"Session log", "Body", "Session ended: PRs opened.", "read  /x/README.md", "edit  /x/main.go"} {
		if !strings.Contains(r, w) {
			t.Errorf("log tab lacks %q:\n%s", w, r)
		}
	}
	if strings.Contains(r, "first paragraph") {
		t.Errorf("body shown on the log tab:\n%s", r)
	}
	m = key(m, tea.KeyPressMsg{Code: tea.KeyTab})
	r = right(m)
	if !strings.Contains(r, "first paragraph of the body") || !strings.Contains(r, "second paragraph") || strings.Contains(r, "/x/main.go") {
		t.Errorf("body tab:\n%s", r)
	}
	m = key(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if r = right(m); !strings.Contains(r, "/x/main.go") {
		t.Errorf("tab did not come back to the log:\n%s", r)
	}
}

func TestRightSideFollowsTheCursor(t *testing.T) {
	m := detailScreen(t, 120, 24)
	if !strings.Contains(right(m), "#5 ") {
		t.Fatalf("starts on #5:\n%s", right(m))
	}
	m = key(m, tea.KeyPressMsg{Code: 'j', Text: "j"}) // #7 without a worktree (Not started comes before In progress)
	r := right(m)
	if !strings.Contains(r, "#7 no worktree") || !strings.Contains(r, "The session log is empty.") || strings.Contains(r, "Claude is waiting") || strings.Contains(r, "pull/") {
		t.Errorf("no worktree:\n%s", r)
	}
	if m2 := key(m, tea.KeyPressMsg{Code: tea.KeyTab}); !strings.Contains(right(m2), "b7") {
		t.Errorf("body of #7:\n%s", right(m2))
	}
	m = key(m, tea.KeyPressMsg{Code: 'j', Text: "j"}) // #6 needs input
	r = right(m)
	if !strings.Contains(r, "#6 asks") || !strings.Contains(r, "ask   which repo?") {
		t.Errorf("after j j:\n%s", r)
	}
	for _, w := range []string{"Session needs your input.", "Claude is waiting for your answer. Press enter", "to answer."} {
		if !strings.Contains(r, w) {
			t.Errorf("needs input lacks %q:\n%s", w, r)
		}
	}
	if raw := m.View().Content; !strings.Contains(raw, "38;5;220m") || !strings.Contains(raw, "╭") {
		t.Errorf("no yellow box: %q", raw)
	}
}

func TestLongLogShowsTheNewestAndLongBodyShowsTheTop(t *testing.T) {
	entries := make([]sessionlog.Entry, 0, 40)
	for i := range 40 {
		entries = append(entries, sessionlog.Entry{Kind: sessionlog.Read, Text: "file" + strings.Repeat("x", i%3) + string(rune('A'+i%26))})
	}
	entries[0].Text, entries[39].Text = "OLDEST", "NEWEST"
	body := "TOP\n" + strings.Repeat("line\n", 60) + "BOTTOM"
	is := state.Issue{Number: 1, Title: "t", Body: body}
	m := tea.Model(tui.New(func(context.Context) ([]state.Issue, error) { return []state.Issue{is}, nil },
		tui.Options{Log: func(state.Issue) ([]sessionlog.Entry, error) { return entries, nil }}))
	m = settle(m, m.Init())
	m, _ = m.Update(tea.WindowSizeMsg{Width: 124, Height: 17})
	if r := right(m); !strings.Contains(r, "NEWEST") || strings.Contains(r, "OLDEST") {
		t.Errorf("log:\n%s", r)
	}
	m = key(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if r := right(m); !strings.Contains(r, "TOP") || strings.Contains(r, "BOTTOM") {
		t.Errorf("body:\n%s", r)
	}
	if n := strings.Count(m.View().Content, "\n") + 1; n != 17 {
		t.Errorf("screen is %d lines, want 17 (15 and the margin)", n)
	}
}

func TestNarrowTerminalDoesNotOverflow(t *testing.T) {
	for _, w := range []int{20, 60, 99, 100, 101, 140} {
		m := detailScreen(t, w-4, 20) // w columns with the margin
		for range 2 {                 // the log tab and the body tab
			for _, l := range strings.Split(ansi.ReplaceAllString(m.View().Content, ""), "\n") {
				if n := len([]rune(l)); n > w {
					t.Errorf("width %d: line of %d runes: %q", w, n, l)
				}
			}
			m = key(m, tea.KeyPressMsg{Code: tea.KeyTab})
		}
	}
}

func TestNoPRsNoHeading(t *testing.T) {
	m := detailScreen(t, 120, 24)
	m = key(m, tea.KeyPressMsg{Code: 'j', Text: "j"}) // #7
	if r := right(m); strings.Contains(r, "Pull requests") {
		t.Errorf("heading without PRs:\n%s", r)
	}
}

func TestLongPRTitleIsCut(t *testing.T) {
	m := detailScreenWith(t, 100, 24, strings.Repeat("long title ", 10))
	for _, l := range strings.Split(right(m), "\n") {
		if strings.Contains(l, "x#12") {
			if !strings.HasSuffix(l, "…") || utf8.RuneCountInString(l) != 40 {
				t.Errorf("title not cut to the width: %q (%d)", l, utf8.RuneCountInString(l))
			}
			return
		}
	}
	t.Fatal("no PR line")
}

func TestTabRuleIsTheWidthAndFollowsTheTab(t *testing.T) {
	m := detailScreen(t, 120, 24)
	rule := func(m tea.Model) (white, faint, width int) {
		raw := m.View().Content
		for _, l := range strings.Split(raw, "\n") {
			if _, r, ok := strings.Cut(l, " │ "); ok && strings.Contains(r, "━") {
				for _, seg := range strings.Split(r, "\x1b[m") {
					n := strings.Count(seg, "━")
					switch {
					case strings.Contains(seg, "38;5;255m"):
						white += n
					case strings.Contains(seg, "38;5;238m"):
						faint += n
					}
				}
				return white, faint, white + faint
			}
		}
		t.Fatal("no rule")
		return
	}
	w, f, tot := rule(m)
	if w != len("Session log") || tot != 120/2 {
		t.Errorf("log tab: white %d faint %d total %d", w, f, tot)
	}
	m = key(m, tea.KeyPressMsg{Code: tea.KeyTab})
	w2, f2, tot2 := rule(m)
	if w2 != len("Body") || tot2 != tot || f2 != f+len("Session log")-len("Body") {
		t.Errorf("body tab: white %d faint %d total %d", w2, f2, tot2)
	}
	// The white part moved under Body.
	raw := m.View().Content
	if strings.Index(raw, "38;5;255m━") < strings.Index(raw, "38;5;238m━") {
		t.Errorf("white part is not after the faint part")
	}
}

// A pull request that closes two sub-issues is one pull request: one row on
// the right and 1/1 in the list.
func TestOnePRClosingTwoSubIssuesIsCountedOnce(t *testing.T) {
	repo := config.Repo{Owner: "o", Name: "r"}
	data := t.TempDir()
	fake := githubtest.New(t, repo.String())
	pr := githubtest.PR{URL: "https://github.com/o/y/pull/3", Title: "one change", State: githubtest.PRMerged}
	fake.SetIssues(githubtest.Issue{Number: 5, URL: "https://github.com/o/r/issues/5", Title: "two subs",
		SubIssues: []githubtest.SubIssue{
			{Number: 90, Title: "a", State: githubtest.IssueClosed, ClosedBy: []githubtest.PR{pr}},
			{Number: 91, Title: "b", State: githubtest.IssueClosed, ClosedBy: []githubtest.PR{pr}},
		}})
	cl, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	list := func(ctx context.Context) ([]state.Issue, error) {
		return board.List(ctx, cl, data, repo, config.DefaultQuery)
	}
	var m tea.Model = tui.New(list, tui.Options{Repo: repo, Query: config.DefaultQuery, MaxSessions: 3})
	m = settle(m, m.Init())
	m, _ = m.Update(tea.WindowSizeMsg{Width: 124, Height: 26})
	screen := ansi.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(screen, "1/1 done") || strings.Contains(screen, "2/2 done") {
		t.Errorf("the row is not 1/1 done:\n%s", screen)
	}
	if n := strings.Count(right(m), "y#3"); n != 1 {
		t.Errorf("the pull request is listed %d times:\n%s", n, right(m))
	}
	t.Log("\n" + screen)
}

// Sub-issues closed without their pull requests being merged (by hand, as not
// planned, or after the pull request was closed) are finished: the row is all
// done and in Done, the pull requests keep their own state on the right with
// "sub-issue closed".
func TestSubIssuesClosedWithoutMergeAreDone(t *testing.T) {
	repo := config.Repo{Owner: "o", Name: "r"}
	data := t.TempDir()
	fake := githubtest.New(t, repo.String())
	fake.SetIssues(githubtest.Issue{Number: 5, URL: "https://github.com/o/r/issues/5", Title: "closed by hand",
		SubIssues: []githubtest.SubIssue{
			{Number: 90, Title: "a", State: githubtest.IssueClosed,
				ClosedBy: []githubtest.PR{{URL: "https://github.com/o/x/pull/1", Title: "merged one", State: githubtest.PRMerged}}},
			{Number: 91, Title: "b", State: githubtest.IssueClosed,
				ClosedBy: []githubtest.PR{{URL: "https://github.com/o/x/pull/2", Title: "left open", State: githubtest.PROpen}}},
			{Number: 92, Title: "c", State: githubtest.IssueClosed,
				ClosedBy: []githubtest.PR{{URL: "https://github.com/o/x/pull/3", Title: "given up", State: githubtest.PRClosed}}},
			{Number: 93, Title: "d", State: githubtest.IssueClosed},
		}})
	rec, err := session.NewWritten("sid", "out", result.Done{Outcome: result.PRsOpened})
	if err != nil {
		t.Fatal(err)
	}
	wt := workspace.WorktreePath(data, repo, 5)
	if err := session.Save(wt, rec); err != nil {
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
	m = settle(m, m.Init())
	m, _ = m.Update(tea.WindowSizeMsg{Width: 140, Height: 26})
	screen := ansi.ReplaceAllString(m.View().Content, "")
	if !strings.Contains(screen, "Done 1") || strings.Contains(screen, "In review") {
		t.Errorf("the issue is not in Done:\n%s", screen)
	}
	if !strings.Contains(screen, "3/3 done") || !strings.Contains(screen, "4/4") {
		t.Errorf("the row is not all done:\n%s", screen)
	}
	r := right(m)
	for _, want := range []string{
		"✓ merged  x#1  merged one",
		"○ open    x#2  sub-issue closed · left open",
		"× closed  x#3  sub-issue closed · given up",
	} {
		if !strings.Contains(r, want) {
			t.Errorf("lacks %q:\n%s", want, r)
		}
	}
	if strings.Contains(r, "sub-issue closed · merged one") {
		t.Errorf("a merged pull request has the note:\n%s", r)
	}
	t.Log("\n" + screen)
}
