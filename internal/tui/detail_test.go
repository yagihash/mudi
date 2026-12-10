package tui_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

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
	repo := config.Repo{Owner: "o", Name: "r"}
	data := t.TempDir()
	fake := githubtest.New(t, repo.String())
	fake.SetIssues(
		githubtest.Issue{Number: 5, URL: "https://github.com/o/r/issues/5",
			Title: "a title that is long enough to wrap onto a second line of the right side",
			Body:  "first paragraph of the body\n\nsecond paragraph",
			SubIssues: []githubtest.SubIssue{
				{Number: 90, Title: "s", State: githubtest.IssueOpen,
					ClosedBy: []githubtest.PR{{URL: "https://github.com/o/x/pull/12", State: githubtest.PROpen}}},
				{Number: 91, Title: "s", State: githubtest.IssueClosed,
					ClosedBy: []githubtest.PR{{URL: "https://github.com/o/y/pull/3", State: githubtest.PRMerged}}},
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
	m, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return m
}

// right is the right side of every line of the screen, without escapes.
func right(m tea.Model) string {
	var out []string
	lines := strings.Split(ansi.ReplaceAllString(m.View().Content, ""), "\n")
	for _, l := range lines[1 : len(lines)-2] {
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
	open := "\x1b]8;;https://github.com/o/x/pull/12\a"
	merged := "\x1b]8;;https://github.com/o/y/pull/3\a"
	i, j := strings.Index(raw, open), strings.Index(raw, merged)
	if i < 0 || j < 0 {
		t.Fatalf("no OSC 8 links in %q", raw)
	}
	if !strings.Contains(raw[i:i+60], "38;5;39m") {
		t.Errorf("open PR is not blue: %q", raw[i:i+60])
	}
	if !strings.Contains(raw[j:j+60], "38;5;42m") {
		t.Errorf("merged PR is not green: %q", raw[j:j+60])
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
	m, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 15})
	if r := right(m); !strings.Contains(r, "NEWEST") || strings.Contains(r, "OLDEST") {
		t.Errorf("log:\n%s", r)
	}
	m = key(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if r := right(m); !strings.Contains(r, "TOP") || strings.Contains(r, "BOTTOM") {
		t.Errorf("body:\n%s", r)
	}
	if n := strings.Count(m.View().Content, "\n") + 1; n != 15 {
		t.Errorf("screen is %d lines, want 15", n)
	}
}

func TestNarrowTerminalDoesNotOverflow(t *testing.T) {
	for _, w := range []int{20, 60, 99, 100, 101, 140} {
		m := detailScreen(t, w, 20)
		for range 2 { // the log tab and the body tab
			for _, l := range strings.Split(ansi.ReplaceAllString(m.View().Content, ""), "\n") {
				if n := len([]rune(l)); n > w {
					t.Errorf("width %d: line of %d runes: %q", w, n, l)
				}
			}
			m = key(m, tea.KeyPressMsg{Code: tea.KeyTab})
		}
	}
}

// A raw OSC 8 inside the text is dropped by Bubble Tea's cell renderer, so the
// links are checked in what a program writes to the terminal, not in View.
func TestPRLinksReachTheTerminalAsOSC8(t *testing.T) {
	m := detailScreen(t, 120, 24)
	var out bytes.Buffer
	in, w := io.Pipe()
	defer w.Close()
	p := tea.NewProgram(m, tea.WithInput(in), tea.WithOutput(&out),
		tea.WithWindowSize(120, 24), tea.WithColorProfile(colorprofile.TrueColor), tea.WithEnvironment([]string{"TERM=xterm-256color", "COLORTERM=truecolor"}))
	go func() {
		time.Sleep(500 * time.Millisecond)
		p.Quit()
	}()
	if _, err := p.Run(); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, url := range []string{"https://github.com/o/x/pull/12", "https://github.com/o/y/pull/3"} {
		if !regexp.MustCompile("\x1b\\]8;[^;]*;" + regexp.QuoteMeta(url) + "(\x1b\\\\|\a)").MatchString(got) {
			t.Errorf("no OSC 8 link to %s in the terminal output:\n%q", url, got)
		}
	}
}
