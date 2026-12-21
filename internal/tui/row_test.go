package tui

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yagihash/mudi/internal/state"
)

func strip(s string) string { return ansi.Strip(s) }

// colOf is the display column where sub starts in s.
func colOf(s, sub string) int {
	i := strings.Index(s, sub)
	if i < 0 {
		return -1
	}
	return lipgloss.Width(s[:i])
}

func mustNeedsInput(t *testing.T) state.Session {
	t.Helper()
	s, err := state.NeedsInput("which?")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mustEnded(t *testing.T, o state.Outcome) state.Session {
	t.Helper()
	s, err := state.Ended(o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestColumnsAlignWhateverTheCursorAndDigits(t *testing.T) {
	issues := []state.Issue{
		{Number: 7, Title: "short"},
		{Number: 123, Title: "other", Session: state.Running(),
			SubIssues: []state.SubIssue{{Number: 1, Closed: true}, {Number: 2}}},
	}
	l := NewLayout(issues, 100)
	rows := []string{
		strip(l.Row(issues[0], false)), strip(l.Row(issues[0], true)),
		strip(l.Row(issues[1], false)), strip(l.Row(issues[1], true)),
	}
	for _, r := range rows {
		if w := lipgloss.Width(r); w != 100 {
			t.Errorf("row width = %d, want 100: %q", w, r)
		}
	}
	// the title starts at the same place in every row
	col := colOf(rows[0], "short")
	for i, r := range rows[:2] {
		if got := colOf(r, "short"); got != col {
			t.Errorf("row %d: title at %d, want %d", i, got, col)
		}
	}
	if a, b := colOf(rows[2], "other"), colOf(rows[0], "short"); a != b {
		t.Errorf("title of #123 at %d, of #7 at %d", a, b)
	}
	if !strings.Contains(rows[1], cursorMark) || strings.Contains(rows[0], cursorMark) {
		t.Errorf("cursor mark: %q / %q", rows[1], rows[0])
	}
}

func TestLongTitleIsCutWithEllipsisByDisplayWidth(t *testing.T) {
	is := state.Issue{Number: 1, Title: strings.Repeat("日本語", 30)}
	l := NewLayout([]state.Issue{is}, 60)
	r := strip(l.Row(is, false))
	if !strings.Contains(r, "…") {
		t.Errorf("no ellipsis: %q", r)
	}
	if w := lipgloss.Width(r); w != 60 {
		t.Errorf("width = %d, want 60", w)
	}
}

func TestNarrowWidthDoesNotOverflow(t *testing.T) {
	is := state.Issue{Number: 99, Title: "a title", Session: mustNeedsInput(t)}
	for _, w := range []int{5, 20, 40} {
		l := NewLayout([]state.Issue{is}, w)
		if got := lipgloss.Width(l.Row(is, true)); got > w {
			t.Errorf("width %d: row is %d wide", w, got)
		}
	}
}

func TestControlCharactersOfATitleAreDropped(t *testing.T) {
	is := state.Issue{Number: 1, Title: "a\x1b[31mb\nc\x07"}
	r := strip(NewLayout([]state.Issue{is}, 80).Row(is, false))
	if strings.ContainsAny(r, "\x1b\x07\n") {
		t.Errorf("control characters in row: %q", r)
	}
}

func TestCells(t *testing.T) {
	merged := &state.PR{URL: "m", State: state.PRMerged}
	merged2 := &state.PR{URL: "m2", State: state.PRMerged}
	open := &state.PR{URL: "o", State: state.PROpen}
	closedPR := &state.PR{URL: "c", State: state.PRClosed}
	tests := []struct {
		name string
		is   state.Issue
		cell func(state.Issue) cell
		want cell
	}{
		{"not started", state.Issue{}, sessionCell, cell{empty, toneMuted}},
		{"running", state.Issue{Session: state.Running()}, sessionCell, cell{"● running", toneBusy}},
		{"queued", state.Issue{Session: state.Queued()}, sessionCell, cell{"◌ queued", toneQueued}},
		{"needs input", state.Issue{Session: mustNeedsInput(t)}, sessionCell, cell{"◐ needs input", toneNeedsInput}},
		{"ended", state.Issue{Session: mustEnded(t, state.Commented)}, sessionCell, cell{"○ ended", toneMuted}},
		{"opened", state.Issue{Session: mustEnded(t, state.PRsOpened)}, outcomeCell, cell{empty, toneMuted}},
		{"opened, PR open", state.Issue{Session: mustEnded(t, state.PRsOpened), SubIssues: []state.SubIssue{{ClosedBy: open}}}, outcomeCell, cell{empty, toneMuted}},
		{"commented", state.Issue{Session: mustEnded(t, state.Commented)}, outcomeCell, cell{"Commented", toneGood}},
		{"needs human", state.Issue{Session: mustEnded(t, state.NeedsHuman)}, outcomeCell, cell{"Needs human", toneAttention}},
		{"unclear", state.Issue{Session: mustEnded(t, state.Unclear)}, outcomeCell, cell{"Unclear", toneAttention}},
		{"failed", state.Issue{Session: mustEnded(t, state.Failed)}, outcomeCell, cell{"Failed", toneAttention}},
		{"stopped", state.Issue{Session: mustEnded(t, state.Stopped)}, outcomeCell, cell{"Stopped", toneAttention}},
		{"rejected", state.Issue{Session: mustEnded(t, state.Rejected)}, outcomeCell, cell{"Rejected", toneMuted}},
		{"no outcome", state.Issue{Session: state.Running()}, outcomeCell, cell{empty, toneMuted}},
		{"pr open", state.Issue{SubIssues: []state.SubIssue{{ClosedBy: open}}}, prCell, cell{"open", toneBusy}},
		{"pr merged", state.Issue{SubIssues: []state.SubIssue{{ClosedBy: merged}}}, prCell, cell{"1/1 done", toneGood}},
		{"pr merged all", state.Issue{SubIssues: []state.SubIssue{{ClosedBy: merged}, {ClosedBy: merged2}}}, prCell, cell{"2/2 done", toneGood}},
		{"pr merged, next sub has no PR", state.Issue{SubIssues: []state.SubIssue{{Closed: true, ClosedBy: merged}, {}}}, prCell, cell{"1/2 done", toneBusy}},
		{"pr none, open sub", state.Issue{SubIssues: []state.SubIssue{{}}}, prCell, cell{empty, toneMuted}},
		{"pr wide", state.Issue{SubIssues: manySubs(12)}, prCell, cell{"12/12 done", toneGood}},
		{"pr partly", state.Issue{SubIssues: []state.SubIssue{{ClosedBy: merged}, {ClosedBy: open}}}, prCell, cell{"1/2 done", toneBusy}},
		{"pr open, sub closed by hand", state.Issue{SubIssues: []state.SubIssue{{Closed: true, ClosedBy: open}}}, prCell, cell{"1/1 done", toneGood}},
		{"pr closed unmerged, sub closed by hand", state.Issue{SubIssues: []state.SubIssue{{Closed: true, ClosedBy: closedPR}}}, prCell, cell{"1/1 done", toneGood}},
		{"pr merged and open, subs closed", state.Issue{SubIssues: []state.SubIssue{{Closed: true, ClosedBy: merged}, {Closed: true, ClosedBy: open}}}, prCell, cell{"2/2 done", toneGood}},
		{"pr open, sub closed by hand, next sub has no PR", state.Issue{SubIssues: []state.SubIssue{{Closed: true, ClosedBy: open}, {}}}, prCell, cell{"1/2 done", toneBusy}},
		{"pr closed unmerged, sub open", state.Issue{SubIssues: []state.SubIssue{{ClosedBy: closedPR}}}, prCell, cell{"open", toneBusy}},
		{"pr open closing a closed and an open sub", state.Issue{SubIssues: []state.SubIssue{{Closed: true, ClosedBy: open}, {ClosedBy: open}}}, prCell, cell{"open", toneBusy}},
		{"sub closed by hand with an open PR", state.Issue{SubIssues: []state.SubIssue{{Closed: true, ClosedBy: open}}}, subCell, cell{"1/1", toneGood}},
		{"sub partly", state.Issue{SubIssues: []state.SubIssue{{Closed: true}, {}}}, subCell, cell{"1/2", toneBusy}},
		{"sub all", state.Issue{SubIssues: []state.SubIssue{{Closed: true}}}, subCell, cell{"1/1", toneGood}},
		{"sub none", state.Issue{}, subCell, cell{empty, toneMuted}},
	}
	for _, tt := range tests {
		if got := tt.cell(tt.is); got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestNeedsInputIsInvertedOnYellow(t *testing.T) {
	is := state.Issue{Number: 1, Title: "t", Session: mustNeedsInput(t)}
	r := NewLayout([]state.Issue{is}, 80).Row(is, false)
	i := strings.Index(r, "◐ needs input")
	if i < 0 {
		t.Fatalf("no needs input in %q", r)
	}
	// the escape sequence just before the text sets a black text on a yellow ground
	head := r[:i]
	if !strings.Contains(head, "48;5;220") || !strings.Contains(head, "30;") {
		t.Errorf("needs input is not black on yellow: %q", head)
	}
}

func TestEmojiWithVariationSelectorDoesNotBreakTheRow(t *testing.T) {
	for _, title := range []string{strings.Repeat("❤️", 8), strings.Repeat("☺️", 6), "a" + strings.Repeat("❤️", 30)} {
		is := state.Issue{Number: 1, Title: title}
		for w := 20; w <= 80; w++ {
			l := NewLayout([]state.Issue{is}, w)
			r := strip(l.Row(is, false)) // must not panic
			if got := lipgloss.Width(r); got > w {
				t.Fatalf("title %q width %d: row is %d wide", title, w, got)
			}
		}
	}
}

func manySubs(n int) []state.SubIssue {
	subs := make([]state.SubIssue, n)
	for i := range subs {
		subs[i] = state.SubIssue{Closed: true, ClosedBy: &state.PR{URL: fmt.Sprint("pr", i), State: state.PRMerged}}
	}
	return subs
}
