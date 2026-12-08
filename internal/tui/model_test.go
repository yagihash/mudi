package tui_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/tui"
)

const query = "is:open is:issue label:mudi"

// run executes cmd (if any) and feeds the resulting message to the model,
// without starting a Program.
func run(m tea.Model, cmd tea.Cmd) tea.Model {
	if cmd == nil {
		return m
	}
	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); ok {
		return m
	}
	m, cmd = m.Update(msg)
	return run(m, cmd)
}

func send(m tea.Model, msgs ...tea.Msg) tea.Model {
	for _, msg := range msgs {
		var cmd tea.Cmd
		m, cmd = m.Update(msg)
		m = run(m, cmd)
	}
	return m
}

func key(s string) tea.KeyMsg {
	switch s {
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "ctrl+c":
		return tea.KeyMsg{Type: tea.KeyCtrlC}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func setup(t *testing.T) (tui.Model, *githubtest.Fake) {
	t.Helper()
	fake := githubtest.New(t)
	return tui.New(github.New(fake.Client(), "tok"), query), fake
}

func loaded(t *testing.T, m tui.Model) tea.Model {
	t.Helper()
	return run(m, m.Init())
}

func lines(m tea.Model) []string { return strings.Split(m.View(), "\n") }

func TestLoadingThenList(t *testing.T) {
	m, fake := setup(t)
	fake.AddIssue("octo", "alpha", githubtest.Issue{Title: "First", Labels: []string{"mudi", "bug"}})
	fake.AddIssue("octo", "beta", githubtest.Issue{Title: "Second", Labels: []string{"mudi"}})
	fake.AddIssue("octo", "beta", githubtest.Issue{Title: "Closed", State: "closed", Labels: []string{"mudi"}})

	if v := m.View(); !strings.Contains(v, "Loading") {
		t.Errorf("before load: %q", v)
	}
	v := loaded(t, m).View()
	for _, want := range []string{"2 issues", "> octo/alpha #1 First [mudi, bug]", "  octo/beta #1 Second [mudi]", "q quit"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "Closed") {
		t.Errorf("closed issue listed:\n%s", v)
	}
}

func TestCursorMovesAndClamps(t *testing.T) {
	m, fake := setup(t)
	for _, title := range []string{"A", "B", "C"} {
		fake.AddIssue("o", "r", githubtest.Issue{Title: title, Labels: []string{"mudi"}})
	}
	var tm tea.Model = loaded(t, m)
	tm = send(tm, key("up"))
	if v := tm.View(); !strings.Contains(v, "> o/r #1 A") {
		t.Errorf("up at top moved cursor:\n%s", v)
	}
	tm = send(tm, key("down"), key("j"), key("j"))
	if v := tm.View(); !strings.Contains(v, "> o/r #3 C") {
		t.Errorf("down past end:\n%s", v)
	}
	tm = send(tm, key("k"))
	if v := tm.View(); !strings.Contains(v, "> o/r #2 B") {
		t.Errorf("k:\n%s", v)
	}
	tm = send(tm, key("g"))
	if v := tm.View(); !strings.Contains(v, "> o/r #1 A") {
		t.Errorf("g:\n%s", v)
	}
	tm = send(tm, key("G"))
	if v := tm.View(); !strings.Contains(v, "> o/r #3 C") {
		t.Errorf("G:\n%s", v)
	}
}

func TestScrolls(t *testing.T) {
	m, fake := setup(t)
	for i := 1; i <= 10; i++ {
		fake.AddIssue("o", "r", githubtest.Issue{Title: fmt.Sprintf("T%d", i), Labels: []string{"mudi"}})
	}
	tm := send(loaded(t, m), tea.WindowSizeMsg{Width: 80, Height: 6}) // 4 rows
	if v := tm.View(); !strings.Contains(v, "T4") || strings.Contains(v, "T5") {
		t.Errorf("initial window:\n%s", v)
	}
	if n := len(lines(tm)); n > 6 {
		t.Errorf("view has %d lines, screen has 6", n)
	}
	tm = send(tm, key("G"))
	v := tm.View()
	if !strings.Contains(v, "> o/r #10 T10") || strings.Contains(v, "T6") || !strings.Contains(v, "T7") {
		t.Errorf("after G:\n%s", v)
	}
	tm = send(tm, key("g"))
	if v := tm.View(); !strings.Contains(v, "> o/r #1 T1") || strings.Contains(v, "T5") {
		t.Errorf("after g:\n%s", v)
	}
	tm = send(tm, tea.KeyMsg{Type: tea.KeyPgDown})
	if v := tm.View(); !strings.Contains(v, "> o/r #5 T5") {
		t.Errorf("after pgdn:\n%s", v)
	}
}

func TestEmpty(t *testing.T) {
	m, _ := setup(t)
	v := loaded(t, m).View()
	if !strings.Contains(v, "No issues found.") {
		t.Errorf("empty view:\n%s", v)
	}
}

type failTransport struct{}

func (failTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("boom")
}

func TestError(t *testing.T) {
	c := github.New(&http.Client{Transport: failTransport{}}, "tok")
	v := loaded(t, tui.New(c, query)).View()
	if !strings.Contains(v, "Error:") || !strings.Contains(v, "boom") {
		t.Errorf("error view:\n%s", v)
	}
}

func TestQuit(t *testing.T) {
	m, fake := setup(t)
	fake.AddIssue("o", "r", githubtest.Issue{Title: "A", Labels: []string{"mudi"}})
	for _, k := range []tea.KeyMsg{key("q"), key("ctrl+c")} {
		_, cmd := loaded(t, m).Update(k)
		if cmd == nil {
			t.Fatalf("%v: no command", k)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Errorf("%v: not quit", k)
		}
	}
}

func TestOpenAndBack(t *testing.T) {
	m, fake := setup(t)
	fake.AddIssue("o", "r", githubtest.Issue{Title: "A", Body: "body of A", Labels: []string{"mudi"}})
	fake.AddIssue("o", "r", githubtest.Issue{Title: "B", Body: "body of B\nsecond line", Labels: []string{"mudi"}})
	tm := send(loaded(t, m), key("down"), key("enter"))
	v := tm.View()
	for _, want := range []string{"o/r #2 B", "https://github.com/o/r/issues/2", "body of B", "second line", "esc back"} {
		if !strings.Contains(v, want) {
			t.Errorf("detail missing %q:\n%s", want, v)
		}
	}
	if strings.Contains(v, "body of A") {
		t.Errorf("wrong issue:\n%s", v)
	}
	tm = send(tm, key("esc"))
	if v := tm.View(); !strings.Contains(v, "2 issues") || !strings.Contains(v, "> o/r #2 B") {
		t.Errorf("after esc cursor should stay on B:\n%s", v)
	}
}

func TestEmptyBody(t *testing.T) {
	m, fake := setup(t)
	fake.AddIssue("o", "r", githubtest.Issue{Title: "A", Labels: []string{"mudi"}})
	if v := send(loaded(t, m), key("enter")).View(); !strings.Contains(v, "(no description)") {
		t.Errorf("view:\n%s", v)
	}
}

func TestBodyScrollsAndWraps(t *testing.T) {
	m, fake := setup(t)
	var body []string
	for i := 1; i <= 20; i++ {
		body = append(body, fmt.Sprintf("line%d", i))
	}
	body = append(body, "abcdefghijklmnopqrstuvwxyz")
	fake.AddIssue("o", "r", githubtest.Issue{Title: "A", Body: strings.Join(body, "\n"), Labels: []string{"mudi"}})
	tm := send(loaded(t, m), tea.WindowSizeMsg{Width: 10, Height: 8}, key("enter")) // 5 body rows
	if v := tm.View(); !strings.Contains(v, "line5") || strings.Contains(v, "line6") {
		t.Errorf("top:\n%s", v)
	}
	if n := len(lines(tm)); n > 8 {
		t.Errorf("%d lines on an 8-line screen", n)
	}
	tm = send(tm, key("j"))
	if v := tm.View(); !strings.Contains(v, "line6") || strings.Contains(v, "line1\n") {
		t.Errorf("after j:\n%s", v)
	}
	tm = send(tm, key("G"))
	v := tm.View()
	if !strings.Contains(v, "abcdefghij\nklmnopqrst\nuvwxyz") {
		t.Errorf("wrapped end:\n%s", v)
	}
	tm = send(tm, key("j"), key("j"))
	if v2 := tm.View(); v2 != v {
		t.Errorf("scrolled past the end:\n%s", v2)
	}
	tm = send(tm, key("g"))
	if v := tm.View(); !strings.Contains(v, "line1\n") {
		t.Errorf("after g:\n%s", v)
	}
}

func TestReload(t *testing.T) {
	m, fake := setup(t)
	fake.AddIssue("o", "r", githubtest.Issue{Title: "A", Labels: []string{"mudi"}})
	var tm tea.Model = loaded(t, m)
	fake.AddIssue("o", "r", githubtest.Issue{Title: "B", Labels: []string{"mudi"}})

	tm, cmd := tm.Update(key("r"))
	if v := tm.View(); !strings.Contains(v, "Loading") {
		t.Errorf("reload should show loading:\n%s", v)
	}
	tm = run(tm, cmd)
	if v := tm.View(); !strings.Contains(v, "2 issues") || !strings.Contains(v, "o/r #2 B") {
		t.Errorf("after reload:\n%s", v)
	}
}

func TestReloadFromEmptyAndError(t *testing.T) {
	m, fake := setup(t)
	tm := loaded(t, m)
	fake.AddIssue("o", "r", githubtest.Issue{Title: "A", Labels: []string{"mudi"}})
	tm = send(tm, key("r"))
	if v := tm.View(); !strings.Contains(v, "o/r #1 A") {
		t.Errorf("reload from empty:\n%s", v)
	}

	c := github.New(&http.Client{Transport: failTransport{}}, "tok")
	tm = send(loaded(t, tui.New(c, query)), key("r"))
	if v := tm.View(); !strings.Contains(v, "Error:") || !strings.Contains(v, "r reload") {
		t.Errorf("reload from error:\n%s", v)
	}
}

func TestStaleLoadIgnored(t *testing.T) {
	m, fake := setup(t)
	fake.AddIssue("o", "r", githubtest.Issue{Title: "A", Labels: []string{"mudi"}})
	tm := loaded(t, m)
	stale := m.Init() // a load started before the reload
	tm, cmd := tm.Update(key("r"))
	fake.AddIssue("o", "r", githubtest.Issue{Title: "B", Labels: []string{"mudi"}})
	tm, _ = tm.Update(stale())
	if v := tm.View(); !strings.Contains(v, "Loading") {
		t.Errorf("stale result applied:\n%s", v)
	}
	tm = run(tm, cmd)
	if v := tm.View(); !strings.Contains(v, "2 issues") {
		t.Errorf("fresh result:\n%s", v)
	}
}

func handoffModel(t *testing.T, h tui.Handoff) tea.Model {
	t.Helper()
	fake := githubtest.New(t)
	fake.AddIssue("o", "r", githubtest.Issue{Title: "A", Labels: []string{"mudi"}})
	fake.AddIssue("o", "r", githubtest.Issue{Title: "B", Labels: []string{"mudi"}})
	m := tui.New(github.New(fake.Client(), "tok"), query, tui.WithHandoff(h))
	return loaded(t, m)
}

func TestStartCallsHandoffWithSelectedIssue(t *testing.T) {
	var got []github.Issue
	h := func(_ context.Context, is github.Issue) (string, error) {
		got = append(got, is)
		return "pane w1:p1", nil
	}
	tm := send(handoffModel(t, h), key("down"), key("s"))
	if len(got) != 1 || got[0].Title != "B" || got[0].Repo.String() != "o/r" {
		t.Fatalf("handoff calls = %+v", got)
	}
	v := tm.View()
	if !strings.Contains(v, "Started #2: pane w1:p1") || !strings.Contains(v, "2 issues") {
		t.Errorf("after success:\n%s", v)
	}
	// The notice goes away on the next key.
	if v := send(tm, key("down")).View(); strings.Contains(v, "Started") {
		t.Errorf("notice stayed:\n%s", v)
	}
}

func TestStartFromDetail(t *testing.T) {
	var got []github.Issue
	h := func(_ context.Context, is github.Issue) (string, error) {
		got = append(got, is)
		return "ok", nil
	}
	tm := send(handoffModel(t, h), key("enter"), key("s"))
	if len(got) != 1 || got[0].Title != "A" {
		t.Fatalf("handoff calls = %+v", got)
	}
	if v := tm.View(); !strings.Contains(v, "Started #1: ok") {
		t.Errorf("view:\n%s", v)
	}
}

func TestStartFailureShownAndBackToList(t *testing.T) {
	h := func(context.Context, github.Issue) (string, error) { return "", errors.New("herdr: boom") }
	tm := send(handoffModel(t, h), key("enter"), key("s"))
	if v := tm.View(); !strings.Contains(v, "Failed to start #1: herdr: boom") {
		t.Fatalf("view:\n%s", v)
	}
	v := send(tm, key("esc")).View()
	if !strings.Contains(v, "2 issues") || strings.Contains(v, "Failed") {
		t.Errorf("did not return to the list:\n%s", v)
	}
}

func TestStartShowsProgressAndIgnoresKeysMeanwhile(t *testing.T) {
	calls := 0
	h := func(context.Context, github.Issue) (string, error) { calls++; return "ok", nil }
	var tm tea.Model = handoffModel(t, h)
	tm, cmd := tm.Update(key("s"))
	if cmd == nil || !strings.Contains(tm.View(), "Starting #1") {
		t.Fatalf("no progress shown:\n%s", tm.View())
	}
	if tm, c := tm.Update(key("s")); c != nil || calls != 0 {
		t.Errorf("second start accepted: %v", tm.View())
	}
	tm = run(tm, cmd)
	if calls != 1 || !strings.Contains(tm.View(), "Started #1") {
		t.Errorf("calls = %d\n%s", calls, tm.View())
	}
}

func TestStartWithoutHandoffDoesNothing(t *testing.T) {
	m, fake := setup(t)
	fake.AddIssue("o", "r", githubtest.Issue{Title: "A", Labels: []string{"mudi"}})
	tm := loaded(t, m)
	if _, cmd := tm.Update(key("s")); cmd != nil {
		t.Error("start without a handoff returned a command")
	}
}

// blockingSource blocks in Search until its context is cancelled.
type blockingSource struct{ ctxs chan context.Context }

func (b blockingSource) Search(ctx context.Context, _ string) (github.SearchResult, error) {
	b.ctxs <- ctx
	<-ctx.Done()
	return github.SearchResult{}, ctx.Err()
}

func TestQuitWhileLoadingCancelsAndQuits(t *testing.T) {
	src := blockingSource{ctxs: make(chan context.Context, 1)}
	m := tui.New(src, query)
	done := make(chan tea.Msg)
	go func() { done <- m.Init()() }()
	ctx := <-src.ctxs
	_, cmd := m.Update(key("q"))
	if cmd == nil {
		t.Fatal("no command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Error("not quit")
	}
	<-done
	if ctx.Err() == nil {
		t.Error("load not cancelled")
	}
}

func TestReloadWhileLoadingCancelsPreviousLoad(t *testing.T) {
	src := blockingSource{ctxs: make(chan context.Context, 2)}
	m := tui.New(src, query)
	first := make(chan tea.Msg)
	go func() { first <- m.Init()() }()
	ctx1 := <-src.ctxs
	tm, cmd := m.Update(key("r"))
	if cmd == nil {
		t.Fatal("reload while loading ignored")
	}
	if ctx1.Err() == nil {
		t.Error("previous load not cancelled")
	}
	// The cancelled load's result is dropped.
	tm, _ = tm.Update(<-first)
	if !strings.Contains(tm.View(), "Loading") {
		t.Errorf("stale result applied:\n%s", tm.View())
	}
	second := make(chan tea.Msg)
	go func() { second <- cmd() }()
	ctx2 := <-src.ctxs
	if ctx2.Err() != nil {
		t.Error("new load cancelled")
	}
	tm.Update(key("q"))
	<-second
}

func TestQuitDuringHandoffCancelsAndWaits(t *testing.T) {
	started := make(chan struct{})
	h := func(ctx context.Context, _ github.Issue) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}
	tm, cmd := handoffModel(t, h).Update(key("s"))
	res := make(chan tea.Msg)
	go func() { res <- cmd() }()
	<-started
	tm, qcmd := tm.Update(key("q"))
	if qcmd != nil {
		t.Fatalf("quit immediately: %v", qcmd())
	}
	if v := tm.View(); !strings.Contains(v, "Handing over") {
		t.Errorf("no waiting notice:\n%s", v)
	}
	// Other keys do not clear the notice.
	tm, _ = tm.Update(key("down"))
	if !strings.Contains(tm.View(), "Handing over") {
		t.Error("notice cleared")
	}
	_, qcmd = tm.Update(<-res)
	if qcmd == nil {
		t.Fatal("did not quit after the handoff stopped")
	}
	if _, ok := qcmd().(tea.QuitMsg); !ok {
		t.Error("not quit")
	}
}

func TestReloadIgnoredDuringHandoff(t *testing.T) {
	h := func(context.Context, github.Issue) (string, error) { return "ok", nil }
	tm, cmd := handoffModel(t, h).Update(key("s"))
	tm, c := tm.Update(key("r"))
	if c != nil || strings.Contains(tm.View(), "Loading") || !strings.Contains(tm.View(), "Starting #1") {
		t.Errorf("reload not ignored:\n%s", tm.View())
	}
	if v := run(tm, cmd).View(); !strings.Contains(v, "Started #1") {
		t.Errorf("view:\n%s", v)
	}
}

func TestControlCharsStripped(t *testing.T) {
	m, fake := setup(t)
	fake.AddIssue("o", "r", githubtest.Issue{
		Title:  "ti\x1b[31mtle\r\nx\u009b",
		Body:   "a\x1b]0;pwn\x07b\r\nc\td\rf\x7f",
		Labels: []string{"mudi", "la\x1b[2Jbel"},
	})
	tm := send(loaded(t, m), tea.WindowSizeMsg{Width: 80, Height: 10})
	list := tm.View()
	if strings.ContainsAny(list, "\x1b\x07\x7f\u009b") || !strings.Contains(list, "ti[31mtle x") || !strings.Contains(list, "la[2Jbel") {
		t.Errorf("list:\n%q", list)
	}
	detail := send(tm, key("enter")).View()
	if strings.ContainsAny(detail, "\x1b\x07\x7f\u009b\r") {
		t.Errorf("detail:\n%q", detail)
	}
	if !strings.Contains(detail, "a]0;pwnb\nc d") {
		t.Errorf("body newline/tab handling:\n%q", detail)
	}
}

// bodyView opens an issue with the given body on a screen of the given size
// and returns the view's lines.
func bodyView(t *testing.T, body string, width, height int) []string {
	t.Helper()
	m, fake := setup(t)
	fake.AddIssue("o", "r", githubtest.Issue{Title: "A", Body: body, Labels: []string{"mudi"}})
	tm := send(loaded(t, m), tea.WindowSizeMsg{Width: width, Height: height}, key("enter"))
	return lines(tm)
}

func TestWrapCountsDisplayWidth(t *testing.T) {
	const (
		acute = "é" // e + combining acute: one column
		zwsp  = "​"
	)
	tests := []struct {
		name  string
		body  string
		width int
		want  []string // body lines that must appear, in order
	}{
		{"combining marks stay with their base", strings.Repeat(acute, 5), 4, []string{strings.Repeat(acute, 4), acute}},
		{"zero-width characters take no column", "a" + zwsp + "b" + zwsp + "c" + zwsp + "d", 4, []string{"a" + zwsp + "b" + zwsp + "c" + zwsp + "d"}},
		{"full-width characters take two columns", "日本語日本", 4, []string{"日本", "語日", "本"}},
		{"a wide character wider than the screen", "日本", 1, []string{"日", "本"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := bodyView(t, tt.body, tt.width, 20)
			if len(got) < 3+len(tt.want) {
				t.Fatalf("too few lines: %q", got)
			}
			body := got[2 : 2+len(tt.want)]
			for i := range tt.want {
				if body[i] != tt.want[i] {
					t.Errorf("line %d = %q, want %q", i, body[i], tt.want[i])
				}
			}
		})
	}
}

func TestTruncateCountsDisplayWidth(t *testing.T) {
	m, fake := setup(t)
	fake.AddIssue("o", "r", githubtest.Issue{Title: "日本語日本語", Labels: []string{"mudi"}})
	tm := send(loaded(t, m), tea.WindowSizeMsg{Width: 13, Height: 5})
	// "> o/r #1 " is 9 columns, leaving room for two full-width characters.
	if got := lines(tm)[1]; got != "> o/r #1 日本" {
		t.Errorf("row = %q", got)
	}
}

func TestViewFitsTinyScreens(t *testing.T) {
	for h := 1; h <= 4; h++ {
		m, fake := setup(t)
		for _, title := range []string{"A", "B", "C"} {
			fake.AddIssue("o", "r", githubtest.Issue{Title: title, Body: "one\ntwo\nthree", Labels: []string{"mudi"}})
		}
		tm := send(loaded(t, m), tea.WindowSizeMsg{Width: 20, Height: h})
		if n := len(lines(tm)); n > h {
			t.Errorf("list: %d lines on a %d-line screen:\n%s", n, h, tm.View())
		}
		tm = send(tm, key("enter"))
		if n := len(lines(tm)); n > h {
			t.Errorf("detail: %d lines on a %d-line screen:\n%s", n, h, tm.View())
		}
	}
}

func TestListHeaderSaysWhenResultsAreTruncated(t *testing.T) {
	m, fake := setup(t)
	for i := 0; i < 1001; i++ {
		fake.AddIssue("octo", "a", githubtest.Issue{Title: "t", Labels: []string{"mudi"}})
	}
	tm := loaded(t, m)
	if first := lines(tm)[0]; !strings.Contains(first, "1000 of 1001 issues") {
		t.Errorf("header = %q", first)
	}
}
