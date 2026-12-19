package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
)

func stopIssues(t *testing.T) []state.Issue {
	return []state.Issue{
		{Number: 2, Title: "fresh"},
		{Number: 6, Title: "running", Session: state.Running()},
		{Number: 7, Title: "queued", Session: state.Queued()},
		{Number: 8, Title: "stopped", Body: "the body", Session: mustEnded(t, state.Stopped)},
		{Number: 4, Title: "review", Session: mustEnded(t, state.PRsOpened),
			SubIssues: []state.SubIssue{{Number: 9, ClosedBy: &state.PR{State: state.PROpen}}}},
	}
}

func newStopping(t *testing.T, f *fakeActions) Model {
	m := load(t, New(listOf(stopIssues(t), nil), Options{MaxSessions: 3, Actions: f}))
	next, _ := m.Update(insideMargin(120, 16))
	return next.(Model)
}

func lastLine(m Model) string {
	lines := strings.Split(strip(m.render()), "\n")
	return lines[len(lines)-1]
}

// s on a running or queued session asks on the message line; y stops it.
func TestStopAsksAndYStops(t *testing.T) {
	for _, n := range []int{6, 7} {
		f := &fakeActions{}
		m := moveTo(newStopping(t, f), n)
		m, cmd := press(m, "s")
		if cmd != nil || m.confirmScreen() == nil || len(f.calls) != 0 {
			t.Fatalf("#%d: after s: confirm = %v, calls = %q", n, m.confirmScreen(), f.calls)
		}
		got := strip(m.render())
		if want := "Stop the session for #" + string(rune('0'+n)) + "? (y/n)"; !strings.Contains(got, want) {
			t.Errorf("#%d: screen lacks %q:\n%s", n, want, got)
		}
		if k := lastLine(m); !strings.HasPrefix(k, "y stop") {
			t.Errorf("#%d: key line = %q", n, k)
		}
		m, cmd = press(m, "y")
		if cmd == nil || !m.busy || m.confirmScreen() != nil {
			t.Fatalf("#%d: y did not stop: busy = %v", n, m.busy)
		}
		m = settle(t, m, cmd)
		if want := []string{"Stop(" + string(rune('0'+n)) + ")"}; strings.Join(f.calls, ",") != strings.Join(want, ",") {
			t.Errorf("#%d: calls = %q, want %q", n, f.calls, want)
		}
		if got := strip(m.render()); !strings.Contains(got, "Stopped the session for #") {
			t.Errorf("#%d: no message:\n%s", n, got)
		}
	}
}

// Any key but y leaves the question without stopping, and is not taken as
// a key of the list.
func TestStopOtherKeyCancels(t *testing.T) {
	for _, k := range []string{"n", "j", "q"} {
		f := &fakeActions{}
		m := moveTo(newStopping(t, f), 6)
		m, _ = press(m, "s")
		m, cmd := press(m, k)
		if cmd != nil || m.confirmScreen() != nil || len(f.calls) != 0 {
			t.Errorf("%q: confirm = %v, cmd = %v, calls = %q", k, m.confirmScreen(), cmd, f.calls)
		}
		if m.issues[m.cursor].Number != 6 {
			t.Errorf("%q moved the cursor to #%d", k, m.issues[m.cursor].Number)
		}
	}
	f := &fakeActions{}
	m := moveTo(newStopping(t, f), 6)
	m, _ = press(m, "s")
	m, _ = special(m, tea.KeyEscape)
	if m.confirmScreen() != nil || len(f.calls) != 0 {
		t.Errorf("esc: confirm = %v, calls = %q", m.confirmScreen(), f.calls)
	}
}

// s does nothing on an issue whose session neither runs nor waits.
func TestStopDoesNothingOnWhatIsNotRunningOrQueued(t *testing.T) {
	for _, n := range []int{2, 8, 4} {
		f := &fakeActions{}
		m := moveTo(newStopping(t, f), n)
		m, cmd := press(m, "s")
		if cmd != nil || m.screen != nil || len(f.calls) != 0 {
			t.Errorf("#%d: screen = %v, calls = %q", n, m.screen, f.calls)
		}
	}
}

// While an input is open, s is a letter of the text.
func TestStopKeyIsTextInAnInput(t *testing.T) {
	f := &fakeActions{}
	m := moveTo(newStopping(t, f), 4)
	m, _ = special(m, tea.KeyEnter) // the fix request input
	if m.listInput() == nil {
		t.Fatal("no input")
	}
	m = typeText(m, "fix tests")
	if got := string(m.listInput().text); got != "fix tests" || m.confirmScreen() != nil {
		t.Errorf("input = %q, confirm = %v", got, m.confirmScreen())
	}

	m = moveTo(newStopping(t, f), 8)
	m, _ = special(m, tea.KeyEnter) // the continue screen
	if m.composeScreen() == nil {
		t.Fatal("no compose screen")
	}
	m = typeText(m, "stop here")
	if got := string(m.composeScreen().input.text); got != "stop here" {
		t.Errorf("compose input = %q", got)
	}
	if len(f.calls) != 0 {
		t.Errorf("calls = %q", f.calls)
	}
}

// A failed stop says why.
func TestStopFailureIsShown(t *testing.T) {
	f := &fakeActions{err: errors.New("the session ended before it could be stopped")}
	m := moveTo(newStopping(t, f), 6)
	m, _ = press(m, "s")
	m, cmd := press(m, "y")
	m = settle(t, m, cmd)
	if got := strip(m.render()); !strings.Contains(got, "Could not stop the session for #6: the session ended") {
		t.Errorf("no error:\n%s", got)
	}
}

// A read that says the session ended closes the question.
func TestStopQuestionClosesWhenTheSessionEnds(t *testing.T) {
	f := &fakeActions{}
	m := moveTo(newStopping(t, f), 6)
	m, _ = press(m, "s")
	m, _ = update(m, loadedMsg{issues: []state.Issue{{Number: 6, Title: "running", Session: mustEnded(t, state.Commented)}}, kind: loadPeriodic})
	if m.confirmScreen() != nil {
		t.Error("the question stayed after the session ended")
	}
	m = moveTo(newStopping(t, f), 6)
	m, _ = press(m, "s")
	m, _ = update(m, loadedMsg{issues: stopIssues(t), kind: loadPeriodic})
	if m.confirmScreen() == nil {
		t.Error("a read that changed nothing closed the question")
	}
}

// The key line shows s in bold only where it works, at the same place.
func TestStopKeyOnTheKeyLine(t *testing.T) {
	m := newStopping(t, &fakeActions{})
	col := -1
	for _, n := range []int{4, 2, 6, 7, 8} { // screen order: moveTo only goes down
		m = moveTo(m, n)
		k := lastLine(m)
		i := strings.Index(k, "s stop")
		if i < 0 {
			t.Fatalf("#%d: key line lacks s stop: %q", n, k)
		}
		c := lipgloss.Width(k[:i]) // columns, not bytes: "—" is one column
		if col >= 0 && c != col {
			t.Errorf("#%d: s stop at %d, want %d", n, c, col)
		}
		col = c
		bold := strings.Contains(m.stopKey(), key("s"))
		if want := n == 6 || n == 7; bold != want {
			t.Errorf("#%d: s is bold = %v, want %v", n, bold, want)
		}
	}
}

// enter on a stopped session opens the continue screen; what is typed is sent
// to Continue, and nothing is sent for an empty text.
func TestEnterOnAStoppedSessionContinuesIt(t *testing.T) {
	f := &fakeActions{}
	m := moveTo(newStopping(t, f), 8)
	if k := lastLine(m); !strings.HasPrefix(k, "enter continue") {
		t.Errorf("key line = %q", k)
	}
	m, cmd := special(m, tea.KeyEnter)
	if cmd != nil || m.composeScreen() == nil || m.composeScreen().action != state.ActionContinue {
		t.Fatalf("compose = %+v", m.composeScreen())
	}
	got := strip(m.render())
	for _, w := range []string{"Continue", "What should Claude do next?", "the body", "enter send"} {
		if !strings.Contains(got, w) {
			t.Errorf("continue screen lacks %q:\n%s", w, got)
		}
	}
	m, cmd = special(m, tea.KeyEnter)
	if cmd != nil || m.composeScreen() == nil || len(f.calls) != 0 {
		t.Fatalf("an empty text was sent: calls = %q", f.calls)
	}
	m = typeText(m, "only the docs")
	m, cmd = special(m, tea.KeyEnter)
	if m.composeScreen() != nil || cmd == nil {
		t.Fatal("enter did not send")
	}
	m = settle(t, m, cmd)
	if want := `Continue(8,"only the docs")`; strings.Join(f.calls, ",") != want {
		t.Errorf("calls = %q, want %q", f.calls, want)
	}
	if got := strip(m.render()); !strings.Contains(got, "Continuing the session for #8.") {
		t.Errorf("no message:\n%s", got)
	}
}

// A continue that fails opens the screen again with the text and the error.
func TestContinueFailureReopensTheScreen(t *testing.T) {
	f := &fakeActions{err: errors.New("boom")}
	m := moveTo(newStopping(t, f), 8)
	m, _ = special(m, tea.KeyEnter)
	m = typeText(m, "next")
	m, cmd := special(m, tea.KeyEnter)
	next, _ := m.Update(cmd())
	m = next.(Model)
	if v := m.composeScreen(); v == nil || string(v.input.text) != "next" || !strings.Contains(v.input.err, "Could not continue the session for #8: boom") {
		t.Errorf("compose = %+v", v)
	}
}
