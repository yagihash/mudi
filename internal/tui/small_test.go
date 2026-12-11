package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yagihash/mudi/internal/state"
)

func checkFits(t *testing.T, m Model, w, h int, what string) {
	t.Helper()
	screen := m.View().Content
	lines := strings.Split(screen, "\n")
	if len(lines) > h {
		t.Errorf("%s %dx%d: %d lines:\n%s", what, w, h, len(lines), strip(screen))
	}
	for _, l := range lines {
		if ansi.StringWidth(l) > w {
			t.Errorf("%s %dx%d: line wider than the terminal: %q", what, w, h, strip(l))
		}
	}
	last := lines[len(lines)-1]
	if _, y := margins(w, h); y > 0 {
		last = lines[len(lines)-1-y]
	}
	if h >= 1 && !strings.HasPrefix(strings.TrimSpace(strip(last)), "enter") {
		t.Errorf("%s %dx%d: the key line is not last: %q", what, w, h, strip(lines[len(lines)-1]))
	}
}

func TestEveryStateFitsEveryTerminalSize(t *testing.T) {
	q, err := state.NeedsInput("which?")
	if err != nil {
		t.Fatal(err)
	}
	var subs []state.SubIssue
	for i := 1; i <= 6; i++ {
		subs = append(subs, state.SubIssue{Number: 100 + i, ClosedBy: &state.PR{
			URL: fmt.Sprintf("https://github.com/o/r/pull/%d", i), State: state.PROpen}})
	}
	is := append(issuesAllSections(t), state.Issue{Number: 8, Session: q, SubIssues: subs,
		Title: strings.Repeat("long title ", 20)})
	for _, w := range []int{30, 60, 120} {
		for h := 1; h <= 14; h++ {
			m := rawSized(load(t, newTest(listOf(is, nil))), w, h)
			checkFits(t, m, w, h, "list")
			for range 5 {
				m, _ = press(m, "j")
				checkFits(t, m, w, h, "scrolled list")
			}
			m, _ = press(m, "r")
			checkFits(t, m, w, h, "reloading")

			f := &fakeActions{err: fmt.Errorf("%s", strings.Repeat("boom ", 30))}
			a := rawSized(load(t, New(listOf(is, nil), Options{Actions: f, MaxSessions: 3})), w, h)
			for range 4 {
				a, _ = press(a, "j")
			}
			a, _ = special(a, tea.KeyEnter) // #8 asks: the input opens
			a = typeText(a, "x")
			a, cmd := special(a, tea.KeyEnter)
			a = settleModel(a, cmd) // the send fails and the input reopens with its error
			checkFits(t, a, w, h, "input with an error")
		}
	}
}

func TestSectionHeaderStaysWithTheCursorOnAnyFirstRow(t *testing.T) {
	var is []state.Issue
	for i := 1; i <= 3; i++ {
		is = append(is, state.Issue{Number: i, Title: fmt.Sprintf("fresh%d", i)})
	}
	for i := 4; i <= 6; i++ {
		is = append(is, state.Issue{Number: i, Title: fmt.Sprintf("busy%d", i), Session: state.Running()})
	}
	for h := 5; h <= 9; h++ { // 2 to 6 lines of list
		m := sized(load(t, newTest(listOf(is, nil))), 80, h)
		for i := range is {
			got := strip(m.render())
			if i == 3 && !strings.Contains(got, "In progress 3") {
				t.Errorf("height %d: first row of a section without its header:\n%s", h, got)
			}
			if !strings.Contains(got, cursorMark) {
				t.Errorf("height %d: cursor out of view:\n%s", h, got)
			}
			m, _ = press(m, "j")
		}
	}
}

func TestLongErrorOfAFailedSendIsReadableOnANarrowTerminal(t *testing.T) {
	f := &fakeActions{err: fmt.Errorf("the quick brown fox jumps over the lazy dog and then keeps running to the very end")}
	m := sized(moveTo(newActing(t, f), 4), 30, 20)
	m, _ = special(m, tea.KeyEnter)
	m = typeText(m, "a")
	m, cmd := special(m, tea.KeyEnter)
	m = settleModel(m, cmd)
	got := strip(m.render())
	if flat := strings.Join(strings.Fields(got), " "); !strings.Contains(flat, "keeps running to the very end") {
		t.Errorf("the end of the error is lost:\n%s", got)
	}
	lines := strings.Split(got, "\n")
	if len(lines) != 20 || !strings.Contains(lines[19], "quit") && !strings.Contains(lines[19], "cancel") {
		t.Errorf("%d lines, last %q", len(lines), lines[len(lines)-1])
	}
}

func TestTruncateCutsBetweenGraphemeClusters(t *testing.T) {
	cases := []string{
		"ab❤️cd❤️❤️❤️ef",
		"a👨‍👩‍👧b👨‍👩‍👧c👨‍👩‍👧d",
		"日本語のタイトルです👍🏽ok",
		"ééééé",
	}
	for _, s := range cases {
		for w := 1; w <= ansi.StringWidth(s)+1; w++ {
			got := truncate(s, w)
			if ansi.StringWidth(got) > w {
				t.Errorf("truncate(%q, %d) = %q is %d wide", s, w, got, ansi.StringWidth(got))
			}
			if !utf8.ValidString(got) || strings.HasSuffix(strings.TrimSuffix(got, ellipsis), "‍") {
				t.Errorf("truncate(%q, %d) = %q splits a cluster", s, w, got)
			}
			body := strings.TrimSuffix(got, ellipsis)
			if !strings.HasPrefix(s, body) {
				t.Errorf("truncate(%q, %d) = %q is not a prefix", s, w, got)
			}
			if next := strings.TrimPrefix(s, body); body != s && len(next) > 0 {
				// the cut is at a cluster boundary: the rest starts a new cluster
				if first := []rune(next)[0]; first == '‍' || first == '️' || first == '́' || first == '\U0001F3FD' {
					t.Errorf("truncate(%q, %d) = %q cut inside a cluster", s, w, got)
				}
			}
		}
	}
	long := strings.Repeat("❤️", 200000)
	if got := truncate(long, 10); ansi.StringWidth(got) > 10 {
		t.Errorf("long: %d wide", ansi.StringWidth(got))
	}
}

func TestReloadAfterAnOperationKeepsBothMessages(t *testing.T) {
	f := &fakeActions{}
	m := moveTo(newActing(t, f), 2)
	m, cmd := startFromList(t, m, "")
	next, read := m.Update(cmd()) // the operation ends; its read is running
	m = next.(Model)
	m, _ = press(m, "r") // r while that read runs
	if got := strip(m.render()); !strings.Contains(got, "Started a session for #2") || !strings.Contains(got, "reloading…") {
		t.Errorf("while reloading:\n%s", got)
	}
	m = settleModel(m, read)
	got := strip(m.render())
	if !strings.Contains(got, "Started a session for #2") || !strings.Contains(got, "reloaded: 6 issues") {
		t.Errorf("after the reload:\n%s", got)
	}
	m, cmd = press(m, "r")
	m = settleModel(m, cmd)
	if got := strip(m.render()); strings.Count(got, "reloaded") != 1 || !strings.Contains(got, "Started a session for #2") {
		t.Errorf("a second reload:\n%s", got)
	}
}

// The reload's words follow a failed operation's message in the plain color:
// only the operation's own words are the attention color.
func TestReloadAfterAFailedOperationIsNotPaintedAsAttention(t *testing.T) {
	f := &fakeActions{err: errors.New("boom")}
	m := moveTo(newActing(t, f), 5) // a failed session: enter retries it at once
	m, cmd := special(m, tea.KeyEnter)
	next, read := m.Update(cmd()) // the operation fails; its read is running
	m = next.(Model)
	m = settleModel(m, read)
	m, cmd = press(m, "r")
	m = settleModel(m, cmd)
	raw := m.render()
	const attention, muted = "38;5;220", "38;5;244"
	i := strings.Index(raw, "boom")
	j := strings.Index(raw, "reloaded: ")
	if i < 0 || j < 0 {
		t.Fatalf("screen lacks the failure or the reload:\n%s", raw)
	}
	if !strings.Contains(raw[:i], attention) {
		t.Errorf("the failure is not in the attention color:\n%q", raw)
	}
	// The color that is in effect where the reload's words start is the last
	// one set before them.
	before := raw[:j]
	if k := strings.LastIndex(before, "\x1b["); k < 0 || !strings.Contains(before[k:], muted) {
		t.Errorf("the reload is not in the muted color:\n%q", raw)
	}
}
