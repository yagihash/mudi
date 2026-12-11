package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/yagihash/mudi/internal/sessionlog"
	"github.com/yagihash/mudi/internal/state"
)

// settleModel feeds the messages of cmd back to m, like the Bubble Tea runtime.
// These screens have no timer, so every command ends.
func settleModel(m Model, cmd tea.Cmd) Model {
	if cmd == nil {
		return m
	}
	switch msg := cmd().(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			m = settleModel(m, c)
		}
	default:
		next, c := m.Update(msg)
		m = settleModel(next.(Model), c)
	}
	return m
}

func sized(m Model, w, h int) Model {
	next, _ := m.Update(insideMargin(w, h))
	return next.(Model)
}

func TestFailedReloadKeepsTheListAndShowsTheError(t *testing.T) {
	var mu sync.Mutex
	fail := false
	list := func(context.Context) ([]state.Issue, error) {
		mu.Lock()
		defer mu.Unlock()
		if fail {
			return nil, errors.New("boom")
		}
		return issuesAllSections(t), nil
	}
	m := sized(settleModel(newTest(list), newTest(list).Init()), 80, 20)
	mu.Lock()
	fail = true
	mu.Unlock()
	m, cmd := press(m, "r")
	m = settleModel(m, cmd)
	got := strip(m.render())
	for _, want := range []string{"in review", "fresh", "working", "done one", "could not read: boom"} {
		if !strings.Contains(got, want) {
			t.Errorf("screen lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "reloading") {
		t.Errorf("still reloading:\n%s", got)
	}
}

func TestAReadThatHangsEndsWithAnError(t *testing.T) {
	old := readTimeout
	readTimeout = 20 * time.Millisecond
	t.Cleanup(func() { readTimeout = old })
	first := true
	list := func(ctx context.Context) ([]state.Issue, error) {
		if first {
			first = false
			return issuesAllSections(t), nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	m := New(list, Options{})
	m = settleModel(m, m.Init())
	m, cmd := press(m, "r")
	if !strings.Contains(strip(m.render()), "reloading…") {
		t.Fatalf("no reloading message:\n%s", strip(m.render()))
	}
	m = settleModel(m, cmd)
	got := strip(m.render())
	if strings.Contains(got, "reloading") || !strings.Contains(got, "could not read") || !strings.Contains(got, "fresh") {
		t.Errorf("hung read did not end with the error and the old list:\n%s", got)
	}
	if m.loading {
		t.Error("still loading")
	}
}

func TestScreenIsNeverHigherThanTheTerminal(t *testing.T) {
	q, err := state.NeedsInput("which?")
	if err != nil {
		t.Fatal(err)
	}
	is := append(issuesAllSections(t), state.Issue{Number: 8, Title: "asks a long long long long long question title", Session: q})
	for _, w := range []int{60, 120} {
		for h := 1; h <= 8; h++ {
			m := newTest(listOf(is, nil))
			m = sized(settleModel(m, m.Init()), w, h)
			if n := len(strings.Split(m.render(), "\n")); n > h {
				t.Errorf("width %d height %d: %d lines", w, h, n)
			}
		}
	}
	m := newTest(listOf(is, nil))
	m = sized(settleModel(m, m.Init()), 80, 1)
	if got := strip(m.render()); !strings.Contains(got, "quit") {
		t.Errorf("height 1 lost the key line: %q", got)
	}
}

func TestSectionHeaderStaysWithItsFirstRow(t *testing.T) {
	var is []state.Issue
	for i := 1; i <= 4; i++ {
		is = append(is, state.Issue{Number: i, Title: fmt.Sprintf("fresh%d", i)})
	}
	for i := 5; i <= 8; i++ {
		is = append(is, state.Issue{Number: i, Title: fmt.Sprintf("busy%d", i), Session: state.Running()})
	}
	m := newTest(listOf(is, nil))
	m = sized(settleModel(m, m.Init()), 80, 7) // 4 lines of list
	for i := 0; i < 4; i++ {
		m, _ = press(m, "j")
	}
	got := strip(m.render())
	if !strings.Contains(got, "In progress 4") || !strings.Contains(got, "busy5") {
		t.Errorf("cursor on the first row of a section without its header:\n%s", got)
	}
}

func TestAnswerBoxIsInViewOnALowTerminal(t *testing.T) {
	q, err := state.NeedsInput("which?")
	if err != nil {
		t.Fatal(err)
	}
	var subs []state.SubIssue
	for i := 1; i <= 6; i++ {
		subs = append(subs, state.SubIssue{Number: 100 + i, ClosedBy: &state.PR{
			URL: fmt.Sprintf("https://github.com/o/r/pull/%d", i), State: state.PROpen}})
	}
	is := state.Issue{Number: 1, Session: q, SubIssues: subs,
		Title: strings.Repeat("a very long title ", 12)}
	for _, h := range []int{8, 10, 12, 16} {
		m := New(listOf([]state.Issue{is}, nil), Options{})
		m = sized(settleModel(m, m.Init()), 120, h)
		got := strip(m.render())
		if !strings.Contains(got, "Claude is waiting for your answer") {
			t.Errorf("height %d: no box:\n%s", h, got)
		}
		if n := len(strings.Split(got, "\n")); n > h {
			t.Errorf("height %d: %d lines", h, n)
		}
	}
}

func TestLogIsReadByACommandAndOnlyForTheSelectedIssue(t *testing.T) {
	var mu sync.Mutex
	var reads []int
	opts := Options{Log: func(is state.Issue) ([]sessionlog.Entry, error) {
		mu.Lock()
		reads = append(reads, is.Number)
		mu.Unlock()
		return []sessionlog.Entry{{Kind: sessionlog.Read, Text: fmt.Sprintf("log of %d", is.Number)}}, nil
	}}
	is := []state.Issue{{Number: 1, Title: "a"}, {Number: 2, Title: "b"}}
	m := New(listOf(is, nil), opts)
	m = sized(m, 120, 20)
	next, cmd := m.Update(m.Init()())
	m = next.(Model)
	mu.Lock()
	if len(reads) != 0 {
		t.Errorf("Update read the log itself: %v", reads)
	}
	mu.Unlock()
	if cmd == nil {
		t.Fatal("no command to read the log")
	}
	// the log of #1 arrives after the selection moved to #2: it is dropped
	stale := cmd()
	m, cmd2 := press(m, "j")
	next, _ = m.Update(stale)
	m = next.(Model)
	if strings.Contains(strip(m.render()), "log of 1") {
		t.Errorf("stale log shown:\n%s", strip(m.render()))
	}
	m = settleModel(m, cmd2)
	if got := strip(m.render()); !strings.Contains(got, "log of 2") {
		t.Errorf("log of the selected issue missing:\n%s", got)
	}
}

// insideMargin is the window size whose room inside the margin is w x h, so a
// test of the screen's own layout can ignore the margin.
func insideMargin(w, h int) tea.WindowSizeMsg {
	return tea.WindowSizeMsg{Width: w + 2*marginX, Height: h + 2*marginY}
}

// rawSized is the terminal of exactly w x h, margin and all.
func rawSized(m Model, w, h int) Model {
	next, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return next.(Model)
}
