package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
)

// fakeActions records what the screen asked for.
type fakeActions struct {
	calls  []string
	queued bool
	err    error
	// startsOver is what RetryStartsOver says; policies are the texts Start,
	// Restart and Retry were given.
	startsOver bool
	// startsOverErr is the error RetryStartsOver returns.
	startsOverErr error
	policies      []string
	bodies        []string
}

func (f *fakeActions) Start(_ context.Context, n int, policy, body string) (bool, error) {
	f.calls = append(f.calls, fmt.Sprintf("Start(%d)", n))
	f.policies = append(f.policies, policy)
	f.bodies = append(f.bodies, body)
	return f.queued, f.err
}
func (f *fakeActions) Restart(_ context.Context, n int, request, body string) (bool, error) {
	f.calls = append(f.calls, fmt.Sprintf("Restart(%d)", n))
	f.policies = append(f.policies, request)
	f.bodies = append(f.bodies, body)
	return f.queued, f.err
}
func (f *fakeActions) Answer(_ context.Context, n int, text string) error {
	f.calls = append(f.calls, fmt.Sprintf("Answer(%d,%q)", n, text))
	return f.err
}
func (f *fakeActions) RequestFix(_ context.Context, n int, text string) error {
	f.calls = append(f.calls, fmt.Sprintf("RequestFix(%d,%q)", n, text))
	return f.err
}
func (f *fakeActions) RetryStartsOver(int) (bool, error) { return f.startsOver, f.startsOverErr }
func (f *fakeActions) Retry(_ context.Context, n int, policy, body string) error {
	f.calls = append(f.calls, fmt.Sprintf("Retry(%d)", n))
	f.policies = append(f.policies, policy)
	f.bodies = append(f.bodies, body)
	return f.err
}
func (f *fakeActions) Approve(_ context.Context, n int) error {
	f.calls = append(f.calls, fmt.Sprintf("Approve(%d)", n))
	return f.err
}
func (f *fakeActions) Reject(_ context.Context, n int) error {
	f.calls = append(f.calls, fmt.Sprintf("Reject(%d)", n))
	return f.err
}
func (f *fakeActions) RevisePlan(_ context.Context, n int, text string) error {
	f.calls = append(f.calls, fmt.Sprintf("RevisePlan(%d,%q)", n, text))
	return f.err
}
func (f *fakeActions) Stop(_ context.Context, n int) error {
	f.calls = append(f.calls, fmt.Sprintf("Stop(%d)", n))
	return f.err
}
func (f *fakeActions) Continue(_ context.Context, n int, text, body string) error {
	f.calls = append(f.calls, fmt.Sprintf("Continue(%d,%q)", n, text))
	f.bodies = append(f.bodies, body)
	return f.err
}
func (f *fakeActions) Open(url string) error {
	f.calls = append(f.calls, fmt.Sprintf("Open(%s)", url))
	return f.err
}

func special(m Model, code rune) (Model, tea.Cmd) {
	next, cmd := m.Update(tea.KeyPressMsg{Code: code})
	return next.(Model), cmd
}

func typeText(m Model, s string) Model {
	for _, r := range s {
		m, _ = press(m, string(r))
	}
	return m
}

// settle runs the command of a key and feeds its message back, then the read
// that follows an operation.
func settle(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	if cmd == nil {
		return m
	}
	next, cmd := m.Update(cmd())
	m = next.(Model)
	if cmd != nil {
		next, _ = m.Update(cmd())
		m = next.(Model)
	}
	return m
}

func issuesForActions(t *testing.T) []state.Issue {
	return []state.Issue{
		{Number: 4, Title: "review", URL: "https://example.test/4", Session: mustEnded(t, state.PRsOpened),
			SubIssues: []state.SubIssue{{Number: 9, ClosedBy: &state.PR{State: state.PROpen}}}},
		{Number: 2, Title: "fresh", URL: "https://example.test/2"},
		{Number: 3, Title: "asks", URL: "https://example.test/3", Session: mustNeedsInput(t)},
		{Number: 5, Title: "failed", Session: mustEnded(t, state.Failed)},
		{Number: 6, Title: "running", Session: state.Running()},
		{Number: 1, Title: "done", Session: mustEnded(t, state.Commented)},
	}
}

// screen order: 4 review, 2 fresh, then in progress 3 asks, 5 failed, 6 running, then 1 done
func newActing(t *testing.T, f *fakeActions) Model {
	m := load(t, New(listOf(issuesForActions(t), nil), Options{MaxSessions: 3, Actions: f}))
	next, _ := m.Update(insideMargin(100, 14))
	return next.(Model)
}

func moveTo(m Model, n int) Model {
	for m.issues[m.cursor].Number != n {
		m, _ = press(m, "j")
	}
	return m
}

// startFromList presses enter on the selected Not started issue, which opens
// the start screen, types policy there and presses enter again.
func startFromList(t *testing.T, m Model, policy string) (Model, tea.Cmd) {
	t.Helper()
	m, cmd := special(m, tea.KeyEnter)
	if m.composeScreen() == nil || cmd != nil {
		t.Fatalf("enter did not open the start screen (start = %v)", m.composeScreen())
	}
	m = typeText(m, policy)
	return special(m, tea.KeyEnter)
}

func lastMessage(m Model) string {
	lines := strings.Split(strip(m.render()), "\n")
	return strings.TrimSpace(lines[len(lines)-2])
}

func TestEnterStartsAndSaysWhetherItWasQueued(t *testing.T) {
	for _, c := range []struct {
		queued bool
		want   string
	}{{false, "Started a session for #2."}, {true, "Queued a session for #2."}} {
		f := &fakeActions{queued: c.queued}
		m := moveTo(newActing(t, f), 2)
		m, cmd := startFromList(t, m, "")
		m = settle(t, m, cmd)
		if got := strings.Join(f.calls, ","); got != "Start(2)" {
			t.Errorf("calls = %s", got)
		}
		if got := lastMessage(m); got != c.want {
			t.Errorf("message = %q, want %q", got, c.want)
		}
	}
}

func TestEnterRetriesAFailedSession(t *testing.T) {
	f := &fakeActions{}
	m := moveTo(newActing(t, f), 5)
	m, cmd := special(m, tea.KeyEnter)
	if m.listInput() != nil {
		t.Fatal("retry opened an input")
	}
	m = settle(t, m, cmd)
	if got := strings.Join(f.calls, ","); got != "Retry(5)" {
		t.Errorf("calls = %s", got)
	}
	if got := lastMessage(m); got != "Retrying the session for #5." {
		t.Errorf("message = %q", got)
	}
}

func TestEnterDoesNothingWhereThereIsNoAction(t *testing.T) {
	f := &fakeActions{}
	m := newActing(t, f)
	for _, n := range []int{6, 1} { // running, done
		m = moveTo(m, n)
		var cmd tea.Cmd
		m, cmd = special(m, tea.KeyEnter)
		if cmd != nil || m.listInput() != nil {
			t.Errorf("#%d: enter did something", n)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("calls = %v", f.calls)
	}
}

func TestOpenGivesTheURLOfTheSelectedIssue(t *testing.T) {
	f := &fakeActions{}
	m := moveTo(newActing(t, f), 2)
	m, cmd := press(m, "o")
	settle(t, m, cmd)
	if got := strings.Join(f.calls, ","); got != "Open(https://example.test/2)" {
		t.Errorf("calls = %s", got)
	}
}

// withPRs is a list of one In review issue whose sub-issues are closed by an
// open, a merged and a closed pull request, then by the open one again.
func withPRs(t *testing.T, f *fakeActions) Model {
	open := &state.PR{URL: "https://github.com/o/x/pull/1", State: state.PROpen}
	is := []state.Issue{{Number: 4, Title: "review", URL: "https://example.test/4", Session: mustEnded(t, state.PRsOpened),
		SubIssues: []state.SubIssue{
			{Number: 9, ClosedBy: open},
			{Number: 10, Closed: true, ClosedBy: &state.PR{URL: "https://github.com/o/x/pull/2", State: state.PRMerged}},
			{Number: 11, ClosedBy: &state.PR{URL: "https://github.com/o/x/pull/3", State: state.PRClosed}},
			{Number: 12, ClosedBy: &state.PR{URL: "https://github.com/o/y/pull/4", State: state.PROpen}},
			{Number: 13, ClosedBy: open},
		}}}
	m := load(t, New(listOf(is, nil), Options{MaxSessions: 3, Actions: f}))
	next, _ := m.Update(insideMargin(100, 14))
	return next.(Model)
}

func TestOpenPRsGivesEachOpenPullRequestOnce(t *testing.T) {
	f := &fakeActions{}
	m, cmd := press(withPRs(t, f), "p")
	settle(t, m, cmd)
	want := "Open(https://github.com/o/x/pull/1),Open(https://github.com/o/y/pull/4)"
	if got := strings.Join(f.calls, ","); got != want {
		t.Errorf("calls = %s, want %s", got, want)
	}
}

// An open pull request of a sub-issue closed by hand counts as done, but it is
// still open, so p still opens it.
func TestOpenPRsOpensTheOpenPullRequestOfAClosedSubIssue(t *testing.T) {
	f := &fakeActions{}
	is := []state.Issue{{Number: 4, Title: "done", URL: "https://example.test/4", Session: mustEnded(t, state.PRsOpened),
		SubIssues: []state.SubIssue{
			{Number: 9, Closed: true, ClosedBy: &state.PR{URL: "https://github.com/o/x/pull/1", State: state.PROpen}},
			{Number: 10, Closed: true, ClosedBy: &state.PR{URL: "https://github.com/o/x/pull/2", State: state.PRClosed}},
		}}}
	m := load(t, New(listOf(is, nil), Options{MaxSessions: 3, Actions: f}))
	next, _ := m.Update(insideMargin(100, 14))
	m, cmd := press(next.(Model), "p")
	settle(t, m, cmd)
	if got := strings.Join(f.calls, ","); got != "Open(https://github.com/o/x/pull/1)" {
		t.Errorf("calls = %s", got)
	}
}

func TestOpenPRsWithoutOpenPullRequestsSaysSo(t *testing.T) {
	f := &fakeActions{}
	m := moveTo(newActing(t, f), 2)
	m, cmd := press(m, "p")
	if cmd != nil {
		t.Error("p without open pull requests started a command")
	}
	if len(f.calls) != 0 {
		t.Errorf("calls = %v", f.calls)
	}
	if !strings.Contains(strip(m.render()), "no open pull requests") {
		t.Errorf("message = %q", m.msg)
	}
}

func TestOpenPRsStopsAtTheFirstError(t *testing.T) {
	f := &fakeActions{err: errors.New("boom")}
	m, cmd := press(withPRs(t, f), "p")
	m = settle(t, m, cmd)
	if len(f.calls) != 1 {
		t.Errorf("calls = %v", f.calls)
	}
	if m.msg != "boom" || m.msgTone != toneAttention {
		t.Errorf("message = %q (tone %v)", m.msg, m.msgTone)
	}
}

func TestOperationErrorIsOneLineOnTheMessageLine(t *testing.T) {
	for _, key := range []string{"enter", "o", "p"} {
		f := &fakeActions{err: errors.New("boom\x1b[31m\nsecond line")}
		m := moveTo(newActing(t, f), 2)
		var cmd tea.Cmd
		switch key {
		case "o":
			m, cmd = press(m, "o")
		case "p":
			m, cmd = press(withPRs(t, f), "p")
		default:
			m, cmd = startFromList(t, m, "")
		}
		m = settle(t, m, cmd)
		got := strip(m.render()) // for a failed start, the start screen shows the error
		if !strings.Contains(got, "boom") || strings.ContainsAny(m.msg, "\x1b\n") {
			t.Errorf("%s: message = %q", key, m.msg)
		}
	}
}

func TestSecondEnterWhileSendingSendsNothing(t *testing.T) {
	f := &fakeActions{}
	m := moveTo(newActing(t, f), 2)
	m, cmd := startFromList(t, m, "")
	m, again := special(m, tea.KeyEnter)
	if again != nil {
		t.Error("enter while busy started another operation")
	}
	settle(t, m, cmd)
	if len(f.calls) != 1 {
		t.Errorf("calls = %v", f.calls)
	}
}

func TestEscClosesTheInputAndSendsNothing(t *testing.T) {
	f := &fakeActions{}
	m := moveTo(newActing(t, f), 4)
	m, _ = special(m, tea.KeyEnter)
	m = typeText(m, "no")
	m, cmd := special(m, tea.KeyEscape)
	if m.listInput() != nil || cmd != nil || len(f.calls) != 0 {
		t.Errorf("input=%v cmd=%v calls=%v", m.listInput(), cmd != nil, f.calls)
	}
	// q is a key again
	if _, cmd := press(m, "q"); cmd == nil {
		t.Error("q does not quit after esc")
	}
}

func TestEmptyInputIsNotSent(t *testing.T) {
	f := &fakeActions{}
	m := moveTo(newActing(t, f), 4)
	m, _ = special(m, tea.KeyEnter)
	m = typeText(m, "  ")
	m, cmd := special(m, tea.KeyEnter)
	if cmd != nil || m.listInput() == nil || len(f.calls) != 0 {
		t.Errorf("empty input was sent: cmd=%v open=%v calls=%v", cmd != nil, m.listInput() != nil, f.calls)
	}
}

func TestQInInputIsTextNotQuit(t *testing.T) {
	m := moveTo(newActing(t, &fakeActions{}), 4)
	m, _ = special(m, tea.KeyEnter)
	if _, cmd := press(m, "q"); cmd != nil {
		t.Error("q in the input returned a command")
	}
}

func TestRequestFixInReviewSendsWhatWasTyped(t *testing.T) {
	f := &fakeActions{}
	m := newActing(t, f) // #4 is first: in review
	m, _ = special(m, tea.KeyEnter)
	m = typeText(m, "rename it")
	if got := lastMessage(m); !strings.HasPrefix(got, "Request fix for #4: rename it") {
		t.Errorf("input line = %q", got)
	}
	m, cmd := special(m, tea.KeyEnter)
	m = settle(t, m, cmd)
	if got := strings.Join(f.calls, ","); got != `RequestFix(4,"rename it")` {
		t.Errorf("calls = %s", got)
	}
	if got := lastMessage(m); got != "Sent the fix request for #4." {
		t.Errorf("message = %q", got)
	}
}

func TestPasteIsTextWithoutControlCharacters(t *testing.T) {
	f := &fakeActions{}
	m := moveTo(newActing(t, f), 3)
	m, _ = special(m, tea.KeyEnter)
	next, _ := m.Update(tea.PasteMsg{Content: "a\nb\x1b[31mc\u202e"})
	m = next.(Model)
	m, cmd := special(m, tea.KeyEnter)
	settle(t, m, cmd)
	if got := strings.Join(f.calls, ","); got != `Answer(3,"a\nb[31mc")` {
		t.Errorf("calls = %s", got)
	}
}

func TestPastedLineBreaksMakeAMultiLineInputAndShrinkTheList(t *testing.T) {
	f := &fakeActions{}
	m := moveTo(newActing(t, f), 4)
	next, _ := m.Update(insideMargin(60, 14))
	m, _ = special(next.(Model), tea.KeyEnter)
	before := strings.Split(strip(m.render()), "\n")
	next, _ = m.Update(tea.PasteMsg{Content: "first\r\nsecond\n\tthird"})
	m = next.(Model)
	got := strings.Split(strip(m.render()), "\n")
	if len(got) != len(before) {
		t.Fatalf("height %d, was %d", len(got), len(before))
	}
	n := len(got)
	if !strings.HasPrefix(got[n-4], "Request fix for #4: first") || strings.TrimSpace(got[n-3]) != "second" ||
		strings.TrimSpace(got[n-2]) != "third" {
		t.Errorf("input lines = %q", got[n-4:n-1])
	}
	// the top line stays, the list lost two lines
	if got[0] != before[0] {
		t.Errorf("top line = %q", got[0])
	}
	m = typeText(m, "!")
	m, cmd := special(m, tea.KeyEnter)
	settle(t, m, cmd)
	if want := `RequestFix(4,"first\nsecond\n\tthird!")`; strings.Join(f.calls, ",") != want {
		t.Errorf("calls = %q, want %s", f.calls, want)
	}
}

func TestTallInputStaysWithinTheTerminal(t *testing.T) {
	m := moveTo(newActing(t, &fakeActions{}), 4)
	next, _ := m.Update(insideMargin(40, 8))
	m, _ = special(next.(Model), tea.KeyEnter)
	next, _ = m.Update(tea.PasteMsg{Content: strings.Repeat("x\n", 20) + "END"})
	got := strings.Split(strip(next.(Model).render()), "\n")
	if len(got) != 8 || !strings.Contains(got[len(got)-2], "END") {
		t.Errorf("lines = %d, last input line = %q", len(got), got[len(got)-2])
	}
}

func TestLongInputShowsItsEndWithinTheLine(t *testing.T) {
	m := moveTo(newActing(t, &fakeActions{}), 4)
	next, _ := m.Update(insideMargin(30, 14))
	m, _ = special(next.(Model), tea.KeyEnter)
	m = typeText(m, strings.Repeat("x", 60)+"END")
	line := strings.Split(strip(m.render()), "\n")
	got := line[len(line)-2]
	if !strings.Contains(got, "END") || len([]rune(got)) > 30 {
		t.Errorf("input line = %q", got)
	}
}

func TestNoActionsMeansEnterAndOAreInert(t *testing.T) {
	m := moveTo(load(t, newTest(listOf(issuesForActions(t), nil))), 2)
	if _, cmd := special(m, tea.KeyEnter); cmd != nil {
		t.Error("enter did something without Actions")
	}
	if _, cmd := press(m, "o"); cmd != nil {
		t.Error("o did something without Actions")
	}
}

func TestOutsideTextNeverReachesTheScreenWithControlOrDirectionCharacters(t *testing.T) {
	is := []state.Issue{{Number: 1, Title: "evil\x1b[31m\u202etitle\u2066", URL: "https://example.test/1"}}
	f := &fakeActions{err: errors.New("boom\x1b[31m\u202e\u2066bad")}
	m := load(t, New(listOf(is, nil), Options{MaxSessions: 3, Actions: f}))
	next, _ := m.Update(insideMargin(100, 14))
	m = next.(Model)
	m, cmd := startFromList(t, m, "")
	m = settle(t, m, cmd)
	got := strip(m.render())
	if !strings.Contains(got, "title") || !strings.Contains(got, "boom") {
		t.Fatalf("screen lacks the text:\n%s", got)
	}
	for _, r := range got {
		if r != '\n' && textsafe.IsUnsafe(r) {
			t.Errorf("screen has %U:\n%q", r, got)
		}
	}
}

func TestFailedSendReopensTheInputWithTheTypedText(t *testing.T) {
	for _, tc := range []struct {
		issue         int
		prompt, verb  string
		call, message string
	}{
		{4, "Request fix for #4: ", "fix request", `RequestFix(4,"yes please")`, "Could not send the fix request for #4: boom"},
	} {
		f := &fakeActions{err: errors.New("boom\x1b[31m\nmore")}
		m := moveTo(newActing(t, f), tc.issue)
		m, _ = special(m, tea.KeyEnter)
		m = typeText(m, "yes please")
		m, cmd := special(m, tea.KeyEnter)
		m = settle(t, m, cmd)
		if m.listInput() == nil || string(m.listInput().text) != "yes please" || m.listInput().number != tc.issue {
			t.Fatalf("%s: input = %+v", tc.verb, m.listInput())
		}
		screen := strip(m.render())
		if !strings.Contains(screen, "yes please") || !strings.Contains(screen, tc.message) {
			t.Errorf("%s: screen lacks the typed text or the error:\n%s", tc.verb, screen)
		}
		// typing clears the error
		if typed := typeText(m, "!"); strings.Contains(strip(typed.render()), "boom") {
			t.Errorf("%s: error stays after typing", tc.verb)
		}
		// enter again sends the same text to an Actions that works
		f.err = nil
		m, cmd = special(m, tea.KeyEnter)
		m = settle(t, m, cmd)
		if got := strings.Join(f.calls, ","); got != tc.call+","+tc.call {
			t.Errorf("%s: calls = %s", tc.verb, got)
		}
		if m.listInput() != nil || !strings.HasPrefix(lastMessage(m), "Sent the "+tc.verb) {
			t.Errorf("%s: input=%v message=%q", tc.verb, m.listInput(), lastMessage(m))
		}
	}
}

func TestFixRefusedForAQueuedIssueSaysSoAndKeepsTheText(t *testing.T) {
	f := &fakeActions{err: launch.ErrAlreadyQueued}
	m := moveTo(newActing(t, f), 4)
	m, _ = special(m, tea.KeyEnter)
	m = typeText(m, "change it")
	m, cmd := special(m, tea.KeyEnter)
	m = settle(t, m, cmd)
	screen := strip(m.render())
	if !strings.Contains(screen, "a different request is already queued for this issue") || !strings.Contains(screen, "change it") {
		t.Errorf("screen lacks the message or the kept text:\n%s", screen)
	}
	if m.listInput() == nil || string(m.listInput().text) != "change it" {
		t.Errorf("input = %+v, want the text kept", m.listInput())
	}
	m, _ = special(m, tea.KeyEscape)
	if got := lastMessage(m); got != "Could not send the fix request for #4: a different request is already queued for this issue" {
		t.Errorf("message line = %q", got)
	}
}

func TestEscAfterFailedSendDropsTheText(t *testing.T) {
	f := &fakeActions{err: errors.New("boom")}
	m := moveTo(newActing(t, f), 4)
	m, _ = special(m, tea.KeyEnter)
	m = typeText(m, "no")
	m, cmd := special(m, tea.KeyEnter)
	m = settle(t, m, cmd)
	m, _ = special(m, tea.KeyEscape)
	if m.listInput() != nil {
		t.Error("input still open after esc")
	}
}

func TestPasteGoesToTheListInput(t *testing.T) {
	m := moveTo(newActing(t, &fakeActions{}), 4)
	m, _ = special(m, tea.KeyEnter)
	next, _ := m.Update(tea.PasteMsg{Content: "one\ntwo"})
	got := strip(next.(Model).render())
	if next, ok := secondLineAfter(got, ": one"); !ok || next != "two" {
		t.Errorf("the second pasted line is not right below the input line (%q, %v):\n%s", next, ok, got)
	}
}

// secondLineAfter returns the rendered line right below the first line that
// ends with first, without its spaces and frame characters.
func secondLineAfter(rendered, first string) (string, bool) {
	lines := strings.Split(rendered, "\n")
	for i, line := range lines {
		if strings.HasSuffix(strings.TrimRight(line, " "), first) && i+1 < len(lines) {
			return strings.Trim(lines[i+1], " │"), true
		}
	}
	return "", false
}

func TestRetryStartsOverErrorIsShown(t *testing.T) {
	f := &fakeActions{startsOverErr: errors.New("no log")}
	m := moveTo(newActing(t, f), 5)
	m, cmd := special(m, tea.KeyEnter)
	if cmd != nil || m.composeScreen() != nil || len(f.calls) != 0 {
		t.Fatalf("cmd=%v start=%v calls=%q", cmd != nil, m.composeScreen(), f.calls)
	}
	if got := lastMessage(m); got != "Could not read the session of #5: no log" {
		t.Errorf("message = %q", got)
	}
}

func TestImmediateRetryErrorHasThePrefixAndWhileRunningSaysRetrying(t *testing.T) {
	f := &fakeActions{err: errors.New("boom")}
	m := moveTo(newActing(t, f), 5)
	m, cmd := special(m, tea.KeyEnter)
	if got := lastMessage(m); got != "retrying…" {
		t.Errorf("message while running = %q", got)
	}
	m = settle(t, m, cmd)
	got := lastMessage(m)
	if got != "Could not retry the session for #5: boom" {
		t.Errorf("message = %q", got)
	}
	t.Logf("view:\n%s", strip(m.render()))
}

// keys presses each key of keys on in, as the terminal names them.
func keys(in *input, names ...string) *input {
	codes := map[string]tea.KeyPressMsg{
		"left":      {Code: tea.KeyLeft},
		"right":     {Code: tea.KeyRight},
		"up":        {Code: tea.KeyUp},
		"down":      {Code: tea.KeyDown},
		"home":      {Code: tea.KeyHome},
		"end":       {Code: tea.KeyEnd},
		"ctrl+a":    {Code: 'a', Mod: tea.ModCtrl},
		"ctrl+e":    {Code: 'e', Mod: tea.ModCtrl},
		"backspace": {Code: tea.KeyBackspace},
		"delete":    {Code: tea.KeyDelete},
		"ctrl+j":    {Code: 'j', Mod: tea.ModCtrl},
	}
	for _, name := range names {
		msg, ok := codes[name]
		if !ok {
			msg = tea.KeyPressMsg{Code: []rune(name)[0], Text: name}
		}
		in, _ = in.press(msg)
	}
	return in
}

func TestInputCaretKeysEditWhereTheCaretIs(t *testing.T) {
	for _, tc := range []struct {
		name  string
		text  string
		keys  []string
		want  string
		caret int
	}{
		{"typed text goes in at the caret", "abd", []string{"left", "c"}, "abcd", 3},
		{"backspace deletes before the caret", "abxc", []string{"left", "backspace"}, "abc", 2},
		{"delete deletes after the caret", "abxc", []string{"left", "left", "delete"}, "abc", 2},
		{"delete at the end does nothing", "abc", []string{"delete"}, "abc", 3},
		{"backspace at the start does nothing", "abc", []string{"home", "backspace"}, "abc", 0},
		{"left stops at the start", "ab", []string{"left", "left", "left", "x"}, "xab", 1},
		{"right stops at the end", "ab", []string{"left", "right", "right", "x"}, "abx", 3},
		{"home and end are the line's", "one\ntwo", []string{"home", "<", "end", ">"}, "one\n<two>", 9},
		{"ctrl+a and ctrl+e are the line's", "one\ntwo", []string{"up", "ctrl+a", "<", "ctrl+e", ">"}, "<one>\ntwo", 5},
		{"a line break goes in at the caret", "onetwo", []string{"left", "left", "left", "ctrl+j"}, "one\ntwo", 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := keys(&input{text: []rune(tc.text)}, tc.keys...)
			if got := string(in.text); got != tc.want || in.caret() != tc.caret {
				t.Errorf("text = %q caret = %d, want %q caret %d", got, in.caret(), tc.want, tc.caret)
			}
		})
	}
}

func TestInputUpAndDownKeepTheColumn(t *testing.T) {
	in := &input{text: []rune("hello\nhi\nworld")}
	in = keys(in, "left") // after "worl"
	if in = keys(in, "up"); in.caret() != 8 {
		t.Errorf("up onto a shorter line: caret = %d, want 8 (the end of hi)", in.caret())
	}
	if in = keys(in, "up"); in.caret() != 2 {
		t.Errorf("up again: caret = %d, want 2 (after he)", in.caret())
	}
	if in = keys(in, "up"); in.caret() != 2 {
		t.Errorf("up on the first line moved the caret to %d", in.caret())
	}
	if in = keys(in, "down", "down"); in.caret() != 11 {
		t.Errorf("down twice: caret = %d, want 11 (after wo)", in.caret())
	}
	if in = keys(in, "down"); in.caret() != 11 {
		t.Errorf("down on the last line moved the caret to %d", in.caret())
	}
	// columns are columns of the screen: a wide character is two
	wide := keys(&input{text: []rune("あいう\nabcdef")}, "left", "left", "left", "up")
	if wide.caret() != 1 {
		t.Errorf("up from column 3 under wide characters: caret = %d, want 1 (after あ)", wide.caret())
	}
}

func TestMovingTheCaretKeepsTheErrorAndEditingClearsIt(t *testing.T) {
	in := &input{text: []rune("abc"), err: "boom"}
	if in = keys(in, "left", "home", "end", "up", "down", "right"); in.err != "boom" {
		t.Errorf("moving the caret cleared the error")
	}
	if in = keys(in, "left", "x"); in.err != "" || string(in.text) != "abxc" {
		t.Errorf("after typing: text = %q err = %q", string(in.text), in.err)
	}
}

func TestArrowsInTheListInputMoveTheCaretNotTheSelection(t *testing.T) {
	f := &fakeActions{}
	m := moveTo(newActing(t, f), 4)
	m, _ = special(m, tea.KeyEnter)
	m = typeText(m, "fix it")
	cursor := m.cursor
	for _, k := range []rune{tea.KeyDown, tea.KeyUp, tea.KeyLeft, tea.KeyLeft} {
		m, _ = special(m, k)
	}
	if m.cursor != cursor || m.listInput() == nil {
		t.Fatalf("an arrow reached the list: cursor %d -> %d, input %v", cursor, m.cursor, m.listInput())
	}
	if before, after := atCursor(t, m); !strings.HasSuffix(before, "Request fix for #4: fix ") || !strings.HasPrefix(after, "it") {
		t.Errorf("the caret is not on the i: %q|%q", before, after)
	}
	if got := lastMessage(m); !strings.HasPrefix(got, "Request fix for #4: fix it") {
		t.Errorf("input line = %q", got)
	}
	m = typeText(m, "all of ")
	next, _ := m.Update(tea.PasteMsg{Content: "\tand "})
	m, cmd := special(next.(Model), tea.KeyEnter)
	settle(t, m, cmd)
	if got := strings.Join(f.calls, ","); got != `RequestFix(4,"fix all of \tand it")` {
		t.Errorf("calls = %s", got)
	}
}

func TestLongInputShowsTheCaretWhenItMovesToTheStart(t *testing.T) {
	m := moveTo(newActing(t, &fakeActions{}), 4)
	next, _ := m.Update(insideMargin(30, 14))
	m, _ = special(next.(Model), tea.KeyEnter)
	m = typeText(m, "BEGIN"+strings.Repeat("x", 60)+"END")
	m, _ = special(m, tea.KeyHome)
	line := strings.Split(strip(m.render()), "\n")
	got := line[len(line)-2]
	if !strings.Contains(got, "BEGIN") || strings.Contains(got, "END") || len([]rune(got)) > 30 {
		t.Errorf("input line = %q", got)
	}
}

func TestInputCaretMovesAndDeletesWholeCharacters(t *testing.T) {
	for _, tc := range []struct {
		name  string
		text  string
		keys  []string
		want  string
		caret int
	}{
		{"left steps over an emoji with its variation selector", "a❤️b", []string{"left", "left", "x"}, "ax❤️b", 2},
		{"delete removes the emoji with its selector", "a❤️b", []string{"home", "right", "delete"}, "ab", 1},
		{"backspace removes a whole flag", "a🇯🇵", []string{"backspace"}, "a", 1},
		{"backspace removes a letter with its combining mark", "aé", []string{"backspace"}, "a", 1},
		{"a mark typed before a letter does not split it", "ab", []string{"left", "́"}, "áb", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := keys(&input{text: []rune(tc.text)}, tc.keys...)
			if got := string(in.text); got != tc.want || in.caret() != tc.caret {
				t.Errorf("text = %q caret = %d, want %q caret %d", got, in.caret(), tc.want, tc.caret)
			}
		})
	}
	// the caret on an emoji is drawn on the whole of it
	m := moveTo(newActing(t, &fakeActions{}), 4)
	m, _ = special(m, tea.KeyEnter)
	next, _ := m.Update(tea.PasteMsg{Content: "a❤️b"})
	m, _ = special(next.(Model), tea.KeyLeft)
	m, _ = special(m, tea.KeyLeft)
	if before, after := atCursor(t, m); !strings.HasSuffix(before, ": a") || !strings.HasPrefix(after, "❤️b") {
		t.Errorf("the caret is not on the emoji: %q|%q", before, after)
	}
}

func TestInputUpAndDownCountATabAsFourColumns(t *testing.T) {
	in := keys(&input{text: []rune("\tab\nxxxxxxx")}, "up", "end", "left", "down")
	if in.caret() != 9 {
		t.Errorf("down from after \\ta (column 5): caret = %d, want 9 (column 5 of the second line)", in.caret())
	}
}

func TestInputCaretOnAWideCharacterAtTheRightEdgeIsShown(t *testing.T) {
	m := moveTo(newActing(t, &fakeActions{}), 4)
	next, _ := m.Update(insideMargin(30, 14))
	m, _ = special(next.(Model), tea.KeyEnter)
	m = typeText(m, strings.Repeat("x", 40)+"あいう")
	for i := 0; i < 3; i++ {
		m, _ = special(m, tea.KeyLeft)
	}
	line := strings.Split(m.render(), "\n")
	got := line[len(line)-2]
	if lipgloss.Width(got) > 30 {
		t.Errorf("input line = %q (width %d)", got, lipgloss.Width(got))
	}
	if _, after := atCursor(t, m); !strings.HasPrefix(after, "あ") {
		t.Errorf("the caret is not on the あ: %q", after)
	}
}

func TestTallInputKeepsTheCaretLineOnTheScreen(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&b, "L%02d\n", i)
	}
	m := moveTo(newActing(t, &fakeActions{}), 4)
	next, _ := m.Update(insideMargin(40, 8))
	m, _ = special(next.(Model), tea.KeyEnter)
	next, _ = m.Update(tea.PasteMsg{Content: b.String() + "END"})
	m = next.(Model)
	for i := 0; i < 20; i++ {
		m, _ = special(m, tea.KeyUp)
	}
	got := strings.Split(strip(m.render()), "\n")
	if len(got) != 8 || !strings.Contains(strings.Join(got, "\n"), "L01") {
		t.Errorf("caret on the first line, the screen is:\n%s", strings.Join(got, "\n"))
	}
	if !strings.HasPrefix(got[len(got)-1], "enter") {
		t.Errorf("the key line is gone: %q", got[len(got)-1])
	}
}
