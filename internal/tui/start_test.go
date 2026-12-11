package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/yagihash/mudi/internal/state"
)

// startModel is the list of one Not started issue (#47) with the body body,
// with the start screen of it open, on a w x h terminal.
func startModel(t *testing.T, body string, w, h int) Model {
	t.Helper()
	is := state.Issue{Number: 47, Title: "Add retry to the sync job", Body: body}
	m := New(listOf([]state.Issue{is}, nil), Options{MaxSessions: 3})
	m = sized(settleModel(m, m.Init()), w, h)
	return m.openStart(m.issues[0], state.ActionStart)
}

func numberedBody(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %02d\n\n", i)
	}
	return b.String()
}

func TestStartScreenEmpty(t *testing.T) {
	m := startModel(t, "Problem\nThe nightly sync stops.", 70, 14)
	lines := strings.Split(strip(m.render()), "\n")
	if len(lines) != 14 {
		t.Fatalf("%d lines, want 14", len(lines))
	}
	for i, want := range []string{
		"#47 Add retry to the sync job",
		"",
		"▎█ How should Claude handle it? Leave empty to go by the issue alone.",
		"",
		"─ Issue ──",
		"Problem",
		"The nightly sync stops.",
	} {
		if !strings.Contains(lines[i], want) {
			t.Errorf("line %d = %q, want it to contain %q", i, lines[i], want)
		}
	}
	if !strings.HasSuffix(lines[0], "Start") {
		t.Errorf("top line %q does not end with Start", lines[0])
	}
	if !strings.HasSuffix(lines[12], "1–2 of 2") {
		t.Errorf("range line %q", lines[12])
	}
	if got := lines[13]; got != "enter start  shift+enter new line  pgup/pgdn scroll  esc back" {
		t.Errorf("key line %q", got)
	}
}

func TestStartScreenShowsTheTypedPolicyAndWraps(t *testing.T) {
	m := startModel(t, "body", 30, 20)
	m = typeText(m, "Use the backoff in pkg/retry; do not write a new one.")
	got := strip(m.render())
	if !strings.Contains(got, "▎Use the backoff in pkg/retry") || !strings.Contains(got, "█") || strings.Contains(got, "How should") {
		t.Errorf("typed:\n%s", got)
	}
	for _, l := range strings.Split(got, "\n") {
		if w := len([]rune(l)); w > 30 {
			t.Errorf("line %q is wider than the screen", l)
		}
	}
}

func TestStartInputTakesLineBreaksAndGrowsWhileTheBodyShrinks(t *testing.T) {
	m := startModel(t, numberedBody(30), 60, 16)
	height := func(m Model) int { return len(strings.Split(m.render(), "\n")) }
	bodyLines := func(m Model) int { return strings.Count(strip(m.render()), "line 0") }
	m = typeText(m, "one")
	before := bodyLines(m)
	m, _ = update(m, tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	m = typeText(m, "two")
	m, _ = update(m, tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	m = typeText(m, "three")
	if got := string(m.start.input.text); got != "one\ntwo\nthree" {
		t.Fatalf("text = %q", got)
	}
	out := strip(m.render())
	for _, want := range []string{"▎one", "▎two", "▎three█"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if after := bodyLines(m); after != before-1 {
		t.Errorf("body lines %d -> %d, want one fewer (two more input lines take room for two body lines, one of which is blank)", before, after)
	}
	if h := height(m); h != 16 {
		t.Errorf("screen is %d lines, want 16", h)
	}
	// a tall input never pushes the screen past the terminal
	for i := 0; i < 40; i++ {
		m, _ = update(m, tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	}
	if h := height(m); h > 16 {
		t.Errorf("screen is %d lines, want at most 16", h)
	}
}

func TestStartPasteKeepsLineBreaks(t *testing.T) {
	m := startModel(t, "body", 60, 16)
	next, _ := m.Update(tea.PasteMsg{Content: "a\r\nb\rc"})
	m = next.(Model)
	if got := string(m.start.input.text); got != "a\nb\nc" {
		t.Errorf("text = %q", got)
	}
}

func TestStartScrollsTheBodyWithPgUpAndPgDn(t *testing.T) {
	m := startModel(t, numberedBody(30), 60, 14)
	rng := func(m Model) string {
		lines := strings.Split(strip(m.render()), "\n")
		return strings.TrimSpace(lines[len(lines)-2])
	}
	if got := rng(m); got != "1–7 of 59" {
		t.Fatalf("range = %q", got)
	}
	m, _ = special(m, tea.KeyPgDown)
	if got := rng(m); got != "7–13 of 59" {
		t.Errorf("after pgdown: %q", got)
	}
	m, _ = special(m, tea.KeyPgUp)
	if got := rng(m); got != "1–7 of 59" {
		t.Errorf("after pgup: %q", got)
	}
	for i := 0; i < 20; i++ {
		m, _ = special(m, tea.KeyPgDown)
	}
	if got := rng(m); got != "53–59 of 59" {
		t.Errorf("at the end: %q", got)
	}
	m, _ = press(m, "j")
	m, _ = press(m, "k")
	if got := string(m.start.input.text); got != "jk" {
		t.Errorf("j and k are text, got %q", got)
	}
}

func TestStartEscGoesBackWithoutStarting(t *testing.T) {
	f := &fakeActions{}
	is := state.Issue{Number: 47, Title: "t"}
	m := New(listOf([]state.Issue{is}, nil), Options{MaxSessions: 3, Actions: f})
	m = sized(settleModel(m, m.Init()), 60, 14)
	m = m.openStart(m.issues[0], state.ActionStart)
	m = typeText(m, "policy")
	m, cmd := special(m, tea.KeyEscape)
	if m.start != nil || cmd != nil || len(f.calls) != 0 {
		t.Errorf("start = %v, calls = %q", m.start, f.calls)
	}
}

func TestStartScreenClosesWhenTheIssueIsNoLongerStartable(t *testing.T) {
	m := startModel(t, "body", 60, 14)
	next, _ := m.Update(loadedMsg{issues: []state.Issue{{Number: 47, Title: "t", Session: state.Running()}}, kind: loadPeriodic})
	if next.(Model).start != nil {
		t.Error("the start screen stayed after the issue started running")
	}
	m = startModel(t, "body", 60, 14)
	next, _ = m.Update(loadedMsg{issues: []state.Issue{{Number: 47, Title: "new title", Body: "new"}}, kind: loadPeriodic})
	got := strip(next.(Model).render())
	if next.(Model).start == nil || !strings.Contains(got, "new title") || !strings.Contains(got, "new") {
		t.Errorf("the screen did not follow the read:\n%s", got)
	}
}

func update(m Model, msg tea.Msg) (Model, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}
