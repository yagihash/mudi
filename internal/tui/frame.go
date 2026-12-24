package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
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
	if d := m.draftStatus(); d != "" {
		parts = append(parts, d)
	}
	if needs > 0 {
		parts = append(parts, lipgloss.NewStyle().Bold(true).Foreground(colorYellow).Render(fmt.Sprintf("%d needs input", needs)))
	}
	// The sessions of issues that are not listed are counted too: they take
	// slots like the others, and the numbers say which issues they are.
	u := m.unlisted
	running, queued = running+len(u.Running), queued+len(u.Queued)
	sessions := fmt.Sprintf("%d/%d running", running, m.opts.MaxSessions)
	if queued > 0 {
		sessions += fmt.Sprintf(", %d queued", queued)
	}
	parts = append(parts, paint(toneBusy, sessions))
	if hidden := append(append([]int(nil), u.Running...), u.Queued...); len(hidden) > 0 {
		parts = append(parts, paint(toneAttention, "not listed: "+issueNumbers(hidden)))
	}
	return strings.Join(parts, "  ")
}

// issueNumbers is "#3, #7" for a few issues, and the first ones and how many
// more for many.
func issueNumbers(ns []int) string {
	const show = 3
	var parts []string
	for i, n := range ns {
		if i == show {
			parts = append(parts, fmt.Sprintf("+%d", len(ns)-show))
			break
		}
		parts = append(parts, fmt.Sprintf("#%d", n))
	}
	return strings.Join(parts, ", ")
}

// messageLines is the message, or the lines of the open input and where its
// caret is in them; the caret is nil when no input is open.
func (m Model) messageLines() ([]string, *caretPos) {
	if in := m.listInput(); in != nil {
		lines, at := m.inputBlock(in)
		return lines, &at
	}
	if c := m.confirmScreen(); c != nil {
		return []string{lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(paint(toneAttention, c.prompt()))}, nil
	}
	return []string{lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(m.messageText())}, nil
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
		case state.ActionRestart:
			label = "restart"
		case state.ActionAnswer:
			label = "answer"
		case state.ActionRequestFix:
			label = "request fix"
		case state.ActionRetry:
			label = "retry"
		case state.ActionOpenPlan:
			label = "review plan"
		case state.ActionContinue:
			label = "continue"
		}
	}
	if label == "" {
		return paint(toneMuted, "enter "+empty) + strings.Repeat(" ", labelWidth-lipgloss.Width(empty))
	}
	return key("enter") + " " + label + strings.Repeat(" ", labelWidth-len(label))
}

func key(k string) string { return lipgloss.NewStyle().Bold(true).Render(k) }

func (m Model) keyLine() string {
	if m.listInput() != nil {
		line := key("enter") + " send  " + key("esc") + " cancel"
		return lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(line)
	}
	if m.confirmScreen() != nil {
		return m.confirmKeyLine()
	}
	keys := []string{
		m.enterKey(),
		m.stopKey(),
	}
	if m.opts.Drafts != nil {
		keys = append(keys, m.draftKey())
	}
	keys = append(keys,
		key("o")+" open",
		key("p")+" PRs",
		key("tab")+" switch",
		key("j/k")+" move",
	)
	if _, rightW := m.split(); rightW > 0 { // < and > do nothing without the right side
		keys = append(keys, key("</>")+" resize")
	}
	keys = append(keys, key("r")+" reload", key("q")+" quit")
	line := strings.Join(keys, "  ")
	return lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(line)
}
