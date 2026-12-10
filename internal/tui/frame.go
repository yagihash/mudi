package tui

import (
	"fmt"
	"strings"

	"github.com/yagihash/mudi/internal/textsafe"

	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
)

// topLine has mudi, the repository and the query on the left, and on the
// right the number of sessions that need an answer and the sessions that run.
func (m Model) topLine() string {
	left := lipgloss.NewStyle().Bold(true).Render("mudi") + "  " +
		textsafe.Line(m.opts.Repo.String()) + "  " + paint(toneMuted, textsafe.Line(m.opts.Query))
	right := m.counts()
	w := m.rowWidth()
	free := w - lipgloss.Width(left) - lipgloss.Width(right)
	if free < 1 { // narrow: the right side wins, the left side is cut
		left = lipgloss.NewStyle().MaxWidth(max(w-lipgloss.Width(right)-1, 1)).Render(left)
		free = max(w-lipgloss.Width(left)-lipgloss.Width(right), 1)
	}
	return lipgloss.NewStyle().MaxWidth(w).Render(left + strings.Repeat(" ", free) + right)
}

func (m Model) counts() string {
	var running, queued, needs int
	for _, is := range m.issues {
		if is.Session == nil {
			continue
		}
		switch is.Session.Kind() {
		case state.KindRunning:
			running++
		case state.KindQueued:
			queued++
		case state.KindNeedsInput:
			needs++
		}
	}
	var parts []string
	if needs > 0 {
		parts = append(parts, lipgloss.NewStyle().Bold(true).Foreground(colorYellow).Render(fmt.Sprintf("%d needs input", needs)))
	}
	sessions := fmt.Sprintf("%d/%d running", running, m.opts.MaxSessions)
	if queued > 0 {
		sessions += fmt.Sprintf(", %d queued", queued)
	}
	parts = append(parts, paint(toneBusy, sessions))
	return strings.Join(parts, "  ")
}

// messageLines is the message, or the lines of the open input.
func (m Model) messageLines() []string {
	if m.input != nil {
		return m.inputLines(m.input)
	}
	return []string{lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(paint(m.msgTone, m.msg))}
}

// enterKey is the text of enter on the selected issue, decided by
// state.EnterAction. It is padded to a fixed width so the keys after it stay
// where they are.
func (m Model) enterKey() string {
	const labelWidth = len("request fix")
	label := ""
	if m.cursor < len(m.issues) {
		switch state.EnterAction(m.issues[m.cursor]) {
		case state.ActionStart:
			label = "start"
		case state.ActionAnswer:
			label = "answer"
		case state.ActionRequestFix:
			label = "request fix"
		case state.ActionRetry:
			label = "retry"
		case state.ActionOpenPlan:
			label = "review plan"
		}
	}
	if label == "" {
		return paint(toneMuted, "enter "+empty) + strings.Repeat(" ", labelWidth-lipgloss.Width(empty))
	}
	return key("enter") + " " + label + strings.Repeat(" ", labelWidth-len(label))
}

func key(k string) string { return lipgloss.NewStyle().Bold(true).Render(k) }

func (m Model) keyLine() string {
	if m.input != nil {
		line := key("enter") + " send  " + key("esc") + " cancel"
		if m.input.err != "" {
			line += "  " + paint(toneAttention, m.input.err)
		}
		return lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(line)
	}
	line := strings.Join([]string{
		m.enterKey(),
		key("o") + " open",
		key("tab") + " switch",
		key("j/k") + " move",
		key("r") + " reload",
		key("q") + " quit",
	}, "  ")
	return lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(line)
}
