package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// atCursor is the line of the screen the terminal's cursor is on, cut at the
// cursor: the text before it and the text from it to the end of the line. It
// fails the test when the cursor is hidden, is not a bar, or is not at the
// start of a character.
func atCursor(t *testing.T, m Model) (before, after string) {
	t.Helper()
	v := m.View()
	c := v.Cursor
	if c == nil {
		t.Fatalf("the cursor is hidden:\n%s", strip(v.Content))
	}
	if c.Shape != tea.CursorBar {
		t.Errorf("cursor shape = %v, want a bar", c.Shape)
	}
	lines := strings.Split(strip(v.Content), "\n")
	if c.Y < 0 || c.Y >= len(lines) {
		t.Fatalf("cursor line %d is off the %d lines of the screen", c.Y, len(lines))
	}
	if m.termWidth > 0 && (c.X < 0 || c.X >= m.termWidth) {
		t.Fatalf("cursor column %d is off the %d columns of the terminal", c.X, m.termWidth)
	}
	line := lines[c.Y]
	if w := lipgloss.Width(line); w < c.X {
		line += strings.Repeat(" ", c.X-w) // the column kept for the caret at the end
	}
	before = ansi.Truncate(line, c.X, "")
	if lipgloss.Width(before) != c.X {
		t.Fatalf("cursor column %d is inside a character of %q", c.X, line)
	}
	return before, line[len(before):]
}

func noCursor(t *testing.T, m Model) {
	t.Helper()
	if c := m.View().Cursor; c != nil {
		t.Errorf("cursor shown at %+v with no input open:\n%s", *c, strip(m.View().Content))
	}
}

func TestCursorIsHiddenWithoutAnInput(t *testing.T) {
	m := moveTo(newActing(t, &fakeActions{}), 4)
	noCursor(t, m)
	p := sized(planModel(t, "# Plan\n\nstep one", &fakeActions{}), 80, 12)
	if p.planScreen() == nil {
		t.Fatal("the plan screen is not open")
	}
	noCursor(t, p)
}

func TestCursorIsAtTheCaretOfTheListInput(t *testing.T) {
	m := moveTo(newActing(t, &fakeActions{}), 4)
	m, _ = special(m, tea.KeyEnter)
	// the margin is marginX columns and marginY lines; the input is on the line
	// over the key line
	if c := m.View().Cursor; c == nil || c.X != marginX+lipgloss.Width("Request fix for #4: ") || c.Y != marginY+14-2 {
		t.Errorf("cursor of an empty input = %+v", c)
	}
	m = typeText(m, "日本語の修正")
	for i := 0; i < 2; i++ {
		m, _ = special(m, tea.KeyLeft)
	}
	if before, after := atCursor(t, m); strings.TrimSpace(before) != "Request fix for #4: 日本語の" || after != "修正 " && after != "修正" {
		t.Errorf("caret among wide characters: %q|%q", before, after)
	}
	// a second line, the caret in its middle
	next, _ := m.Update(tea.PasteMsg{Content: "\nあいうえお"})
	m = next.(Model)
	for i := 0; i < 3; i++ {
		m, _ = special(m, tea.KeyLeft)
	}
	if before, after := atCursor(t, m); strings.TrimSpace(before) != "あい" || !strings.HasPrefix(after, "うえお") {
		t.Errorf("caret on the second line: %q|%q", before, after)
	}
	m, _ = special(m, tea.KeyUp)
	if before, _ := atCursor(t, m); !strings.HasSuffix(before, "Request fix for #4: 日本") {
		t.Errorf("caret after up: %q", before)
	}
}

func TestCursorFollowsAScrolledListInput(t *testing.T) {
	m := moveTo(newActing(t, &fakeActions{}), 4)
	next, _ := m.Update(insideMargin(30, 14))
	m, _ = special(next.(Model), tea.KeyEnter)
	m = typeText(m, strings.Repeat("x", 40)+"あいう")
	if before, after := atCursor(t, m); !strings.HasSuffix(before, "xあいう") || strings.TrimSpace(after) != "" {
		t.Errorf("caret at the end of a long line: %q|%q", before, after)
	}
	m, _ = special(m, tea.KeyHome)
	if before, after := atCursor(t, m); strings.TrimSpace(before) != "Request fix for #4:" || !strings.HasPrefix(after, "xxx") {
		t.Errorf("caret at the start of a long line: %q|%q", before, after)
	}
}

func TestCursorIsAtTheCaretOfThePlanInput(t *testing.T) {
	m := sized(planModel(t, "# Plan\n\nstep one\nstep two", &fakeActions{}), 80, 12)
	m, _ = special(m, tea.KeyEnter)
	if before, after := atCursor(t, m); !strings.HasPrefix(strings.TrimSpace(before), "Request changes to the plan for #") || !strings.HasSuffix(before, ": ") || strings.TrimSpace(after) != "" {
		t.Errorf("caret of an empty input: %q|%q", before, after)
	}
	m = typeText(m, "テストを足す")
	m, _ = update(m, tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	m = typeText(m, "二行目")
	m, _ = special(m, tea.KeyLeft)
	if before, after := atCursor(t, m); strings.TrimSpace(before) != "二行" || !strings.HasPrefix(after, "目") {
		t.Errorf("caret on the second line: %q|%q", before, after)
	}
	m, _ = special(m, tea.KeyUp)
	if before, after := atCursor(t, m); !strings.HasSuffix(before, ": テス") || !strings.HasPrefix(after, "トを足す") {
		t.Errorf("caret on the first line: %q|%q", before, after)
	}
	// the key line is the last line, the input the ones over it
	v := m.View()
	if lines := strings.Split(v.Content, "\n"); v.Cursor.Y != len(lines)-marginY-3 {
		t.Errorf("cursor line %d of %d", v.Cursor.Y, len(lines))
	}
}

func TestCursorIsAtTheCaretOfTheComposeInput(t *testing.T) {
	m := startModel(t, numberedBody(30), 20, 16)
	// empty: the caret is before the guide, right of the bar
	if before, after := atCursor(t, m); strings.TrimSpace(before) != "▎" || !strings.HasPrefix(strings.TrimSpace(after), "How should") {
		t.Errorf("caret of an empty input: %q|%q", before, after)
	}
	if c := m.View().Cursor; c.X != marginX+1 || c.Y != marginY+2 {
		t.Errorf("cursor of an empty input = %+v", *c)
	}
	// 18 columns of text a line: あ x8 and い fill the first, and the caret on
	// the second line of the wrap is in its own column there
	m = typeText(m, strings.Repeat("あ", 8)+"いうえおか")
	for i := 0; i < 3; i++ {
		m, _ = special(m, tea.KeyLeft)
	}
	if before, after := atCursor(t, m); strings.TrimSpace(before) != "▎う" || !strings.HasPrefix(after, "えおか") {
		t.Errorf("caret on the wrapped line: %q|%q", before, after)
	}
	if c := m.View().Cursor; c.Y != marginY+3 {
		t.Errorf("cursor on the wrapped line = %+v", *c)
	}
	// at the end of a full line, the caret is at the start of the next one
	m, _ = special(m, tea.KeyHome)
	m = typeText(m, "x")
	m, _ = special(m, tea.KeyEnd)
	m, _ = update(m, tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	m = typeText(m, "z")
	if before, after := atCursor(t, m); strings.TrimSpace(before) != "▎z" || strings.TrimSpace(after) != "" {
		t.Errorf("caret at the end of the last line: %q|%q", before, after)
	}
}

func TestCursorStaysOnATallComposeInput(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&b, "L%02d\n", i)
	}
	m := startModel(t, "body", 60, 16)
	next, _ := m.Update(tea.PasteMsg{Content: b.String() + "END"})
	m = next.(Model)
	if before, _ := atCursor(t, m); strings.TrimSpace(before) != "▎END" {
		t.Errorf("caret at the end: %q", before)
	}
	for i := 0; i < 40; i++ {
		m, _ = special(m, tea.KeyUp)
	}
	m, _ = special(m, tea.KeyHome)
	if before, after := atCursor(t, m); strings.TrimSpace(before) != "▎" || !strings.HasPrefix(after, "L01") {
		t.Errorf("caret on the first line: %q|%q", before, after)
	}
}

func TestCursorHidesWhenTheInputCloses(t *testing.T) {
	m := moveTo(newActing(t, &fakeActions{}), 4)
	m, _ = special(m, tea.KeyEnter)
	atCursor(t, m)
	m, _ = special(m, tea.KeyEscape)
	noCursor(t, m)
}

func TestLastLinesMovesOrDropsTheCaret(t *testing.T) {
	m := Model{height: 2}
	if _, at := m.lastLines([]string{"a", "b", "c"}, &caretPos{row: 2, col: 1}); at == nil || *at != (caretPos{row: 1, col: 1}) {
		t.Errorf("caret on a kept line = %v", at)
	}
	if _, at := m.lastLines([]string{"a", "b", "c"}, &caretPos{row: 0, col: 1}); at != nil {
		t.Errorf("caret on a cut line = %v", *at)
	}
}
