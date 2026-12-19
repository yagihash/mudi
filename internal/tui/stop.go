package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
)

// confirmStop is the question on the message line that s opens over a
// session that runs or waits in the queue: y stops it, any other key leaves
// it. It remembers the issue, so a read of the issues under it changes
// nothing unless the session can no longer be stopped.
type confirmStop struct{ number int }

// withPaste ignores a paste: the question takes keys, not text.
func (c *confirmStop) withPaste(string) screen { return c }

func (c *confirmStop) prompt() string {
	return fmt.Sprintf("Stop the session for #%d? (y/n)", c.number)
}

// confirmScreen is the stop question, nil when it is not open.
func (m Model) confirmScreen() *confirmStop {
	c, _ := m.screen.(*confirmStop)
	return c
}

// askStop opens the stop question for the selected issue when its session
// can be stopped (state.Stoppable). Otherwise s does nothing.
func (m Model) askStop() (Model, tea.Cmd) {
	if m.busy || m.opts.Actions == nil || m.cursor >= len(m.issues) {
		return m, nil
	}
	is := m.issues[m.cursor]
	if !state.Stoppable(is) {
		return m, nil
	}
	m.screen = &confirmStop{number: is.Number}
	return m, nil
}

// updateConfirm handles a key while the stop question is open: y stops the
// session, ctrl+c quits, any other key closes the question.
func (m Model) updateConfirm(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	c := m.confirmScreen()
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "y":
		m.screen = nil
		acts, n := m.opts.Actions, c.number
		return m.act("stopping…", func() actedMsg {
			err := acts.Stop(context.Background(), n)
			return actedMsg{text: fmt.Sprintf("Stopped the session for #%d.", n), err: err,
				failed: fmt.Sprintf("Could not stop the session for #%d: ", n)}
		})
	}
	m.screen = nil
	return m, nil
}

// keepConfirm closes the stop question when a read says its issue is gone or
// its session can no longer be stopped (it ended meanwhile).
func (m Model) keepConfirm() Model {
	c := m.confirmScreen()
	if c == nil {
		return m
	}
	for _, is := range m.issues {
		if is.Number == c.number && state.Stoppable(is) {
			return m
		}
	}
	m.screen = nil
	return m
}

// stopKey is the text of s on the key line: bold when the selected issue's
// session can be stopped, muted otherwise, the same width either way so the
// keys after it stay where they are.
func (m Model) stopKey() string {
	if m.cursor < len(m.issues) && state.Stoppable(m.issues[m.cursor]) {
		return key("s") + " stop"
	}
	return paint(toneMuted, "s stop")
}

// confirmKeyLine is the key line while the stop question is open.
func (m Model) confirmKeyLine() string {
	line := key("y") + " stop  " + key("any other key") + " cancel"
	return lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(line)
}
