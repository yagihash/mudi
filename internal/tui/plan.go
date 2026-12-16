package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
)

// planView is the full-screen plan of an issue whose session stopped with a
// plan. It remembers only the issue and where the text is scrolled to: the
// plan itself is read from the issue, so a read of the issues under it shows
// the current plan. input is the text field for the changes the user asks
// for; nil when closed.
type planView struct {
	number int
	scroll int
	input  *input
}

// planIssue is the issue the plan screen is about, when it still stopped
// with a plan.
func (m Model) planIssue() (state.Issue, string, bool) {
	p := m.planScreen()
	if p == nil {
		return state.Issue{}, "", false
	}
	for _, is := range m.issues {
		if is.Number == p.number && state.PlanActions(is) {
			text, _ := state.Question(is.Session)
			return is, text, true
		}
	}
	return state.Issue{}, "", false
}

// keepPlan closes the plan screen when a read says its issue no longer waits
// on a plan (it was answered somewhere else, or it is gone).
func (m Model) keepPlan() Model {
	if m.planScreen() != nil {
		if _, _, ok := m.planIssue(); !ok {
			m.screen = nil
		}
	}
	return m
}

// planBodyHeight is the number of lines of plan text that fit; 0 means all.
func (m Model) planBodyHeight() int {
	if m.height <= 0 {
		return 0
	}
	return max(m.height-m.chrome()-planExtraLines, 1)
}

// planExtraLines is the lines the plan screen has on top of chrome: the line
// that says what the plan is for, the blank line under it and the line of the
// range.
const planExtraLines = 3

// planLines is the plan laid out for the width of the screen.
func (m Model) planLines() []string {
	_, text, ok := m.planIssue()
	if !ok || strings.TrimSpace(text) == "" {
		return []string{paint(toneMuted, "No plan.")}
	}
	return planMarkdown(text, m.rowWidth())
}

// maxScroll is the largest scroll that still shows the end of the plan.
func (m Model) maxScroll() int {
	h := m.planBodyHeight()
	if h == 0 {
		return 0
	}
	return max(len(m.planLines())-h, 0)
}

// renderPlan draws the plan screen and says where the caret of the input of
// the changes is on it; nil when the input is closed.
func (m Model) renderPlan() (string, *caretPos) {
	p := m.planScreen()
	all := m.planLines()
	lines, start := all, 0
	if h := m.planBodyHeight(); h > 0 {
		start = min(p.scroll, m.maxScroll())
		lines = all[start:min(start+h, len(all))]
		for len(lines) < h {
			lines = append(lines, "")
		}
	}
	shown := min(len(all)-start, len(lines))
	msg := []string{lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(m.messageText())}
	var at *caretPos
	if p.input != nil {
		var c caretPos
		msg, c = m.inputBlock(p.input)
		at = &c
	}
	out := []string{m.planTopLine(), lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(paint(toneMuted, planAbout)), ""}
	out = append(out, lines...)
	out = append(out, m.rangeLine(start+1, start+shown, len(all)))
	if at != nil {
		at.row += len(out)
	}
	out = append(out, msg...)
	out = append(out, m.planKeyLine())
	out, at = m.lastLines(out, at)
	return strings.Join(out, "\n"), at
}

// planAbout is the line under the top line that says what the screen asks.
const planAbout = "Claude wants your OK on this plan before it goes on."

func (m Model) planTopLine() string {
	var number int
	var title string
	if is, _, ok := m.planIssue(); ok {
		number, title = is.Number, is.Title
	}
	return m.titleLine(number, title, "Plan", colorYellow)
}

func (m Model) planKeyLine() string {
	var line string
	if p := m.planScreen(); p.input != nil {
		line = key("enter") + " send  " + key("esc") + " cancel"
		if p.input.err != "" {
			line += "  " + paint(toneAttention, p.input.err)
		}
	} else {
		line = strings.Join([]string{
			key("a") + " " + lipgloss.NewStyle().Foreground(colorGreen).Render("approve"),
			key("x") + " reject",
			key("enter") + " request changes",
			key("pgup/pgdn") + " scroll",
			key("esc") + " back",
		}, "  ")
	}
	return lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(line)
}

// updatePlan handles a key on the plan screen.
func (m Model) updatePlan(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	p := m.planScreen()
	if p.input != nil {
		return m.updatePlanInput(msg)
	}
	page := max(m.planBodyHeight()-1, 1)
	scroll := func(to int) {
		next := *p
		next.scroll = min(max(to, 0), m.maxScroll())
		m.screen = &next
	}
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.screen = nil
	case "j", "down":
		scroll(p.scroll + 1)
	case "k", "up":
		scroll(p.scroll - 1)
	case "pgdown":
		scroll(p.scroll + page)
	case "pgup":
		scroll(p.scroll - page)
	case "a":
		return m.planOperation(func(acts Actions, n int) actedMsg {
			err := acts.Approve(context.Background(), n)
			return actedMsg{text: fmt.Sprintf("Approved the plan for #%d.", n), err: err}
		}, "approving…")
	case "x":
		return m.planOperation(func(acts Actions, n int) actedMsg {
			err := acts.Reject(context.Background(), n)
			return actedMsg{text: fmt.Sprintf("Rejected the plan for #%d.", n), err: err}
		}, "rejecting…")
	case "enter":
		if !m.busy {
			next := *p
			next.input = &input{number: p.number, action: state.ActionOpenPlan}
			m.screen = &next
		}
	}
	return m, nil
}

// planOperation runs op for the issue of the plan screen through act and goes
// back to the list, where the message of the operation is shown.
func (m Model) planOperation(op func(acts Actions, n int) actedMsg, working string) (Model, tea.Cmd) {
	acts, n := m.opts.Actions, m.planScreen().number
	next, cmd := m.act(working, func() actedMsg { return op(acts, n) })
	if cmd != nil {
		next.screen = nil
	}
	return next, cmd
}

// updatePlanInput handles a key while the input of the changes is open. When
// the revision fails, the plan screen is opened again with the typed text, so
// it is not lost.
func (m Model) updatePlanInput(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	p := m.planScreen()
	in, k := p.input.press(msg)
	switch k {
	case keyQuit:
		return m, tea.Quit
	case keyCancel:
		next := *p
		next.input = nil
		m.screen = &next
	case keySubmit:
		text := strings.TrimSpace(string(in.text))
		if text == "" {
			return m, nil
		}
		view := *p
		return m.planOperation(func(acts Actions, n int) actedMsg {
			if err := acts.RevisePlan(context.Background(), n, text); err != nil {
				return actedMsg{err: err, reopenPlan: &view, failed: fmt.Sprintf("Could not send the revision request for #%d: ", n)}
			}
			return actedMsg{text: fmt.Sprintf("Sent the revision request for #%d.", n)}
		}, "sending…")
	default:
		next := *p
		next.input = in
		m.screen = &next
	}
	return m, nil
}
