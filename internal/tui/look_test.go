package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
)

const selectedSGR = "48;2;46;58;77" // colorSelected

func lookIssues(t *testing.T) []state.Issue {
	return []state.Issue{
		{Number: 41, Title: "Bump go-gh", Session: mustEnded(t, state.PRsOpened)},
		{Number: 47, Title: "Add retry"},
		{Number: 48, Title: "Second fresh"},
		{Number: 50, Title: "busy", Session: state.Running()},
	}
}

func TestSectionHeadersFillTheListWidth(t *testing.T) {
	m := sized(load(t, newTest(listOf(lookIssues(t), nil))), 100, 20)
	lines, _ := m.bodyLines(60)
	for _, l := range lines {
		if strings.Contains(strip(l), "─") {
			if w := lipgloss.Width(l); w != 60 {
				t.Errorf("header is %d wide, want 60: %q", w, strip(l))
			}
		}
	}
	if got := strip(lines[0]); !strings.HasPrefix(got, "Not started 2 ─") {
		t.Errorf("first header = %q", got)
	}
}

func TestBlankLineBetweenSectionsOnly(t *testing.T) {
	m := sized(load(t, newTest(listOf(lookIssues(t), nil))), 100, 20)
	lines, _ := m.bodyLines(60)
	if lines[0] == "" {
		t.Fatal("blank line before the first section")
	}
	blanks := 0
	for i, l := range lines {
		if l == "" {
			blanks++
			if i == len(lines)-1 || !strings.Contains(strip(lines[i+1]), "─") || strings.Contains(strip(lines[i-1]), "─") {
				t.Errorf("blank line %d is not between a section and the next header", i)
			}
		}
	}
	if blanks != 2 { // 3 sections
		t.Errorf("blank lines = %d, want 2", blanks)
	}
}

func TestOnlyTheSelectedRowHasTheBackground(t *testing.T) {
	m := sized(load(t, newTest(listOf(lookIssues(t), nil))), 100, 20)
	lines, cur := m.bodyLines(80)
	for i, l := range lines {
		if got := strings.Contains(l, selectedSGR); got != (i == cur) {
			t.Errorf("line %d: background = %v, cursor line = %d", i, got, cur)
		}
	}
	// every visible character of the cursor row sits on the background
	for _, seg := range strings.Split(lines[cur], "\x1b[m") {
		if strip(seg) != "" && !strings.Contains(seg, selectedSGR) && !strings.Contains(seg, "48;5;220") {
			t.Errorf("segment without background: %q", seg)
		}
	}
	if lipgloss.Width(lines[cur]) != 80 {
		t.Errorf("cursor row width = %d", lipgloss.Width(lines[cur]))
	}
	// the columns do not move with the cursor
	m2, _ := press(m, "j")
	other, _ := m2.bodyLines(80)
	for i := range lines {
		if strip(lines[i]) == strip(other[i]) {
			continue
		}
		if string([]rune(strip(lines[i]))[1:]) != string([]rune(strip(other[i]))[1:]) {
			t.Errorf("line %d moved: %q vs %q", i, strip(lines[i]), strip(other[i]))
		}
	}
}
