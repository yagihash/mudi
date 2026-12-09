package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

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

func newTest(l Lister) Model { return New(l, Options{MaxSessions: 3}) }

func listOf(is []state.Issue, err error) Lister {
	return func(context.Context) ([]state.Issue, error) { return is, err }
}

func TestSectionsAreShownInOrder(t *testing.T) {
	m := load(t, newTest(listOf(issuesAllSections(t), nil)))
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
	m := load(t, newTest(listOf([]state.Issue{{Number: 1, Title: "x"}}, nil)))
	if got := strip(m.render()); strings.Contains(got, "Done") || !strings.Contains(got, "Not started (1)") {
		t.Errorf("unexpected screen:\n%s", got)
	}
}

func TestJAndKMoveAcrossSections(t *testing.T) {
	m := load(t, newTest(listOf(issuesAllSections(t), nil)))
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
	m := load(t, newTest(listOf(issuesAllSections(t), nil)))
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
	m := load(t, newTest(listOf(nil, nil)))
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
	m := load(t, newTest(func(context.Context) ([]state.Issue, error) { return is, nil }))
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
	m := load(t, newTest(listOf(issuesAllSections(t)[:2], err)))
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
	m := load(t, newTest(listOf(is, nil)))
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

func screenOf(m Model, w, h int) []string {
	next, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return strings.Split(strip(next.(Model).render()), "\n")
}

func TestKeyLineIsOnTheLastLineAndEnterFollowsTheSelectedIssue(t *testing.T) {
	m := load(t, newTest(listOf(issuesAllSections(t), nil)))
	cases := []struct { // cursor order: #4 in review, #2 not started, #3 running, #1 done
		moves int
		enter string
	}{{0, "enter request fix"}, {1, "enter start"}, {1, "enter —"}, {1, "enter —"}}
	var qCol int
	for i, c := range cases {
		for range c.moves {
			m, _ = press(m, "j")
		}
		lines := screenOf(m, 100, 12)
		if len(lines) != 12 {
			t.Fatalf("%d lines, want 12", len(lines))
		}
		keys := lines[len(lines)-1]
		if !strings.HasPrefix(keys, c.enter) {
			t.Errorf("case %d: key line %q, want prefix %q", i, keys, c.enter)
		}
		if col := colOf(keys, "o open"); i == 0 {
			qCol = col
		} else if col != qCol {
			t.Errorf("case %d: o is at %d, want %d (keys must not move)", i, col, qCol)
		}
		for _, k := range []string{"o open", "tab", "j/k", "r reload", "q quit"} {
			if !strings.Contains(keys, k) {
				t.Errorf("key line lacks %q: %q", k, keys)
			}
		}
	}
}

func TestEnterLabelsOfNeedsInputAndFailed(t *testing.T) {
	is := []state.Issue{
		{Number: 1, Title: "a", Session: mustNeedsInput(t)},
		{Number: 2, Title: "b", Session: mustEnded(t, state.Failed)},
	}
	m := load(t, newTest(listOf(is, nil)))
	if k := strip(m.keyLine()); !strings.HasPrefix(k, "enter answer") {
		t.Errorf("%q", k)
	}
	m, _ = press(m, "j")
	if k := strip(m.keyLine()); !strings.HasPrefix(k, "enter retry") {
		t.Errorf("%q", k)
	}
}

func TestTopLineShowsNeedsInputOnlyWhenThereIsOne(t *testing.T) {
	opts := Options{Query: "is:open assignee:@me", MaxSessions: 3}
	opts.Repo.Owner, opts.Repo.Name = "o", "r"
	is := []state.Issue{
		{Number: 1, Title: "a", Session: state.Running()},
		{Number: 2, Title: "b", Session: state.Running()},
		{Number: 3, Title: "c", Session: state.Queued()},
	}
	m := load(t, New(listOf(is, nil), opts))
	top := screenOf(m, 100, 10)[0]
	for _, w := range []string{"mudi", "o/r", "is:open assignee:@me", "2/3 running, 1 queued"} {
		if !strings.Contains(top, w) {
			t.Errorf("top line lacks %q: %q", w, top)
		}
	}
	if strings.Contains(top, "needs input") {
		t.Errorf("needs input shown at 0: %q", top)
	}
	if !strings.HasSuffix(top, "2/3 running, 1 queued") || lipgloss.Width(top) != 100 {
		t.Errorf("right side not at the right edge (%d): %q", lipgloss.Width(top), top)
	}

	is = append(is, state.Issue{Number: 4, Title: "d", Session: mustNeedsInput(t)})
	m = load(t, New(listOf(is, nil), opts))
	m2, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 10})
	raw := m2.(Model).topLine()
	if !strings.Contains(strip(raw), "1 needs input") {
		t.Errorf("top line lacks needs input: %q", strip(raw))
	}
	// yellow and bold
	i := strings.Index(raw, "1 needs input")
	if head := raw[:i]; !strings.Contains(head, "38;5;220") || !strings.Contains(head, "1;") {
		t.Errorf("needs input is not bold yellow: %q", head)
	}
}

func TestNothingOverflowsAtSmallSizes(t *testing.T) {
	is := issuesAllSections(t)
	is = append(is, state.Issue{Number: 5, Title: "needs", Session: mustNeedsInput(t)})
	m := load(t, newTest(listOf(is, nil)))
	for _, sz := range [][2]int{{10, 4}, {30, 6}, {60, 8}} {
		lines := screenOf(m, sz[0], sz[1])
		if len(lines) > sz[1] {
			t.Errorf("%v: %d lines", sz, len(lines))
		}
		for _, l := range lines {
			if lipgloss.Width(l) > sz[0] {
				t.Errorf("%v: line %d wide: %q", sz, lipgloss.Width(l), l)
			}
		}
	}
}

func TestMessageLineShowsTheResultOfReload(t *testing.T) {
	m := load(t, newTest(listOf(issuesAllSections(t), nil)))
	m, cmd := press(m, "r")
	next, _ := m.Update(cmd())
	lines := screenOf(next.(Model), 100, 12)
	if got := strings.TrimSpace(lines[len(lines)-2]); got != "reloaded: 4 issues" {
		t.Errorf("message line = %q", got)
	}
}
