package tui

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/yagihash/mudi/internal/textsafe"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
)

// Actions is what the screen can ask for besides reading. The model never
// touches GitHub, a worktree or a process itself: the real implementation
// wraps launch.Queue and launch.Retry, and a test gives a fake.
type Actions interface {
	// Start begins a session for the issue. queued is true when the limit of
	// running sessions made it wait for a free slot.
	Start(ctx context.Context, number int) (queued bool, err error)
	// Answer sends the user's answer to a session that needs input.
	Answer(ctx context.Context, number int, text string) error
	// RequestFix asks the session of an issue that is in review to change
	// its work; it continues the same session.
	RequestFix(ctx context.Context, number int, text string) error
	// Retry runs a failed session again.
	Retry(ctx context.Context, number int) error
	// Approve resumes the session of an issue stopped with a plan, with the
	// plan approved.
	Approve(ctx context.Context, number int) error
	// Reject ends the plan of an issue without running claude.
	Reject(ctx context.Context, number int) error
	// RevisePlan resumes the session of an issue stopped with a plan, asking
	// for the plan to change as text says.
	RevisePlan(ctx context.Context, number int, text string) error
	// Open shows url in the browser.
	Open(url string) error
}

// actedMsg is the result of Start, Answer, RequestFix or Retry. text is the
// message to show when err is nil.
type actedMsg struct {
	text string
	err  error
}

// openedMsg is the result of Open.
type openedMsg struct{ err error }

// input is the text field of the message line, open while the user types an
// answer or a fix request. It remembers the issue and the action it was opened
// for, so a read of the issues under it changes nothing.
type input struct {
	number int
	action state.Action
	text   []rune
}

func (in *input) prompt() string {
	switch in.action {
	case state.ActionAnswer:
		return fmt.Sprintf("Answer #%d: ", in.number)
	case state.ActionOpenPlan:
		return fmt.Sprintf("Request changes to the plan for #%d: ", in.number)
	}
	return fmt.Sprintf("Request fix for #%d: ", in.number)
}

// enter does what state.EnterAction says for the selected issue. It is the
// only place that turns that decision into an operation.
func (m Model) enter() (Model, tea.Cmd) {
	if m.busy || m.opts.Actions == nil || m.cursor >= len(m.issues) {
		return m, nil
	}
	is := m.issues[m.cursor]
	acts, n := m.opts.Actions, is.Number
	switch a := state.EnterAction(is); a {
	case state.ActionAnswer, state.ActionRequestFix:
		m.input = &input{number: n, action: a}
	case state.ActionOpenPlan:
		m.plan = &planView{number: n}
	case state.ActionStart:
		return m.act("starting…", func() (string, error) {
			queued, err := acts.Start(context.Background(), n)
			if err != nil {
				return "", err
			}
			if queued {
				return fmt.Sprintf("Queued a session for #%d.", n), nil
			}
			return fmt.Sprintf("Started a session for #%d.", n), nil
		})
	case state.ActionRetry:
		return m.act("retrying…", func() (string, error) {
			err := acts.Retry(context.Background(), n)
			return fmt.Sprintf("Retrying the session for #%d.", n), err
		})
	}
	return m, nil
}

// act runs op in the background and marks the screen busy until it is done,
// so a second enter can not send the same thing twice.
func (m Model) act(working string, op func() (string, error)) (Model, tea.Cmd) {
	m.busy = true
	m.msg, m.msgTone = working, toneMuted
	return m, func() tea.Msg {
		text, err := op()
		return actedMsg{text: text, err: err}
	}
}

// acted takes the result of an operation. The screen does not guess the new
// state of the issue: it reads the issues again and shows the result of the
// operation until the read says something else.
func (m Model) acted(msg actedMsg) (Model, tea.Cmd) {
	m.busy = false
	if msg.err != nil {
		m.msg, m.msgTone = oneLine(msg.err.Error()), toneAttention
	} else {
		m.msg, m.msgTone = msg.text, toneMuted
	}
	return m.load(loadAfterAction)
}

// open gives the URL of the selected issue to Actions.Open.
func (m Model) open() (Model, tea.Cmd) {
	if m.opts.Actions == nil || m.cursor >= len(m.issues) {
		return m, nil
	}
	acts, url := m.opts.Actions, m.issues[m.cursor].URL
	return m, func() tea.Msg { return openedMsg{err: acts.Open(url)} }
}

func (m Model) opened(msg openedMsg) Model {
	if msg.err != nil {
		m.msg, m.msgTone = oneLine(msg.err.Error()), toneAttention
	}
	return m
}

// updateInput handles a key while the input is open: every key is text except
// enter, esc, backspace and ctrl+c.
func (m Model) updateInput(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	in := m.input
	switch msg.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.input = nil
	case "backspace":
		if n := len(in.text); n > 0 {
			next := *in
			next.text = in.text[: n-1 : n-1]
			m.input = &next
		}
	case "enter":
		return m.send()
	default:
		m.input = in.with(msg.Text)
	}
	return m, nil
}

// with returns the input with s typed at the end, without control characters.
func (in *input) with(s string) *input {
	next := *in
	next.text = append(in.text[:len(in.text):len(in.text)], []rune(textsafe.Line(s))...)
	return &next
}

// send sends the typed text with the action the input was opened for. An empty
// text is not sent and the input stays open.
func (m Model) send() (Model, tea.Cmd) {
	in := m.input
	text := strings.TrimSpace(string(in.text))
	if text == "" {
		return m, nil
	}
	m.input = nil
	acts, n := m.opts.Actions, in.number
	if in.action == state.ActionAnswer {
		return m.act("sending…", func() (string, error) {
			return fmt.Sprintf("Sent the answer for #%d.", n), acts.Answer(context.Background(), n, text)
		})
	}
	return m.act("sending…", func() (string, error) {
		return fmt.Sprintf("Sent the fix request for #%d.", n), acts.RequestFix(context.Background(), n, text)
	})
}

// inputLine draws the input on the message line. When the text is wider than
// the line, its end is shown, where the user types.
func (m Model) inputLine(in *input) string {
	w := m.rowWidth()
	prompt := in.prompt()
	text := string(in.text)
	avail := max(w-lipgloss.Width(prompt)-1, 0)
	for lipgloss.Width(text) > avail && text != "" {
		_, size := utf8.DecodeRuneInString(text)
		text = text[size:]
	}
	caret := lipgloss.NewStyle().Reverse(true).Render(" ")
	return lipgloss.NewStyle().MaxWidth(w).Render(paint(toneMuted, prompt) + text + caret)
}
