package tui

import (
	"context"
	"fmt"
	"image/color"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
)

// startView is the full-screen start of a session: the issue's body under a
// field for the user's policy. It remembers the issue, which operation it is
// for (action) and where the body is scrolled to; the body itself is read from
// the issue, so a read of the issues under it shows the current body. The
// input is always open: the screen is for typing.
type startView struct {
	number int
	// action is state.ActionStart or state.ActionRetry (a failed session that
	// starts over). A read that says the issue's enter does something else
	// closes the screen.
	action state.Action
	scroll int
	input  *input
}

// openStart is the start screen of is, with an empty policy. It is the only
// place that makes one; the caller has decided that enter on is starts a
// session that takes a policy.
func (m Model) openStart(is state.Issue, action state.Action) Model {
	m.screen = &startView{number: is.Number, action: action, input: &input{number: is.Number, action: action}}
	return m
}

// startIssue is the issue the start screen is about, while enter on it still
// does what the screen was opened for.
func (m Model) startIssue() (state.Issue, bool) {
	v := m.startScreen()
	if v == nil {
		return state.Issue{}, false
	}
	for _, is := range m.issues {
		if is.Number == v.number && state.EnterAction(is) == v.action {
			return is, true
		}
	}
	return state.Issue{}, false
}

// keepStart closes the start screen when a read says its issue is gone or
// enter on it does something else now (a session was started elsewhere).
func (m Model) keepStart() Model {
	if m.startScreen() != nil {
		if _, ok := m.startIssue(); !ok {
			m.screen = nil
		}
	}
	return m
}

// startFixedLines is the lines of the start screen that are not the input and
// not the body: the top line, a blank line above and below the input, the rule,
// the line of the range and the key line.
const startFixedLines = 6

// startInputLines is the input drawn: a bar before each line, the policy
// wrapped to the width of the screen, the caret after the last character; or
// the caret and the guide when it is empty.
func (m Model) startInputLines() []string {
	w := m.rowWidth()
	bar := lipgloss.NewStyle().Foreground(colorBlue).Render("▎")
	in := m.startScreen().input
	if len(in.text) == 0 {
		line := bar + "█ " + paint(toneMuted, "How should Claude handle it? Leave empty to go by the issue alone.")
		return []string{lipgloss.NewStyle().MaxWidth(w).Render(line)}
	}
	text := strings.ReplaceAll(string(in.text), "\t", "    ")
	var out []string
	for _, part := range strings.Split(text, "\n") {
		out = append(out, hardWrap(part, max(w-2, 1))...)
	}
	for i, l := range out {
		if i == len(out)-1 {
			l += "█"
		}
		out[i] = bar + l
	}
	return out
}

// hardWrap breaks s into lines of at most w columns, at the column where one
// is full; an empty s is one empty line.
func hardWrap(s string, w int) []string {
	var out []string
	var cur strings.Builder
	width := 0
	for _, r := range s {
		rw := max(lipgloss.Width(string(r)), 0)
		if width+rw > w && width > 0 {
			out = append(out, cur.String())
			cur.Reset()
			width = 0
		}
		cur.WriteRune(r)
		width += rw
	}
	return append(out, cur.String())
}

// startChrome is the lines around the body: the fixed ones, the lines of the
// input and the lines of the error of a failed send.
func (m Model) startChrome() int {
	return startFixedLines + len(m.startInputLines()) + len(m.errLines(m.startScreen().input))
}

// startRoom is the number of lines of body that fit; 0 means all of it.
func (m Model) startRoom() int {
	if m.height <= 0 {
		return 0
	}
	return max(m.height-m.startChrome(), 1)
}

// startBody is the body of the issue wrapped to the width of the screen.
func (m Model) startBody() []string {
	is, ok := m.startIssue()
	if !ok {
		return nil
	}
	return bodyView(is.Body, m.rowWidth(), 1<<20)
}

// startMaxScroll is the largest scroll that still shows the end of the body.
func (m Model) startMaxScroll() int {
	room := m.startRoom()
	if room == 0 {
		return 0
	}
	return max(len(m.startBody())-room, 0)
}

func (m Model) renderStart() string {
	w := m.rowWidth()
	body := m.startBody()
	room := m.startRoom()
	if room == 0 {
		room = max(len(body), 1)
	}
	from := min(m.startScreen().scroll, m.startMaxScroll())
	to := min(from+room, len(body))
	shown := body[from:to]

	var all []string
	title := ""
	if is, ok := m.startIssue(); ok {
		title = is.Title
	}
	all = append(all, m.titleLine(m.startScreen().number, title, "Start", colorBlue), "")
	all = append(all, m.startInputLines()...)
	all = append(all, m.errLines(m.startScreen().input)...)
	all = append(all, "", startRule(w))
	all = append(all, shown...)
	for i := len(shown); m.height > 0 && i < room; i++ {
		all = append(all, "")
	}
	all = append(all, m.rangeLine(from+1, to, len(body)), m.startKeyLine())
	if m.height > 0 && len(all) > m.height {
		all = all[len(all)-m.height:]
	}
	return strings.Join(all, "\n")
}

// startRule is the faint rule above the body, with "Issue" at its right end.
func startRule(w int) string {
	const label = " Issue ──"
	rule := strings.Repeat("─", max(w-lipgloss.Width(label), 0)) + label
	return lipgloss.NewStyle().Foreground(colorFaint).MaxWidth(w).Render(rule)
}

// rangeLine is the lines of the body on the screen, at the right: "1–11 of 12".
func (m Model) rangeLine(from, to, total int) string {
	if total == 0 {
		from = 0
	}
	text := lipgloss.NewStyle().Render(paint(toneMuted, strconv.Itoa(from)+"–"+strconv.Itoa(to)+" of "+strconv.Itoa(total)))
	pad := max(m.rowWidth()-lipgloss.Width(text), 0)
	return strings.Repeat(" ", pad) + text
}

func (m Model) startKeyLine() string {
	line := strings.Join([]string{
		key("enter") + " start",
		key("shift+enter") + " new line",
		key("pgup/pgdn") + " scroll",
		key("esc") + " back",
	}, "  ")
	return lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(line)
}

// titleLine is the top line of a full-screen view: "#number title" in bold at
// the left and label in bold in color at the right.
func (m Model) titleLine(number int, title, label string, c color.Color) string {
	w := m.rowWidth()
	right := lipgloss.NewStyle().Bold(true).Foreground(c).Render(label)
	left := ""
	if number != 0 {
		left = lipgloss.NewStyle().Bold(true).Render("#" + strconv.Itoa(number) + " " + textsafe.Line(title))
	}
	left = lipgloss.NewStyle().MaxWidth(max(w-lipgloss.Width(right)-1, 1)).Render(left)
	free := max(w-lipgloss.Width(left)-lipgloss.Width(right), 1)
	return lipgloss.NewStyle().MaxWidth(w).Render(left + strings.Repeat(" ", free) + right)
}

// updateStart handles a key on the start screen: PgUp and PgDn scroll the
// body, every other key is the input's (j and k are text).
func (m Model) updateStart(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	v := m.startScreen()
	page := max(m.startRoom()-1, 1)
	scroll := func(to int) {
		next := *v
		next.scroll = min(max(to, 0), m.startMaxScroll())
		m.screen = &next
	}
	switch msg.String() {
	case "pgdown":
		scroll(min(v.scroll, m.startMaxScroll()) + page)
		return m, nil
	case "pgup":
		scroll(min(v.scroll, m.startMaxScroll()) - page)
		return m, nil
	}
	in, k := v.input.press(msg)
	switch k {
	case keyQuit:
		return m, tea.Quit
	case keyCancel:
		m.screen = nil
	case keySubmit:
		return m.submitStart()
	default:
		next := *v
		next.input = in
		m.screen = &next
	}
	return m, nil
}

// submitStart is what enter does on the start screen: it starts the session
// (or runs the failed one again from the start) with the typed policy, an
// empty one going by the issue alone, and goes back to the list. When it
// fails, the start screen is opened again with the typed text and the error.
func (m Model) submitStart() (Model, tea.Cmd) {
	v := m.startScreen()
	acts, n, policy := m.opts.Actions, v.number, string(v.input.text)
	working := "starting…"
	if v.action == state.ActionRetry {
		working = "retrying…"
	}
	next, cmd := m.act(working, func() actedMsg {
		if v.action == state.ActionRetry {
			err := acts.Retry(context.Background(), n, policy)
			return actedMsg{text: fmt.Sprintf("Retrying the session for #%d.", n), err: err, reopenStart: v,
				failed: fmt.Sprintf("Could not retry the session for #%d: ", n)}
		}
		queued, err := acts.Start(context.Background(), n, policy)
		switch {
		case err != nil:
			return actedMsg{err: err, reopenStart: v, failed: fmt.Sprintf("Could not start the session for #%d: ", n)}
		case queued:
			return actedMsg{text: fmt.Sprintf("Queued a session for #%d.", n)}
		}
		return actedMsg{text: fmt.Sprintf("Started a session for #%d.", n)}
	})
	if cmd != nil {
		next.screen = nil
	}
	return next, cmd
}
