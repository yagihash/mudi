package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yagihash/mudi/internal/state"
)

// marginScreens is the four screens on a w x h terminal, as View draws them.
func marginScreens(t *testing.T, w, h int) map[string]Model {
	t.Helper()
	l := New(listOf(issuesAllSections(t), nil), Options{MaxSessions: 3})
	l = rawSized(settleModel(l, l.Init()), w, h)

	st := New(listOf([]state.Issue{{Number: 47, Title: "Add retry to the sync job", Body: "Problem\nThe nightly sync stops."}}, nil), Options{MaxSessions: 3})
	st = rawSized(settleModel(st, st.Init()), w, h)
	st = st.openCompose(st.issues[0], state.ActionStart)

	q, err := state.NeedsInput("Which branch should I use?\n\nmain or develop?")
	if err != nil {
		t.Fatal(err)
	}
	an := New(listOf([]state.Issue{{Number: 47, Title: "Add retry to the sync job", Session: q}}, nil), Options{MaxSessions: 3, Actions: &fakeActions{}})
	an = rawSized(settleModel(an, an.Init()), w, h)
	an, _ = special(an, tea.KeyEnter)

	pl := New(listOf(planIssues(t, "# Plan\n\nstep one\nstep two"), nil), Options{MaxSessions: 3, Actions: &fakeActions{}})
	pl = rawSized(settleModel(pl, pl.Init()), w, h)
	pl, _ = press(pl, "j")
	pl, _ = press(pl, "enter")
	return map[string]Model{"list": l, "start": st, "answer": an, "plan": pl}
}

func TestEveryScreenHasAMarginAndItsContentIsSmallerByIt(t *testing.T) {
	const w, h = 70, 16
	for name, m := range marginScreens(t, w, h) {
		view := m.View().Content
		t.Logf("%s (%dx%d):\n%s", name, w, h, strings.ReplaceAll(strip(view), " ", "·"))
		lines := strings.Split(view, "\n")
		if len(lines) != h {
			t.Errorf("%s: %d lines, want %d", name, len(lines), h)
			continue
		}
		if lines[0] != "" || lines[h-1] != "" {
			t.Errorf("%s: the first and last lines are not empty: %q %q", name, lines[0], lines[h-1])
		}
		if m.width != w-2*marginX || m.height != h-2*marginY {
			t.Errorf("%s: content room %dx%d, want %dx%d", name, m.width, m.height, w-2*marginX, h-2*marginY)
		}
		inner := strings.Split(m.render(), "\n")
		if len(inner) != h-2*marginY {
			t.Errorf("%s: content has %d lines, want %d", name, len(inner), h-2*marginY)
		}
		for i, l := range inner {
			got := lines[i+marginY]
			if l == "" {
				continue
			}
			if want := strings.Repeat(" ", marginX) + l; got != want {
				t.Errorf("%s: line %d = %q, want the content line behind two spaces: %q", name, i, got, want)
			}
			if ansi.StringWidth(l) > w-2*marginX {
				t.Errorf("%s: content line wider than the room inside the margin: %q", name, strip(l))
			}
		}
	}
}

func TestEveryScreenStaysInsideASmallTerminal(t *testing.T) {
	for _, size := range [][2]int{{30, 1}, {30, 2}, {30, 3}, {30, 4}, {30, 6}, {34, 5}, {40, 9}} {
		w, h := size[0], size[1]
		for name, m := range marginScreens(t, w, h) {
			lines := strings.Split(m.View().Content, "\n")
			if len(lines) > h {
				t.Errorf("%s %dx%d: %d lines", name, w, h, len(lines))
			}
			for _, l := range lines {
				if ansi.StringWidth(l) > w {
					t.Errorf("%s %dx%d: line wider than the terminal: %q", name, w, h, strip(l))
				}
			}
		}
	}
}
