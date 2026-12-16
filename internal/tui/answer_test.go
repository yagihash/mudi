package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/yagihash/mudi/internal/state"
)

// answerModel is the list of one needs-input issue (#47) whose session asks
// question, with the answer screen of it opened by enter, on a w x h terminal.
func answerModel(t *testing.T, f *fakeActions, question string, w, h int) Model {
	t.Helper()
	s, err := state.NeedsInput(question)
	if err != nil {
		t.Fatal(err)
	}
	is := state.Issue{Number: 47, Title: "Add retry to the sync job", Session: s}
	m := New(listOf([]state.Issue{is}, nil), Options{MaxSessions: 3, Actions: f})
	m = sized(settleModel(m, m.Init()), w, h)
	m, cmd := special(m, tea.KeyEnter)
	if cmd != nil || m.composeScreen() == nil || m.composeScreen().action != state.ActionAnswer || m.listInput() != nil {
		t.Fatalf("enter on needs input did not open the answer screen: %v", m.screen)
	}
	return m
}

func numberedQuestion(n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("question line %02d", i+1)
	}
	return strings.Join(lines, "\n")
}

func TestAnswerScreenShowsTheQuestionUnderTheInput(t *testing.T) {
	m := answerModel(t, &fakeActions{}, "Which branch should I use?\n\nmain or develop?", 60, 14)
	lines := strings.Split(strip(m.render()), "\n")
	if len(lines) != 14 {
		t.Fatalf("%d lines, want 14:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	if !strings.HasPrefix(lines[0], "#47 Add retry to the sync job") || !strings.HasSuffix(lines[0], "Answer") {
		t.Errorf("top line = %q", lines[0])
	}
	if !strings.Contains(lines[2], "▎  Type your answer.") {
		t.Errorf("empty input = %q", lines[2])
	}
	if !strings.HasSuffix(lines[4], " Claude asks ──") || !strings.HasPrefix(lines[4], "──") {
		t.Errorf("rule = %q", lines[4])
	}
	if lines[5] != "  Which branch should I use?" || lines[7] != "  main or develop?" {
		t.Errorf("question = %q", lines[5:8])
	}
	if got := strings.TrimSpace(lines[12]); got != "1–3 of 3" {
		t.Errorf("range = %q", got)
	}
	if got := lines[13]; got != "enter send  shift+enter new line  pgup/pgdn scroll  esc back" {
		t.Errorf("key line = %q", got)
	}
}

func TestAnswerScreenReadsALongQuestionToTheLastLine(t *testing.T) {
	m := answerModel(t, &fakeActions{}, numberedQuestion(30), 60, 14)
	if !strings.Contains(strip(m.render()), "question line 01") {
		t.Fatal("the first line is not shown")
	}
	for i := 0; i < 20; i++ {
		m, _ = special(m, tea.KeyPgDown)
	}
	got := strip(m.render())
	lines := strings.Split(got, "\n")
	if !strings.Contains(lines[len(lines)-3], "question line 30") || strings.TrimSpace(lines[len(lines)-2]) != "24–30 of 30" {
		t.Errorf("at the end:\n%s", got)
	}
	m, _ = special(m, tea.KeyPgUp)
	if strings.Contains(strip(m.render()), "question line 30") {
		t.Error("pgup did not scroll back")
	}
}

func TestAnswerScreenGrowsTheInputAndShrinksTheQuestion(t *testing.T) {
	m := answerModel(t, &fakeActions{}, numberedQuestion(30), 60, 14)
	rng := func(m Model) string {
		lines := strings.Split(strip(m.render()), "\n")
		return strings.TrimSpace(lines[len(lines)-2])
	}
	before := rng(m)
	m = typeText(m, "a")
	m, _ = update(m, tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	m = typeText(m, "b")
	m, _ = update(m, tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	m = typeText(m, "c")
	if got := string(m.composeScreen().input.text); got != "a\nb\nc" {
		t.Fatalf("text = %q", got)
	}
	if after := rng(m); after == before || len(strings.Split(strip(m.render()), "\n")) != 14 {
		t.Errorf("range %q, was %q", after, before)
	}
}

func TestAnswerSendsTheTextWithItsLineBreaks(t *testing.T) {
	f := &fakeActions{}
	m := answerModel(t, f, "which?", 60, 14)
	// keys that mean something on the list are text here
	m = typeText(m, "jkqro yes")
	m, _ = update(m, tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	m = typeText(m, "second")
	next, _ := m.Update(tea.PasteMsg{Content: "\nthird"})
	m = next.(Model)
	m, _ = special(m, tea.KeyBackspace)
	m, cmd := special(m, tea.KeyEnter)
	if m.composeScreen() != nil {
		t.Error("the screen is still open after sending")
	}
	if got := lastMessage(m); got != "sending…" {
		t.Errorf("message while sending = %q", got)
	}
	// a second enter while the first runs sends nothing
	if _, again := special(m, tea.KeyEnter); again != nil {
		t.Error("enter while busy started another send")
	}
	m = settle(t, m, cmd)
	if got := strings.Join(f.calls, ","); got != `Answer(47,"jkqro yes\nsecond\nthir")` {
		t.Errorf("calls = %s", got)
	}
	if got := lastMessage(m); got != "Sent the answer for #47." {
		t.Errorf("message = %q", got)
	}
}

func TestAnswerIsNotSentEmpty(t *testing.T) {
	f := &fakeActions{}
	m := answerModel(t, f, "which?", 60, 14)
	m = typeText(m, "  ")
	m, _ = update(m, tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	m, cmd := special(m, tea.KeyEnter)
	if cmd != nil || m.composeScreen() == nil || m.busy || len(f.calls) != 0 {
		t.Errorf("blank answer: cmd=%v open=%v calls=%q", cmd != nil, m.composeScreen() != nil, f.calls)
	}
}

func TestAnswerEscGoesBackAndSendsNothing(t *testing.T) {
	f := &fakeActions{}
	m := answerModel(t, f, "which?", 60, 14)
	m = typeText(m, "no")
	m, cmd := special(m, tea.KeyEscape)
	if m.screen != nil || cmd != nil || len(f.calls) != 0 {
		t.Errorf("screen=%v calls=%q", m.screen, f.calls)
	}
	if _, cmd := press(m, "q"); cmd == nil {
		t.Error("q does not quit on the list after esc")
	}
}

func TestFailedAnswerOpensTheScreenAgainWithTheTextAndTheError(t *testing.T) {
	f := &fakeActions{err: errors.New("boom\x1b[31m\nmore")}
	m := answerModel(t, f, "which?", 60, 14)
	m = typeText(m, "yes please")
	m, cmd := special(m, tea.KeyEnter)
	m = settle(t, m, cmd)
	v := m.composeScreen()
	if v == nil || v.action != state.ActionAnswer || string(v.input.text) != "yes please" {
		t.Fatalf("screen = %+v", m.screen)
	}
	got := strip(m.render())
	if !strings.Contains(got, "yes please") || !strings.Contains(got, "Could not send the answer for #47: boom") {
		t.Errorf("screen lacks the text or the error:\n%s", got)
	}
	if typed := typeText(m, "!"); strings.Contains(strip(typed.render()), "boom") {
		t.Error("the error stays after typing")
	}
	f.err = nil
	m, cmd = special(m, tea.KeyEnter)
	m = settle(t, m, cmd)
	want := `Answer(47,"yes please")`
	if strings.Join(f.calls, ",") != want+","+want || m.screen != nil || lastMessage(m) != "Sent the answer for #47." {
		t.Errorf("calls = %q, screen = %v, message = %q", f.calls, m.screen, lastMessage(m))
	}
}

func TestAnswerScreenClosesWhenTheIssueStopsAskingAndFollowsTheQuestion(t *testing.T) {
	m := answerModel(t, &fakeActions{}, "first question", 60, 14)
	s, _ := state.NeedsInput("second question")
	next, _ := m.Update(loadedMsg{issues: []state.Issue{{Number: 47, Title: "t", Session: s}}, kind: loadPeriodic})
	if got := strip(next.(Model).render()); next.(Model).composeScreen() == nil || !strings.Contains(got, "second question") {
		t.Errorf("the screen did not follow the read:\n%s", got)
	}
	next, _ = m.Update(loadedMsg{issues: []state.Issue{{Number: 47, Title: "t", Session: state.Running()}}, kind: loadPeriodic})
	if next.(Model).composeScreen() != nil {
		t.Error("the answer screen stayed after the session stopped asking")
	}
}

func TestAnswerScreenShowsNoControlCharactersOfTheQuestion(t *testing.T) {
	m := answerModel(t, &fakeActions{}, "evil\x1b[31m‮question\x07", 60, 14)
	got := strip(m.render())
	if !strings.Contains(got, "question") {
		t.Fatalf("screen lacks the question:\n%s", got)
	}
	for _, r := range m.render() {
		if r == 0x07 || r == 0x202e {
			t.Errorf("screen has %U", r)
		}
	}
}
