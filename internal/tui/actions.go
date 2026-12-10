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

// actedMsg is the result of an operation started by act: Start, Answer,
// RequestFix, Retry, Approve, Reject or RevisePlan. text is the message to
// show when err is nil. When a send of typed text fails, reopen (the list's
// input) or reopenPlan (the plan screen with its input) is what to open again
// with what the user typed, and failed is the start of the error message.
// Approve and Reject have neither: the user goes back to the list.
type actedMsg struct {
	text   string
	err    error
	reopen *input
	// reopenPlan is the plan screen to open again when a revision fails.
	reopenPlan *planView
	failed     string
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
	// err is why the last send failed. The input hides the message line, so
	// the key line shows it until the user changes the text.
	err string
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
		return m.act("starting…", func() actedMsg {
			queued, err := acts.Start(context.Background(), n)
			switch {
			case err != nil:
				return actedMsg{err: err}
			case queued:
				return actedMsg{text: fmt.Sprintf("Queued a session for #%d.", n)}
			}
			return actedMsg{text: fmt.Sprintf("Started a session for #%d.", n)}
		})
	case state.ActionRetry:
		return m.act("retrying…", func() actedMsg {
			err := acts.Retry(context.Background(), n)
			return actedMsg{text: fmt.Sprintf("Retrying the session for #%d.", n), err: err}
		})
	}
	return m, nil
}

// act is the only place an operation starts. It runs op in the background and
// marks the screen busy until it is done, so a second enter can not send the
// same thing twice. When it can not start (busy, or no Actions) it returns a
// nil command and the model unchanged.
func (m Model) act(working string, op func() actedMsg) (Model, tea.Cmd) {
	if m.busy || m.opts.Actions == nil {
		return m, nil
	}
	m.busy = true
	m.msg, m.msgTone = working, toneMuted
	return m, func() tea.Msg { return op() }
}

// acted takes the result of an operation. The screen does not guess the new
// state of the issue: it reads the issues again and shows the result of the
// operation until the read says something else.
func (m Model) acted(msg actedMsg) (Model, tea.Cmd) {
	m.busy = false
	if msg.err != nil {
		m.msg, m.msgTone = oneLine(msg.failed+msg.err.Error()), toneAttention
		if msg.reopen != nil {
			in := *msg.reopen
			in.err = m.msg
			m.input = &in
		}
		if msg.reopenPlan != nil {
			p := *msg.reopenPlan
			in := *p.input
			in.err = m.msg
			p.input = &in
			m.plan = &p
		}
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

// inputKey is what a key means to an open input.
type inputKey int

const (
	keyEdited inputKey = iota // the text changed, or nothing needed to
	keyCancel
	keySubmit
	keyQuit
)

// press is the only place a key edits an input, for the list and the plan
// screen alike: every key is text except enter, esc, backspace and ctrl+c.
// It returns the input after the key. Any change of the text clears err, so
// the error of a failed send stays until the user edits the text.
func (in *input) press(msg tea.KeyPressMsg) (*input, inputKey) {
	switch msg.String() {
	case "ctrl+c":
		return in, keyQuit
	case "esc":
		return in, keyCancel
	case "enter":
		return in, keySubmit
	case "backspace":
		n := len(in.text)
		if n == 0 {
			return in, keyEdited
		}
		next := *in
		next.text = in.text[: n-1 : n-1]
		next.err = ""
		return &next, keyEdited
	}
	return in.with(msg.Text), keyEdited
}

// with returns the input with s typed at the end, without control characters.
// It is the only place text is added, for a key and for a paste.
func (in *input) with(s string) *input {
	next := *in
	next.err = ""
	next.text = append(in.text[:len(in.text):len(in.text)], []rune(textsafe.Line(s))...)
	return &next
}

// updateInput handles a key while the input is open.
func (m Model) updateInput(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	next, k := m.input.press(msg)
	switch k {
	case keyQuit:
		return m, tea.Quit
	case keyCancel:
		m.input = nil
	case keySubmit:
		return m.send()
	default:
		m.input = next
	}
	return m, nil
}

// send sends the typed text with the action the input was opened for. An empty
// text is not sent and the input stays open.
func (m Model) send() (Model, tea.Cmd) {
	in := m.input
	text := strings.TrimSpace(string(in.text))
	if text == "" {
		return m, nil
	}
	acts, n := m.opts.Actions, in.number
	send, done, failed := acts.RequestFix, "Sent the fix request", "Could not send the fix request"
	if in.action == state.ActionAnswer {
		send, done, failed = acts.Answer, "Sent the answer", "Could not send the answer"
	}
	next, cmd := m.act("sending…", func() actedMsg {
		if err := send(context.Background(), n, text); err != nil {
			return actedMsg{err: err, reopen: in, failed: fmt.Sprintf("%s for #%d: ", failed, n)}
		}
		return actedMsg{text: fmt.Sprintf("%s for #%d.", done, n)}
	})
	if cmd != nil {
		next.input = nil
	}
	return next, cmd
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
