package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
)

func planIssues(t *testing.T, text string) []state.Issue {
	t.Helper()
	plan, err := state.NeedsPlanApproval(text)
	if err != nil {
		t.Fatal(err)
	}
	return []state.Issue{
		{Number: 47, Title: "Fix the thing", Session: plan},
		{Number: 2, Title: "fresh"},
	}
}

func planModel(t *testing.T, text string, f *fakeActions) Model {
	t.Helper()
	list := listOf(planIssues(t, text), nil)
	m := New(list, Options{MaxSessions: 3, Actions: f})
	m = sized(settleModel(m, m.Init()), 60, 12)
	m, _ = press(m, "j") // the plan is in In progress, below Not started
	m, _ = press(m, "enter")
	return m
}

func TestEnterOnAPlanOpensTheFullScreenPlan(t *testing.T) {
	f := &fakeActions{}
	m := sized(planModel(t, "# Plan\n\nstep one\nstep two", f), 80, 12)
	got := strip(m.render())
	lines := strings.Split(got, "\n")
	if len(lines) != 12 {
		t.Fatalf("the screen has %d lines, want 12:\n%s", len(lines), got)
	}
	if !strings.HasPrefix(lines[0], "#47 Fix the thing") || !strings.HasSuffix(lines[0], "Plan") {
		t.Errorf("top line = %q", lines[0])
	}
	for _, want := range []string{"Claude wants your OK on this plan before it goes on.", "1–4 of 4", "Plan", "step one", "step two"} {
		if !strings.Contains(got, want) {
			t.Errorf("screen lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "fresh") || strings.Contains(got, "# Plan") {
		t.Errorf("the list shows through or the heading mark is left:\n%s", got)
	}
	if last := lines[len(lines)-1]; last != "a approve  x reject  enter request changes  pgup/pgdn scroll  esc back" {
		t.Errorf("key line = %q", last)
	}
	if len(f.calls) != 0 {
		t.Errorf("opening the plan called %q", f.calls)
	}
}

func TestListKeyLineAndEnterOfOtherIssuesAreUnchanged(t *testing.T) {
	f := &fakeActions{}
	m := New(listOf(planIssues(t, "p"), nil), Options{MaxSessions: 3, Actions: f})
	m = sized(settleModel(m, m.Init()), 80, 12)
	if got := strip(m.render()); strings.Contains(got, "a approve") || !strings.Contains(got, "enter start") {
		t.Errorf("list:\n%s", got)
	}
	m, _ = press(m, "j")
	if got := strip(m.render()); strings.Contains(got, "a approve") || !strings.Contains(got, "enter review plan") {
		t.Errorf("list on the plan:\n%s", got)
	}
	m, _ = press(m, "k")
	m, cmd := startFromList(t, m, "") // on "fresh"
	m = settle(t, m, cmd)
	if m.planScreen() != nil || strings.Join(f.calls, ",") != "Start(2)" {
		t.Errorf("plan = %v, calls = %q", m.planScreen(), f.calls)
	}
}

func TestPlanScrolls(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&b, "line %02d\n", i)
	}
	m := planModel(t, b.String(), &fakeActions{})
	if got := strip(m.render()); !strings.Contains(got, "line 01") || strings.Contains(got, "line 10") {
		t.Fatalf("top:\n%s", got)
	}
	m, _ = press(m, "j")
	m, _ = press(m, "j")
	if got := strip(m.render()); strings.Contains(got, "line 01") || !strings.Contains(got, "line 03") {
		t.Errorf("after j j:\n%s", got)
	}
	m, _ = press(m, "k")
	if got := strip(m.render()); !strings.Contains(got, "line 02") || strings.Contains(got, "line 01") {
		t.Errorf("after k:\n%s", got)
	}
	m, _ = special(m, tea.KeyPgDown)
	m, _ = special(m, tea.KeyPgDown)
	m, _ = special(m, tea.KeyPgDown)
	m, _ = special(m, tea.KeyPgDown)
	m, _ = special(m, tea.KeyPgDown)
	if got := strip(m.render()); !strings.Contains(got, "line 30") {
		t.Errorf("the end of the plan is out of reach:\n%s", got)
	}
	m, _ = special(m, tea.KeyPgUp)
	if got := strip(m.render()); strings.Contains(got, "line 30") {
		t.Errorf("pgup did not scroll:\n%s", got)
	}
}

func TestPlanKeysCallTheirActionsAndGoBackToTheList(t *testing.T) {
	cases := []struct {
		name string
		keys func(Model) (Model, tea.Cmd)
		call string
		msg  string
	}{
		{"approve", func(m Model) (Model, tea.Cmd) { return press(m, "a") }, "Approve(47)", "Approved the plan for #47."},
		{"reject", func(m Model) (Model, tea.Cmd) { return press(m, "x") }, "Reject(47)", "Rejected the plan for #47."},
		{"revise", func(m Model) (Model, tea.Cmd) {
			m, _ = press(m, "enter")
			if got := strip(m.render()); !strings.Contains(got, "Request changes to the plan for #47: ") || !strings.Contains(got, "enter send  esc cancel") {
				t.Errorf("input:\n%s", got)
			}
			m = typeText(m, "split it")
			return special(m, tea.KeyEnter)
		}, `RevisePlan(47,"split it")`, "Sent the revision request for #47."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeActions{}
			m := planModel(t, "the plan", f)
			m, cmd := c.keys(m)
			if m.planScreen() != nil {
				t.Error("the plan screen stayed")
			}
			m = settle(t, m, cmd)
			if strings.Join(f.calls, ",") != c.call {
				t.Errorf("calls = %q, want %s", f.calls, c.call)
			}
			got := strip(m.render())
			if !strings.Contains(got, c.msg) || !strings.Contains(got, "fresh") {
				t.Errorf("list with message:\n%s", got)
			}
		})
	}
}

func TestPlanEscGoesBackWithoutAnswerAndEscClosesTheInput(t *testing.T) {
	f := &fakeActions{}
	m := planModel(t, "the plan", f)
	m, _ = press(m, "enter")
	m = typeText(m, "abc")
	m, _ = special(m, tea.KeyEscape)
	if m.planScreen() == nil || m.planScreen().input != nil {
		t.Fatalf("esc in the input: plan = %+v", m.planScreen())
	}
	if got := strip(m.render()); !strings.Contains(got, "a approve") {
		t.Errorf("keys:\n%s", got)
	}
	m, _ = special(m, tea.KeyEscape)
	if m.planScreen() != nil || len(f.calls) != 0 {
		t.Errorf("plan = %v, calls = %q", m.planScreen(), f.calls)
	}
	if got := strip(m.render()); !strings.Contains(got, "fresh") {
		t.Errorf("list:\n%s", got)
	}
}

func TestPlanEmptyRevisionIsNotSentAndFailureShowsTheSanitizedError(t *testing.T) {
	f := &fakeActions{err: fmt.Errorf("boom\x1b[31m red")}
	m := planModel(t, "the plan", f)
	m, _ = press(m, "enter")
	m, cmd := special(m, tea.KeyEnter)
	if cmd != nil || m.planScreen() == nil || m.planScreen().input == nil {
		t.Fatal("an empty revision was sent")
	}
	m, _ = special(m, tea.KeyEscape)
	m, cmd = press(m, "x")
	m = settle(t, m, cmd)
	got := strip(m.render())
	if !strings.Contains(got, "boom") || strings.Contains(m.render(), "\x1b[31m red") {
		t.Errorf("message:\n%q", m.render())
	}
}

func TestPlanTextIsSanitized(t *testing.T) {
	m := planModel(t, "ok\x1b]0;evil\x07 text", &fakeActions{})
	if got := m.render(); strings.Contains(got, "evil\x07") || strings.Contains(got, "\x1b]0") {
		t.Errorf("control characters reached the screen: %q", got)
	}
}

func TestRejectedOutcomeIsGrayInDone(t *testing.T) {
	rej := mustEnded(t, state.Rejected)
	m := load(t, newTest(listOf([]state.Issue{{Number: 3, Title: "no", Session: rej}}, nil)))
	m = sized(m, 80, 10)
	out := m.render()
	if !strings.Contains(strip(out), "Done 1") || !strings.Contains(strip(out), "Rejected") {
		t.Fatalf("screen:\n%s", strip(out))
	}
	if want := paintOn(toneMuted, "Rejected", true); !strings.Contains(out, want) {
		t.Errorf("Rejected is not gray: %q", out)
	}
}

func TestPlanRevisionFailureReopensThePlanWithTheTypedText(t *testing.T) {
	f := &fakeActions{err: errors.New("launch timed out\x1b[31m")}
	m := planModel(t, "the plan", f)
	m, _ = press(m, "enter")
	m = typeText(m, "split it up")
	m, cmd := special(m, tea.KeyEnter)
	m = settle(t, m, cmd)
	m = sized(m, 120, 12)
	if m.planScreen() == nil || m.planScreen().input == nil {
		t.Fatalf("the plan screen did not reopen: %+v", m.planScreen())
	}
	got := strip(m.render())
	for _, want := range []string{"Request changes to the plan for #47: split it up", "Could not send the revision request for #47: launch timed out"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\x1b") {
		t.Errorf("control character on screen:\n%q", got)
	}
}

func TestPlanRevisionTextIsSanitizedBeforeItIsSent(t *testing.T) {
	f := &fakeActions{}
	m := planModel(t, "the plan", f)
	m, _ = press(m, "enter")
	m = typeText(m, "split\x1b[31m it")
	next, _ := m.Update(tea.PasteMsg{Content: " up\x07‮"})
	m = next.(Model)
	m, cmd := special(m, tea.KeyEnter)
	settle(t, m, cmd)
	if want := `RevisePlan(47,"split[31m it up")`; strings.Join(f.calls, ",") != want {
		t.Errorf("calls = %q, want %s", f.calls, want)
	}
}

func TestPlanBackspaceClearsTheErrorLikeTheList(t *testing.T) {
	f := &fakeActions{err: errors.New("boom")}
	m := planModel(t, "the plan", f)
	m, _ = press(m, "enter")
	m = typeText(m, "abc")
	m, cmd := special(m, tea.KeyEnter)
	m = settle(t, m, cmd)
	if m.planScreen() == nil || m.planScreen().input.err == "" {
		t.Fatalf("no error on the reopened input: %+v", m.planScreen())
	}
	m, _ = special(m, tea.KeyBackspace)
	if m.planScreen().input.err != "" || string(m.planScreen().input.text) != "ab" {
		t.Errorf("input after backspace = %+v", m.planScreen().input)
	}
}

func TestPlanApproveAndRejectFailuresGoBackToTheListWithoutAnInput(t *testing.T) {
	for _, k := range []string{"a", "x"} {
		f := &fakeActions{err: errors.New("boom")}
		m := planModel(t, "the plan", f)
		m, cmd := press(m, k)
		m = settle(t, m, cmd)
		if m.planScreen() != nil || m.listInput() != nil {
			t.Errorf("%s: plan = %+v, input = %+v", k, m.planScreen(), m.listInput())
		}
		if got := strip(m.render()); !strings.Contains(got, "boom") || !strings.Contains(got, "fresh") {
			t.Errorf("%s: list:\n%s", k, got)
		}
	}
}

func TestPlanPasteKeepsLineBreaksLikeTheList(t *testing.T) {
	f := &fakeActions{}
	m := planModel(t, "the plan", f)
	next, _ := m.Update(insideMargin(60, 14))
	m, _ = press(next.(Model), "enter")
	next, _ = m.Update(tea.PasteMsg{Content: "first\r\nsecond\n\tthird"})
	m = next.(Model)
	lines := strings.Split(strip(m.render()), "\n")
	n := len(lines)
	if !strings.HasPrefix(lines[n-4], "Request changes to the plan for #47: first") ||
		strings.TrimSpace(lines[n-3]) != "second" || strings.TrimSpace(lines[n-2]) != "third" {
		t.Errorf("input lines = %q", lines[n-4:n-1])
	}
	m, cmd := special(m, tea.KeyEnter)
	if m.planScreen() != nil {
		t.Error("the plan screen stayed after the revision started")
	}
	settle(t, m, cmd)
	if want := `RevisePlan(47,"first\nsecond\n\tthird")`; strings.Join(f.calls, ",") != want {
		t.Errorf("calls = %q, want %s", f.calls, want)
	}
}

func TestPlanRevisionThatDoesNotStartKeepsTheScreenAndText(t *testing.T) {
	f := &fakeActions{}
	m := planModel(t, "the plan", f)
	m, _ = press(m, "enter")
	m = typeText(m, "split it")
	m.busy = true
	m, cmd := special(m, tea.KeyEnter)
	if cmd != nil || m.planScreen() == nil || m.planScreen().input == nil || string(m.planScreen().input.text) != "split it" {
		t.Errorf("cmd=%v plan=%+v", cmd != nil, m.planScreen())
	}
	if len(f.calls) != 0 {
		t.Errorf("calls = %q", f.calls)
	}
}

func TestPasteGoesToTheOpenScreenOnly(t *testing.T) {
	// the plan screen without its input takes no paste
	f := &fakeActions{}
	m := planModel(t, "the plan", f)
	next, _ := m.Update(tea.PasteMsg{Content: "xx"})
	if got := strip(next.(Model).render()); strings.Contains(got, "xx") {
		t.Errorf("paste reached the closed input:\n%s", got)
	}
	// the plan screen's input takes it, and the list's is not open
	m, _ = press(m, "enter")
	next, _ = m.Update(tea.PasteMsg{Content: "a\nb"})
	got := strip(next.(Model).render())
	if line, ok := secondLineAfter(got, ": a"); !ok || line != "b" {
		t.Errorf("the second pasted line is not right below the input line (%q, %v):\n%s", line, ok, got)
	}
	// back on the list, its input is closed and the pasted text is nowhere
	m, _ = special(next.(Model), tea.KeyEscape)
	m, _ = special(m, tea.KeyEscape)
	if m.planScreen() != nil || m.listInput() != nil {
		t.Fatalf("plan=%v listInput=%v", m.planScreen() != nil, m.listInput() != nil)
	}
	list := strip(m.render())
	if strings.Contains(list, "Request changes to the plan") {
		t.Errorf("the plan input shows on the list:\n%s", list)
	}
	rows := strings.Split(list, "\n")
	for i := 0; i+1 < len(rows); i++ {
		if strings.HasSuffix(strings.TrimRight(rows[i], " "), "a") && strings.Trim(rows[i+1], " │") == "b" {
			t.Errorf("the pasted two lines show on the list:\n%s", list)
		}
	}
}

func TestPlanKeyLineHasApproveInGreenAndKeysInBold(t *testing.T) {
	m := sized(planModel(t, "the plan", &fakeActions{}), 80, 12)
	out := m.render()
	green := lipgloss.NewStyle().Foreground(colorGreen).Render("approve")
	if !strings.Contains(out, green) {
		t.Errorf("approve is not green: %q", out)
	}
	if !strings.Contains(out, key("pgup/pgdn")+" scroll") {
		t.Errorf("pgup/pgdn is not a bold key: %q", out)
	}
	if strings.Contains(out, lipgloss.NewStyle().Foreground(colorGreen).Render("reject")) {
		t.Errorf("reject is green: %q", out)
	}
}

func TestPlanRangeFollowsTheScrollAndReachesTheEnd(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&b, "- item %02d\n", i)
	}
	m := sized(planModel(t, b.String(), &fakeActions{}), 60, 12)
	rangeOf := func(m Model) string {
		lines := strings.Split(strip(m.render()), "\n")
		for _, l := range lines {
			if strings.HasSuffix(l, " of 30") {
				return strings.TrimSpace(l)
			}
		}
		t.Fatalf("no range line:\n%s", strings.Join(lines, "\n"))
		return ""
	}
	if got := rangeOf(m); got != "1–6 of 30" {
		t.Errorf("first range = %q", got)
	}
	m, _ = special(m, tea.KeyPgDown)
	if got := rangeOf(m); got != "6–11 of 30" {
		t.Errorf("after pgdn = %q", got)
	}
	for range 10 {
		m, _ = special(m, tea.KeyPgDown)
	}
	if got := rangeOf(m); got != "25–30 of 30" {
		t.Errorf("end = %q", got)
	}
	if !strings.Contains(strip(m.render()), "item 30") {
		t.Errorf("the last item is out of reach:\n%s", strip(m.render()))
	}
	m, _ = press(m, "k")
	if got := rangeOf(m); got != "24–29 of 30" {
		t.Errorf("after k = %q", got)
	}
}

func TestPlanLayoutFitsASixtyColumnTerminal(t *testing.T) {
	text := "# Plan\n\n1. **Split** the `parser` into two parts so each can be tested alone, and keep the old entry point working.\n2. Add tests.\n\n- a bullet that is long enough to wrap around the edge of the terminal at least once\n"
	m := sized(planModel(t, text, &fakeActions{}), 60, 20)
	got := strip(m.render())
	for _, l := range strings.Split(got, "\n") {
		if lipgloss.Width(l) > 60 {
			t.Errorf("line wider than 60: %q", l)
		}
	}
	if strings.Contains(got, "**") || strings.Contains(got, "`") || strings.Contains(got, "# Plan") {
		t.Errorf("Markdown marks on screen:\n%s", got)
	}
	lines := strings.Split(got, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "1. Split") {
			if !strings.HasPrefix(lines[i+1], "   ") || strings.HasPrefix(lines[i+1], "    ") {
				t.Errorf("the item does not hang under its text: %q", lines[i+1])
			}
		}
	}
}

func TestPlanInputArrowsMoveTheCaretNotTheScroll(t *testing.T) {
	f := &fakeActions{}
	m := planModel(t, numberedBody(30), f)
	m, _ = special(m, tea.KeyPgDown)
	m, _ = press(m, "enter")
	m = typeText(m, "one")
	m, _ = update(m, tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl})
	m = typeText(m, "three")
	scroll := m.planScreen().scroll
	if scroll == 0 {
		t.Fatal("pgdn did not scroll the plan")
	}
	m, _ = special(m, tea.KeyUp)
	m, _ = special(m, tea.KeyDown)
	m, _ = special(m, tea.KeyDown)
	m, _ = special(m, tea.KeyHome)
	if m.planScreen().scroll != scroll || m.planScreen().input == nil {
		t.Fatalf("an arrow reached the plan: scroll %d -> %d", scroll, m.planScreen().scroll)
	}
	m = typeText(m, "two ")
	m, cmd := special(m, tea.KeyEnter)
	settle(t, m, cmd)
	if want := `RevisePlan(47,"one\ntwo three")`; strings.Join(f.calls, ",") != want {
		t.Errorf("calls = %q, want %s", f.calls, want)
	}
}
