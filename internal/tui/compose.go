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

// composeView is a full-screen screen for typing a message to a session while
// reading the text it is about: the start of a session (the issue's body under a
// field for the user's policy) and the answer to a question of Claude's (the
// question under a field for the answer). It remembers the issue, which operation
// it is for (action) and where the text is scrolled to; the text itself is read
// from the issue, so a read of the issues under it shows the current text. The
// input is always open: the screen is for typing.
type composeView struct {
	number int
	// action is state.ActionStart, state.ActionRestart (a Done issue that
	// starts a new session), state.ActionRetry (a failed session that
	// starts over), state.ActionContinue (a session the user stopped, given
	// its next instruction) or state.ActionAnswer. It decides everything that differs between the screens
	// (see composeSpec). A read that says the issue's enter does something
	// else closes the screen.
	action state.Action
	scroll int
	input  *input
}

// composeSpec is what differs between the operations a composeView is for: the
// label at the top right, the guide of an empty input, the label on the rule
// above the text and the verb of enter. specOf is the only place that says it.
type composeSpec struct {
	label      string
	labelColor color.Color
	guide      string
	rule       string
	enter      string
}

func specOf(a state.Action) composeSpec {
	if a == state.ActionAnswer {
		return composeSpec{
			label:      "Answer",
			labelColor: colorYellow,
			guide:      "Type your answer.",
			rule:       "Claude asks",
			enter:      "send",
		}
	}
	if a == state.ActionContinue {
		return composeSpec{
			label:      "Continue",
			labelColor: colorBlue,
			guide:      "What should Claude do next? The stopped session goes on from where it was.",
			rule:       "Issue",
			enter:      "send",
		}
	}
	if a == state.ActionRestart {
		return composeSpec{
			label:      "Restart",
			labelColor: colorBlue,
			guide:      "What should Claude do this time? Leave empty to go by the issue alone.",
			rule:       "Issue",
			enter:      "start",
		}
	}
	return composeSpec{
		label:      "Start",
		labelColor: colorBlue,
		guide:      "How should Claude handle it? Leave empty to go by the issue alone.",
		rule:       "Issue",
		enter:      "start",
	}
}

// openCompose is the compose screen of is, with an empty policy. It is the only
// place that makes one; the caller has decided what enter on is does: start,
// restart or retry with a policy, or answer.
func (m Model) openCompose(is state.Issue, action state.Action) Model {
	m.screen = &composeView{number: is.Number, action: action, input: &input{number: is.Number, action: action}}
	return m
}

// composeIssue is the issue the compose screen is about, while enter on it still
// does what the screen was opened for.
func (m Model) composeIssue() (state.Issue, bool) {
	v := m.composeScreen()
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

// keepCompose closes the compose screen when a read says its issue is gone or
// enter on it does something else now (a session was started or answered elsewhere).
func (m Model) keepCompose() Model {
	if m.composeScreen() != nil {
		if _, ok := m.composeIssue(); !ok {
			m.screen = nil
		}
	}
	return m
}

// composeFixedLines is the lines of the compose screen that are not the input and
// not the body: the top line, a blank line above and below the input, the rule,
// the line of the range and the key line.
const composeFixedLines = 6

// composeInputLines is the input drawn: a bar before each line, the policy
// wrapped to the width of the screen, with a column kept for the caret at the
// end of the line it is on; or the guide when it is empty, after a column for
// the caret. It also says where the caret is: on the character it is before.
func (m Model) composeInputLines() ([]string, caretPos) {
	w := m.rowWidth()
	bar := lipgloss.NewStyle().Foreground(colorBlue).Render("▎")
	barW := lipgloss.Width(bar)
	in := m.composeScreen().input
	if len(in.text) == 0 {
		line := bar + "  " + paint(toneMuted, specOf(m.composeScreen().action).guide)
		return []string{lipgloss.NewStyle().MaxWidth(w).Render(line)}, caretPos{col: min(barW, max(w-1, 0))}
	}
	at := in.caret()
	w2 := max(w-2, 1)
	var out []string
	var caret caretPos
	start := 0
	for _, line := range strings.Split(string(in.text), "\n") {
		runes := []rune(line)
		if at < start || at > start+len(runes) {
			for _, l := range hardWrap(strings.ReplaceAll(line, "\t", "    "), w2) {
				out = append(out, bar+l)
			}
			start += len(runes) + 1
			continue
		}
		before, under, rest := caretSplit(runes, at-start)
		cs := clusters(before)
		k := len(cs)
		cs = append(append(cs, under), clusters(rest)...)
		for _, seg := range wrapClusters(cs, w2) {
			if k >= seg[0] && k < seg[1] {
				caret = caretPos{row: len(out), col: barW + lipgloss.Width(strings.Join(cs[seg[0]:k], ""))}
			}
			out = append(out, bar+strings.Join(cs[seg[0]:seg[1]], ""))
		}
		start += len(runes) + 1
	}
	if m.height > 0 {
		// the lines under the input stay: the error, a blank line, the rule, a
		// line of the body, the line of the range and the key line
		var from int
		out, from = around(out, caret.row, max(m.height-composeFixedLines-1-len(m.errLines(in)), 1))
		caret.row -= from
	}
	return out, caret
}

// hardWrap breaks s into lines of at most w columns, at the column where one
// is full; an empty s is one empty line.
func hardWrap(s string, w int) []string {
	cs := clusters(s)
	var out []string
	for _, seg := range wrapClusters(cs, w) {
		out = append(out, strings.Join(cs[seg[0]:seg[1]], ""))
	}
	return out
}

// wrapClusters is where hardWrap breaks a line of the characters cs: the start
// and end index in cs of each line.
func wrapClusters(cs []string, w int) [][2]int {
	var out [][2]int
	from, width := 0, 0
	for i, c := range cs {
		cw := max(lipgloss.Width(c), 0)
		if width+cw > w && width > 0 {
			out = append(out, [2]int{from, i})
			from, width = i, 0
		}
		width += cw
	}
	return append(out, [2]int{from, len(cs)})
}

// composeChrome is the lines around the body: the fixed ones, the lines of the
// input and the lines of the error of a failed send.
func (m Model) composeChrome() int {
	lines, _ := m.composeInputLines()
	return composeFixedLines + len(lines) + len(m.errLines(m.composeScreen().input))
}

// composeRoom is the number of lines of body that fit; 0 means all of it.
func (m Model) composeRoom() int {
	if m.height <= 0 {
		return 0
	}
	return max(m.height-m.composeChrome(), 1)
}

// composeBody is the text under the rule laid out as Markdown for the width of the screen:
// the body of the issue, or the question of Claude's.
func (m Model) composeBody() []string {
	is, ok := m.composeIssue()
	if !ok {
		return nil
	}
	if m.composeScreen().action == state.ActionAnswer {
		q, _ := state.Question(is.Session)
		return questionView(q, m.rowWidth())
	}
	return bodyView(is.Body, m.rowWidth(), 1<<20)
}

// questionView is the question of a session as Markdown laid out for w, like a body.
func questionView(q string, w int) []string {
	q = strings.TrimSpace(textsafe.Multiline(q))
	if q == "" {
		return []string{paint(toneMuted, "No question.")}
	}
	return renderMarkdown(q, w, numbersInk)
}

// composeMaxScroll is the largest scroll that still shows the end of the body.
func (m Model) composeMaxScroll() int {
	room := m.composeRoom()
	if room == 0 {
		return 0
	}
	return max(len(m.composeBody())-room, 0)
}

// renderCompose draws the compose screen and says where the caret of its input
// is on it; nil when the input is cut off a screen too low for it.
func (m Model) renderCompose() (string, *caretPos) {
	w := m.rowWidth()
	body := m.composeBody()
	room := m.composeRoom()
	if room == 0 {
		room = max(len(body), 1)
	}
	from := min(m.composeScreen().scroll, m.composeMaxScroll())
	to := min(from+room, len(body))
	shown := body[from:to]

	spec := specOf(m.composeScreen().action)
	var all []string
	title := ""
	if is, ok := m.composeIssue(); ok {
		title = is.Title
	}
	all = append(all, m.titleLine(m.composeScreen().number, title, spec.label, spec.labelColor), "")
	inputLines, at := m.composeInputLines()
	caret := &caretPos{row: len(all) + at.row, col: at.col}
	all = append(all, inputLines...)
	all = append(all, m.errLines(m.composeScreen().input)...)
	all = append(all, "", composeRule(w, spec.rule))
	all = append(all, shown...)
	for i := len(shown); m.height > 0 && i < room; i++ {
		all = append(all, "")
	}
	all = append(all, m.rangeLine(from+1, to, len(body)), m.composeKeyLine())
	all, caret = m.lastLines(all, caret)
	return strings.Join(all, "\n"), caret
}

// composeRule is the faint rule above the text, with label at its right end.
func composeRule(w int, name string) string {
	label := " " + name + " ──"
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

func (m Model) composeKeyLine() string {
	line := strings.Join([]string{
		key("enter") + " " + specOf(m.composeScreen().action).enter,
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

// updateCompose handles a key on the compose screen: PgUp and PgDn scroll the
// body, every other key is the input's (j and k are text).
func (m Model) updateCompose(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	v := m.composeScreen()
	page := max(m.composeRoom()-1, 1)
	scroll := func(to int) {
		next := *v
		next.scroll = min(max(to, 0), m.composeMaxScroll())
		m.screen = &next
	}
	switch msg.String() {
	case "pgdown":
		scroll(min(v.scroll, m.composeMaxScroll()) + page)
		return m, nil
	case "pgup":
		scroll(min(v.scroll, m.composeMaxScroll()) - page)
		return m, nil
	}
	in, k := v.input.press(msg)
	switch k {
	case keyQuit:
		return m, tea.Quit
	case keyCancel:
		m.screen = nil
	case keySubmit:
		return m.submitCompose()
	default:
		next := *v
		next.input = in
		m.screen = &next
	}
	return m, nil
}

// submitCompose is what enter does on the compose screen. For a start or a
// restart it starts a new session (or runs the failed one again from the
// start) with the typed policy, or for a restart the typed request, an empty
// one going by the issue alone; for an answer it sends the
// text, and an empty or blank one is not sent. Either way it goes back to the
// list. When it fails, the screen is opened again with the typed text and the
// error.
func (m Model) submitCompose() (Model, tea.Cmd) {
	v := m.composeScreen()
	if v.action == state.ActionAnswer {
		return m.submitAnswer(v, strings.TrimSpace(string(v.input.text)))
	}
	if v.action == state.ActionContinue {
		return m.submitContinue(v, strings.TrimSpace(string(v.input.text)))
	}
	acts, n, policy := m.opts.Actions, v.number, string(v.input.text)
	working := "starting…"
	if v.action == state.ActionRetry {
		working = "retrying…"
	}
	next, cmd := m.act(working, func() actedMsg {
		if v.action == state.ActionRetry {
			err := acts.Retry(context.Background(), n, policy)
			return actedMsg{text: fmt.Sprintf("Retrying the session for #%d.", n), err: err, reopenCompose: v,
				failed: fmt.Sprintf("Could not retry the session for #%d: ", n)}
		}
		start := acts.Start
		if v.action == state.ActionRestart {
			start = acts.Restart
		}
		queued, err := start(context.Background(), n, policy)
		text := fmt.Sprintf("Started a session for #%d.", n)
		if queued {
			text = fmt.Sprintf("Queued a session for #%d.", n)
		}
		return actedMsg{text: text, err: err, reopenCompose: v, failed: fmt.Sprintf("Could not start the session for #%d: ", n)}
	})
	if cmd != nil {
		next.screen = nil
	}
	return next, cmd
}

// submitContinue sends text, the next instruction typed on v, to the session
// the user stopped and goes back to the list. An empty text is not sent and
// the screen stays open. When the send fails, the screen is opened again with
// the text and the error.
func (m Model) submitContinue(v *composeView, text string) (Model, tea.Cmd) {
	if text == "" {
		return m, nil
	}
	acts, n := m.opts.Actions, v.number
	next, cmd := m.act("sending…", func() actedMsg {
		err := acts.Continue(context.Background(), n, text)
		return actedMsg{text: fmt.Sprintf("Continuing the session for #%d.", n), err: err, reopenCompose: v,
			failed: fmt.Sprintf("Could not continue the session for #%d: ", n)}
	})
	if cmd != nil {
		next.screen = nil
	}
	return next, cmd
}

// submitAnswer sends text, the answer typed on v, to the session that needs
// input and goes back to the list. An empty text is not sent and the screen
// stays open. When the send fails, the screen is opened again with the text
// and the error.
func (m Model) submitAnswer(v *composeView, text string) (Model, tea.Cmd) {
	if text == "" {
		return m, nil
	}
	acts, n := m.opts.Actions, v.number
	next, cmd := m.act("sending…", func() actedMsg {
		err := acts.Answer(context.Background(), n, text)
		return actedMsg{text: fmt.Sprintf("Sent the answer for #%d.", n), err: err, reopenCompose: v,
			failed: fmt.Sprintf("Could not send the answer for #%d: ", n)}
	})
	if cmd != nil {
		next.screen = nil
	}
	return next, cmd
}
