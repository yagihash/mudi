package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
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

// typed returns the view with s typed into its open input.
func (p *planView) typed(s string) *planView {
	next := *p
	next.input = p.input.pasted(s)
	return &next
}

// planIssue is the issue the plan screen is about, when it still stopped
// with a plan.
func (m Model) planIssue() (state.Issue, string, bool) {
	if m.plan == nil {
		return state.Issue{}, "", false
	}
	for _, is := range m.issues {
		if is.Number == m.plan.number && state.PlanActions(is) {
			text, _ := state.Question(is.Session)
			return is, text, true
		}
	}
	return state.Issue{}, "", false
}

// keepPlan closes the plan screen when a read says its issue no longer waits
// on a plan (it was answered somewhere else, or it is gone).
func (m Model) keepPlan() Model {
	if m.plan != nil {
		if _, _, ok := m.planIssue(); !ok {
			m.plan = nil
		}
	}
	return m
}

// planBodyHeight is the number of lines of plan text that fit; 0 means all.
func (m Model) planBodyHeight() int {
	if m.height <= 0 {
		return 0
	}
	return max(m.height-m.chrome(), 1)
}

// planLines is the plan wrapped to the width of the screen, like a body.
func (m Model) planLines() []string {
	_, text, ok := m.planIssue()
	if !ok || strings.TrimSpace(text) == "" {
		return []string{paint(toneMuted, "No plan.")}
	}
	return wrap(strings.TrimSpace(textsafe.Multiline(text)), m.rowWidth())
}

// maxScroll is the largest scroll that still shows the end of the plan.
func (m Model) maxScroll() int {
	h := m.planBodyHeight()
	if h == 0 {
		return 0
	}
	return max(len(m.planLines())-h, 0)
}

func (m Model) renderPlan() string {
	lines := m.planLines()
	if h := m.planBodyHeight(); h > 0 {
		start := min(m.plan.scroll, m.maxScroll())
		lines = lines[start:min(start+h, len(lines))]
		for len(lines) < h {
			lines = append(lines, "")
		}
	}
	msg := []string{lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(paint(m.msgTone, m.msg))}
	if m.plan.input != nil {
		msg = m.inputBlock(m.plan.input)
	}
	all := append([]string{m.planTopLine()}, lines...)
	all = append(all, msg...)
	all = append(all, m.planKeyLine())
	if m.height > 0 && len(all) > m.height {
		all = all[len(all)-m.height:]
	}
	return strings.Join(all, "\n")
}

func (m Model) planTopLine() string {
	w := m.rowWidth()
	right := lipgloss.NewStyle().Bold(true).Foreground(colorYellow).Render("Plan")
	left := ""
	if is, _, ok := m.planIssue(); ok {
		left = lipgloss.NewStyle().Bold(true).Render(fmt.Sprintf("#%d %s", is.Number, textsafe.Line(is.Title)))
	}
	left = lipgloss.NewStyle().MaxWidth(max(w-lipgloss.Width(right)-1, 1)).Render(left)
	free := max(w-lipgloss.Width(left)-lipgloss.Width(right), 1)
	return lipgloss.NewStyle().MaxWidth(w).Render(left + strings.Repeat(" ", free) + right)
}

func (m Model) planKeyLine() string {
	var line string
	if m.plan.input != nil {
		line = key("enter") + " send  " + key("esc") + " cancel"
		if m.plan.input.err != "" {
			line += "  " + paint(toneAttention, m.plan.input.err)
		}
	} else {
		line = strings.Join([]string{
			key("a") + " approve",
			key("x") + " reject",
			key("enter") + " request changes",
			key("esc") + " back",
		}, "  ")
	}
	return lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(line)
}

// updatePlan handles a key on the plan screen.
func (m Model) updatePlan(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	p := m.plan
	if p.input != nil {
		return m.updatePlanInput(msg)
	}
	page := max(m.planBodyHeight()-1, 1)
	scroll := func(to int) {
		next := *p
		next.scroll = min(max(to, 0), m.maxScroll())
		m.plan = &next
	}
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.plan = nil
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
			m.plan = &next
		}
	}
	return m, nil
}

// planOperation runs op for the issue of the plan screen through act and goes
// back to the list, where the message of the operation is shown.
func (m Model) planOperation(op func(acts Actions, n int) actedMsg, working string) (Model, tea.Cmd) {
	acts, n := m.opts.Actions, m.plan.number
	next, cmd := m.act(working, func() actedMsg { return op(acts, n) })
	if cmd != nil {
		next.plan = nil
	}
	return next, cmd
}

// updatePlanInput handles a key while the input of the changes is open. When
// the revision fails, the plan screen is opened again with the typed text, so
// it is not lost.
func (m Model) updatePlanInput(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	p := m.plan
	in, k := p.input.press(msg)
	switch k {
	case keyQuit:
		return m, tea.Quit
	case keyCancel:
		next := *p
		next.input = nil
		m.plan = &next
	case keySubmit:
		text := strings.TrimSpace(string(in.text))
		if text == "" {
			return m, nil
		}
		view := *p
		acts, n := m.opts.Actions, p.number
		next, cmd := m.act("sending…", func() actedMsg {
			if err := acts.RevisePlan(context.Background(), n, text); err != nil {
				return actedMsg{err: err, reopenPlan: &view, failed: fmt.Sprintf("Could not send the revision request for #%d: ", n)}
			}
			return actedMsg{text: fmt.Sprintf("Sent the revision request for #%d.", n)}
		})
		if cmd != nil {
			next.plan = nil
		}
		return next, cmd
	default:
		next := *p
		next.input = in
		m.plan = &next
	}
	return m, nil
}
