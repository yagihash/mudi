package tui

import (
	"strings"

	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestSplitStartsAtHalfAndKeepsTheListAtItsMinimum(t *testing.T) {
	m := newTest(listOf(nil, nil))
	for _, c := range []struct{ w, left, right int }{
		{99, 99, 0},   // too narrow: no right side
		{100, 57, 40}, // both at their minimum
		{110, 57, 50}, // half would leave the list too narrow
		{120, 57, 60},
		{200, 97, 100},
	} {
		if l, r := sized(m, c.w, 24).split(); l != c.left || r != c.right {
			t.Errorf("width %d: split %d/%d, want %d/%d", c.w, l, r, c.left, c.right)
		}
	}
}

func TestLessAndGreaterMoveTheBorderAndTheShareSurvivesAResize(t *testing.T) {
	m := sized(newTest(listOf(nil, nil)), 200, 24)
	m, _ = press(m, "<")
	if _, r := m.split(); r != 110 {
		t.Errorf("after <: right %d, want 110", r)
	}
	m, _ = press(m, ">")
	m, _ = press(m, ">")
	if _, r := m.split(); r != 90 {
		t.Errorf("after < > >: right %d, want 90", r)
	}
	// 45% of the terminal, whatever its width
	if l, r := sized(m, 300, 24).split(); r != 135 || l != 300-3-135 {
		t.Errorf("at 300: split %d/%d, want 162/135", l, r)
	}
}

func TestTheBorderStopsAtTheMinimumsAndDoesNotStoreUpPresses(t *testing.T) {
	m := sized(newTest(listOf(nil, nil)), 200, 24)
	for range 30 {
		m, _ = press(m, "<")
	}
	if l, _ := m.split(); l != minLeftWidth {
		t.Errorf("list %d, want %d", l, minLeftWidth)
	}
	m, _ = press(m, ">")
	if l, _ := m.split(); l <= minLeftWidth {
		t.Errorf("one > after the limit did not move the border: list %d", l)
	}
	for range 30 {
		m, _ = press(m, ">")
	}
	if _, r := m.split(); r != minRightWidth {
		t.Errorf("right %d, want %d", r, minRightWidth)
	}
	m, _ = press(m, "<")
	if _, r := m.split(); r <= minRightWidth {
		t.Errorf("one < after the limit did not move the border: right %d", r)
	}
}

func TestBorderKeysDoNothingWithoutTheRightSide(t *testing.T) {
	m := sized(newTest(listOf(nil, nil)), 80, 24)
	m, _ = press(m, "<")
	if m.splitPct != 0 {
		t.Errorf("splitPct = %d, want 0", m.splitPct)
	}
}

func TestLessAndGreaterAreTextInTheInputs(t *testing.T) {
	m := sized(moveTo(newActing(t, &fakeActions{}), 4), 200, 24)
	m, _ = special(m, tea.KeyEnter)
	m = typeText(m, "a<b>c")
	if got := string(m.listInput().text); got != "a<b>c" || m.splitPct != 0 {
		t.Errorf("list input %q, splitPct %d", got, m.splitPct)
	}

	p := sized(planModel(t, "the plan", &fakeActions{}), 200, 24)
	p, _ = press(p, "<")
	p, _ = press(p, "enter")
	p = typeText(p, "<>")
	if got := string(p.planScreen().input.text); got != "<>" || p.splitPct != 0 {
		t.Errorf("plan input %q, splitPct %d", got, p.splitPct)
	}

	c := startModel(t, "body", 200, 20)
	c = typeText(c, "<>")
	if got := string(c.composeScreen().input.text); got != "<>" || c.splitPct != 0 {
		t.Errorf("compose input %q, splitPct %d", got, c.splitPct)
	}
}

func TestKeyLineShowsTheBorderKeysOnlyWithTheRightSide(t *testing.T) {
	m := newTest(listOf(nil, nil))
	for w, want := range map[int]bool{80: false, 100: true} {
		got := strings.Contains(strip(sized(m, w, 24).keyLine()), "</> resize")
		if got != want {
			t.Errorf("width %d: </> resize shown %v, want %v", w, got, want)
		}
		if k := strip(sized(m, w, 24).keyLine()); !strings.HasSuffix(k, "q quit") {
			t.Errorf("width %d: key line %q", w, k)
		}
	}
}

func TestBorderKeysMoveFromTheShownShareOnANarrowTerminal(t *testing.T) {
	m := sized(newTest(listOf(nil, nil)), 110, 24) // half is cut to 50 by the list's minimum
	if _, r := m.split(); r != 50 {
		t.Fatalf("right %d, want 50", r)
	}
	if n, _ := press(m, "<"); func() int { _, r := n.split(); return r }() != 50 {
		t.Errorf("< at the list's minimum changed the right side")
	}
	m, _ = press(m, ">")
	if _, r := m.split(); r != 45 {
		t.Errorf("after >: right %d, want 45", r)
	}
}

func TestAKeyPastTheLimitKeepsAShareChosenOnAWiderTerminal(t *testing.T) {
	m := sized(newTest(listOf(nil, nil)), 200, 24)
	for range 4 {
		m, _ = press(m, "<")
	}
	m = sized(m, 110, 24)
	m, _ = press(m, "<")
	if _, r := sized(m, 200, 24).split(); r != 140 {
		t.Errorf("back at 200: right %d, want 140", r)
	}
}
