package tui

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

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
	want := []string{"In review 1", "in review", "Not started 1", "fresh", "In progress 1", "working", "Done 1", "done one"}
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
	if got := strip(m.render()); strings.Contains(got, "Done") || !strings.Contains(got, "Not started 1") {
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
	next, _ := m.Update(insideMargin(50, 5))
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
	next, _ := m.Update(insideMargin(w, h))
	return strings.Split(strip(next.(Model).render()), "\n")
}

func TestKeyLineIsOnTheLastLineAndEnterFollowsTheSelectedIssue(t *testing.T) {
	m := load(t, newTest(listOf(issuesAllSections(t), nil)))
	cases := []struct { // cursor order: #4 in review, #2 not started, #3 running, #1 done
		moves int
		enter string
	}{{0, "enter request fix"}, {1, "enter start"}, {1, "enter —"}, {1, "enter restart"}}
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
		for _, k := range []string{"o open", "p PRs", "tab", "j/k", "r reload", "q quit"} {
			if !strings.Contains(keys, k) {
				t.Errorf("key line lacks %q: %q", k, keys)
			}
		}
	}
}

func TestEnterLabelOfARejectedPlanIsEmpty(t *testing.T) {
	is := []state.Issue{{Number: 1, Title: "a", Session: mustEnded(t, state.Rejected)}}
	m := load(t, newTest(listOf(is, nil)))
	if k := strip(m.keyLine()); !strings.HasPrefix(k, "enter —") {
		t.Errorf("%q", k)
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

// The sessions of issues that are not listed take slots like the others, so
// the top line counts them and names their issues. A read without a
// list says nothing about them, so what was found before stays; one with a list
// and an error does.
func TestTopLineCountsAndNamesTheSessionsOfUnlistedIssues(t *testing.T) {
	is := []state.Issue{{Number: 1, Title: "a", Session: state.Running()}, {Number: 3, Title: "c", Session: state.Queued()}}
	var found Unlisted
	var failing error
	var asked [][]state.Issue
	opts := Options{MaxSessions: 3, Unlisted: func(listed []state.Issue) (Unlisted, error) {
		asked = append(asked, listed)
		return found, nil
	}}
	list := func(context.Context) ([]state.Issue, error) { return is, failing }

	m := load(t, New(list, opts))
	if top := screenOf(m, 100, 10)[0]; !strings.HasSuffix(top, "1/3 running, 1 queued") {
		t.Errorf("top line with every session listed: %q", top)
	}
	if len(asked) != 1 || len(asked[0]) != 2 {
		t.Fatalf("asked with %v, want once with the two listed issues", asked)
	}

	reload := func(m Model) Model {
		t.Helper()
		m, cmd := press(m, "r")
		return settleModel(m, cmd)
	}
	found = Unlisted{Running: []int{7, 9}, Queued: []int{12}}
	m = reload(m)
	if top := screenOf(m, 100, 10)[0]; !strings.HasSuffix(top, "3/3 running, 2 queued  not listed: #7, #9, #12") {
		t.Errorf("top line: %q", top)
	}

	found = Unlisted{Running: []int{7, 9}, Queued: []int{12, 15, 16}}
	m = reload(m)
	if top := screenOf(m, 100, 10)[0]; !strings.HasSuffix(top, "3/3 running, 4 queued  not listed: #7, #9, #12, +2") {
		t.Errorf("top line with many: %q", top)
	}

	failing, found = &NoListError{Err: errors.New("boom")}, Unlisted{}
	n := len(asked)
	m = reload(m)
	if top := screenOf(m, 100, 10)[0]; len(asked) != n || !strings.Contains(top, "not listed: #7, #9, #12, +2") {
		t.Errorf("after a read without a list: asked %d more times, top line %q", len(asked)-n, top)
	}

	failing = errors.New("issue #9: left out")
	m = reload(m)
	if top := screenOf(m, 100, 10)[0]; !strings.HasSuffix(top, "1/3 running, 1 queued") {
		t.Errorf("top line when they are gone: %q", top)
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

// reads counts the reads a Lister was asked for, and whether the user asked
// for it with r.
type reads struct {
	n       int
	refresh []bool
}

func (r *reads) lister(is []state.Issue) Lister {
	return func(ctx context.Context) ([]state.Issue, error) {
		r.n++
		r.refresh = append(r.refresh, Refresh(ctx))
		return is, nil
	}
}

func TestPeriodicReadsFollowEachOtherWithoutOverlap(t *testing.T) {
	var r reads
	m := New(r.lister([]state.Issue{{Number: 1, Title: "x"}}), Options{Interval: time.Hour})
	// The first read is running; a timer alone starts none while it runs.
	next, cmd := m.Update(tickMsg{})
	m = next.(Model)
	if cmd != nil {
		t.Fatal("a periodic read started while the first one runs")
	}
	// It ends: the timer for the next one is set (once).
	next, cmd = m.Update(m.Init()())
	m = next.(Model)
	if cmd == nil || r.n != 1 {
		t.Fatalf("after the first read: cmd = %v, reads = %d", cmd != nil, r.n)
	}
	// The timer fires: one read starts.
	next, cmd = m.Update(tickMsg{})
	m = next.(Model)
	if cmd == nil {
		t.Fatal("the timer did not start a read")
	}
	// Another timer (or r) while it runs starts nothing now.
	next, c2 := m.Update(tickMsg{})
	m = next.(Model)
	if c2 != nil {
		t.Error("a second read started while one runs")
	}
	m, c3 := press(m, "r")
	if c3 != nil {
		t.Error("r started a read while one runs")
	}
	// The running one ends; the read r asked for follows, and it is the
	// user's (refresh).
	next, cmd = m.Update(cmd())
	m = next.(Model)
	if cmd == nil {
		t.Fatal("the read asked for with r was dropped")
	}
	next, _ = m.Update(cmd())
	if r.n != 3 || r.refresh[2] != true || r.refresh[1] != false {
		t.Errorf("reads = %d, refresh = %v", r.n, r.refresh)
	}
}

func TestNoIntervalMeansNoTimer(t *testing.T) {
	var r reads
	m := New(r.lister(nil), Options{})
	_, cmd := m.Update(m.Init()())
	if cmd != nil {
		t.Error("a timer was set without an Interval")
	}
}

func TestAPeriodicReadKeepsTheUsersMessageButClearsAFailedReads(t *testing.T) {
	m := load(t, newTest(listOf(nil, nil)))
	m.msg, m.msgTone = "Sent the answer for #1.", toneMuted
	next, _ := m.Update(loadedMsg{kind: loadPeriodic})
	m = next.(Model)
	if m.msg != "Sent the answer for #1." {
		t.Errorf("msg = %q", m.msg)
	}
	next, _ = m.Update(loadedMsg{kind: loadPeriodic, err: errors.New("boom")})
	m = next.(Model)
	if !strings.Contains(m.msg, "could not read") {
		t.Fatalf("msg = %q", m.msg)
	}
	next, _ = m.Update(loadedMsg{kind: loadPeriodic})
	if got := next.(Model).msg; got != "" {
		t.Errorf("msg after a good read = %q, want it cleared", got)
	}
}

func mustWaiting(t *testing.T, o state.Outcome, what string) state.Session {
	t.Helper()
	s, err := state.EndedWaiting(o, what)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// On hold is shown right under In review, and enter requests a fix there.
func TestOnHoldIsUnderInReviewAndEnterRequestsAFix(t *testing.T) {
	is := []state.Issue{
		{Number: 1, Title: "fresh"},
		{Number: 2, Title: "waits", Session: mustWaiting(t, state.Commented, "the release")},
		{Number: 3, Title: "in review", Session: mustEnded(t, state.PRsOpened),
			SubIssues: []state.SubIssue{{Number: 9, ClosedBy: &state.PR{State: state.PROpen}}}},
	}
	m := load(t, newTest(listOf(is, nil)))
	got := strip(m.render())
	last := -1
	for _, w := range []string{"In review 1", "in review", "On hold 1", "waits", "Not started 1", "fresh"} {
		i := strings.Index(got, w)
		if i <= last {
			t.Fatalf("%q not after the previous one in:\n%s", w, got)
		}
		last = i
	}
	m, _ = press(m, "j") // #3 in review → #2 on hold
	if k := strip(m.keyLine()); !strings.HasPrefix(k, "enter request fix") {
		t.Errorf("%q", k)
	}
}

// The right side says why an issue with no pull request in the list is in
// review: the pull requests its session reported, as text (claude wrote
// them), and what to do. Nothing when a sub-issue leads to its pull requests.
func TestRightSideNamesPullRequestsWithoutASubIssue(t *testing.T) {
	reporting := func(urls ...string) state.Session {
		s, err := state.EndedReporting(state.PRsOpened, "", urls)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	var many []string
	for i := 1; i <= 7; i++ {
		many = append(many, "https://github.com/o/app/pull/"+strconv.Itoa(i))
	}
	is := []state.Issue{
		{Number: 2, Title: "unlinked", Session: reporting("https://github.com/o/app/pull/7\x1b]8;;https://evil.example\x1b\\")},
		{Number: 3, Title: "many", Session: reporting(many...)},
		{Number: 4, Title: "linked", Session: reporting("https://github.com/o/app/pull/9"),
			SubIssues: []state.SubIssue{{Number: 9, ClosedBy: &state.PR{URL: "https://github.com/o/app/pull/9", State: state.PROpen}}}},
	}
	m := load(t, newTest(listOf(is, nil)))
	if got := state.SectionOf(is[0]); got != state.InReview {
		t.Fatalf("section = %v, want in review", got)
	}
	raw := strings.Join(m.rightLines(70, 0, false), "\n")
	if strings.Contains(raw, "\x1b]8;;") {
		t.Errorf("a reported URL became a link:\n%q", raw)
	}
	r := strip(raw)
	if !strings.Contains(r, "Pull requests without a sub-issue") || !strings.Contains(r, "  https://github.com/o/app/pull/7") {
		t.Errorf("lacks the reported pull request:\n%s", r)
	}
	if strings.Index(r, "without a sub-issue") > strings.Index(r, "Session log") {
		t.Errorf("not above the tabs:\n%s", r)
	}
	m, _ = press(m, "j")
	r = strip(strings.Join(m.rightLines(70, 0, false), "\n"))
	if !strings.Contains(r, "pull/5\n  and 2 more") || strings.Contains(r, "pull/6") {
		t.Errorf("a long list is not cut:\n%s", r)
	}
	m, _ = press(m, "j")
	if r := strip(strings.Join(m.rightLines(70, 0, false), "\n")); strings.Contains(r, "without a sub-issue") {
		t.Errorf("says it of a pull request a sub-issue leads to:\n%s", r)
	}
}

// The right side shows what the session waits for, under the title; nothing
// when it said nothing.
func TestRightSideShowsWaitingFor(t *testing.T) {
	is := []state.Issue{
		{Number: 2, Title: "waits", Session: mustWaiting(t, state.Commented, "the release of\nv2 \x1b[31m")},
		{Number: 3, Title: "says nothing", Session: mustEnded(t, state.Commented),
			SubIssues: []state.SubIssue{{Number: 9}}},
	}
	m := load(t, newTest(listOf(is, nil)))
	r := strip(strings.Join(m.rightLines(60, 0, false), "\n"))
	if !strings.Contains(r, "Waiting for\n  the release of v2 [31m") {
		t.Errorf("lacks what it waits for:\n%q", r)
	}
	if strings.Index(r, "Waiting for") > strings.Index(r, "Session log") {
		t.Errorf("waiting for is not above the tabs:\n%s", r)
	}
	m, _ = press(m, "j")
	if r := strip(strings.Join(m.rightLines(60, 0, false), "\n")); strings.Contains(r, "Waiting for") {
		t.Errorf("shows waiting for without one:\n%s", r)
	}
}

// The error of a read comes after the message of an operation, and goes alone
// when a read works again.
func TestAReadErrorDoesNotTakeTheMessageOfAnOperation(t *testing.T) {
	var failing error
	f := &fakeActions{}
	list := func(context.Context) ([]state.Issue, error) {
		return []state.Issue{{Number: 1, Title: "a", Session: state.Running()}}, failing
	}
	for _, err := range []error{errors.New("boom"), &NoListError{Err: errors.New("boom")}} {
		failing = nil
		m := load(t, New(list, Options{MaxSessions: 3, Actions: f}))
		m.msg = "Started a session for #1."
		m.op = m.msg
		failing = err
		for _, kind := range []loadKind{loadAfterAction, loadPeriodic, loadManual} {
			m = settleModel(m, m.read(kind))
			if want := m.op + opSep + "could not read: " + oneLine(err.Error()); m.msg != want {
				t.Errorf("message = %q, want %q", m.msg, want)
			}
		}
		failing = nil
		if m = settleModel(m, m.read(loadPeriodic)); m.msg != m.op {
			t.Errorf("message = %q, want the operation's alone", m.msg)
		}
	}
}
