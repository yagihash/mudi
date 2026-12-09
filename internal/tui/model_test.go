package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/yagihash/mudi/internal/state"
)

func issuesAllSections(t *testing.T) []state.Issue {
	t.Helper()
	return []state.Issue{
		{Number: 1, Title: "done one", Session: mustEnded(t, state.Commented)},
		{Number: 2, Title: "fresh"},
		{Number: 3, Title: "working", Session: state.Running()},
		{Number: 4, Title: "in review", Session: mustEnded(t, state.PRsOpened),
			SubIssues: []state.SubIssue{{Number: 9, ClosedBy: &state.PR{State: state.PROpen}}}},
	}
}

// load runs Init and feeds the result back, like the Bubble Tea runtime.
func load(t *testing.T, m Model) Model {
	t.Helper()
	next, _ := m.Update(m.Init()())
	return next.(Model)
}

func press(m Model, key string) (Model, tea.Cmd) {
	code := rune(key[0])
	next, cmd := m.Update(tea.KeyPressMsg{Code: code, Text: key})
	return next.(Model), cmd
}

func listOf(is []state.Issue, err error) Lister {
	return func(context.Context) ([]state.Issue, error) { return is, err }
}

func TestSectionsAreShownInOrder(t *testing.T) {
	m := load(t, New(listOf(issuesAllSections(t), nil)))
	got := strip(m.render())
	want := []string{"In review (1)", "in review", "Not started (1)", "fresh", "In progress (1)", "working", "Done (1)", "done one"}
	last := -1
	for _, w := range want {
		i := strings.Index(got, w)
		if i <= last {
			t.Fatalf("%q not after the previous one in:\n%s", w, got)
		}
		last = i
	}
}

func TestEmptySectionHasNoHeader(t *testing.T) {
	m := load(t, New(listOf([]state.Issue{{Number: 1, Title: "x"}}, nil)))
	if got := strip(m.render()); strings.Contains(got, "Done") || !strings.Contains(got, "Not started (1)") {
		t.Errorf("unexpected screen:\n%s", got)
	}
}

func TestJAndKMoveAcrossSections(t *testing.T) {
	m := load(t, New(listOf(issuesAllSections(t), nil)))
	at := func() int { return m.issues[m.cursor].Number }
	if at() != 4 {
		t.Fatalf("starts at #%d, want #4 (first row of the screen)", at())
	}
	for _, want := range []int{2, 3, 1, 1} { // Not started, In progress, Done, stays at the end
		m, _ = press(m, "j")
		if at() != want {
			t.Fatalf("after j at #%d, want #%d", at(), want)
		}
	}
	for _, want := range []int{3, 2, 4, 4} {
		m, _ = press(m, "k")
		if at() != want {
			t.Fatalf("after k at #%d, want #%d", at(), want)
		}
	}
}

func TestCursorMarkIsOnTheCurrentRowOnly(t *testing.T) {
	m := load(t, New(listOf(issuesAllSections(t), nil)))
	m, _ = press(m, "j")
	var marked []string
	for _, l := range strings.Split(strip(m.render()), "\n") {
		if strings.Contains(l, cursorMark) {
			marked = append(marked, l)
		}
	}
	if len(marked) != 1 || !strings.Contains(marked[0], "fresh") {
		t.Errorf("marked rows = %q", marked)
	}
}

func TestQQuits(t *testing.T) {
	m := load(t, New(listOf(nil, nil)))
	_, cmd := press(m, "q")
	if cmd == nil {
		t.Fatal("q returned no command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Errorf("q did not quit")
	}
}

func TestReloadKeepsTheCursorOnTheSameIssueAndReportsTheResult(t *testing.T) {
	is := issuesAllSections(t)
	m := load(t, New(func(context.Context) ([]state.Issue, error) { return is, nil }))
	m, _ = press(m, "j") // #2
	m, cmd := press(m, "r")
	if !strings.Contains(m.msg, "reloading") {
		t.Errorf("msg while reloading = %q", m.msg)
	}
	is = append([]state.Issue{{Number: 5, Title: "new", Session: state.Queued()}}, is...)
	next, _ := m.Update(cmd())
	m = next.(Model)
	if got := m.issues[m.cursor].Number; got != 2 {
		t.Errorf("cursor on #%d after reload, want #2", got)
	}
	if !strings.Contains(m.msg, "reloaded: 5 issues") {
		t.Errorf("msg = %q", m.msg)
	}
}

func TestReadErrorKeepsTheIssuesItGotAndShowsOneLine(t *testing.T) {
	err := errors.New("issue #1: broken\x1b[31m\nrecord")
	m := load(t, New(listOf(issuesAllSections(t)[:2], err)))
	if len(m.issues) != 2 {
		t.Errorf("issues = %d, want 2", len(m.issues))
	}
	if strings.ContainsAny(m.msg, "\x1b\n") || !strings.Contains(m.msg, "broken") {
		t.Errorf("msg = %q", m.msg)
	}
}

func TestSmallWindowKeepsTheCursorInView(t *testing.T) {
	var is []state.Issue
	for i := 1; i <= 20; i++ {
		is = append(is, state.Issue{Number: i, Title: "t"})
	}
	m := load(t, New(listOf(is, nil)))
	next, _ := m.Update(tea.WindowSizeMsg{Width: 50, Height: 5})
	m = next.(Model)
	for range 12 {
		m, _ = press(m, "j")
	}
	lines := strings.Split(strip(m.render()), "\n")
	if len(lines) != 5 {
		t.Fatalf("%d lines, want 5", len(lines))
	}
	if !strings.Contains(strings.Join(lines, "\n"), cursorMark) {
		t.Errorf("cursor out of view:\n%s", strings.Join(lines, "\n"))
	}
}
