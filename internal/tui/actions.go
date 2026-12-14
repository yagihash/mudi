package tui

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
)

// Actions is what the screen can ask for besides reading. The model never
// touches GitHub, a worktree or a process itself: the real implementation
// wraps launch.Queue, and a test gives a fake.
type Actions interface {
	// Start begins a session for the issue. queued is true when the limit of
	// running sessions made it wait for a free slot.
	Start(ctx context.Context, number int, policy string) (queued bool, err error)
	// Answer sends the user's answer to a session that needs input.
	Answer(ctx context.Context, number int, text string) error
	// RequestFix asks the session of an issue that is in review to change
	// its work; it continues the same session.
	RequestFix(ctx context.Context, number int, text string) error
	// RetryStartsOver says Retry of number starts from the first instruction,
	// so the compose screen takes a policy for it; false means it resumes.
	RetryStartsOver(number int) (bool, error)
	// Retry runs a failed session again.
	Retry(ctx context.Context, number int, policy string) error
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
	// reopenCompose is the compose screen to open again, with what the user
	// typed, when a start, retry or answer fails.
	reopenCompose *composeView
	failed        string
}

// openedMsg is the result of Open.
type openedMsg struct{ err error }

// input is the text field of the message line, open while the user types a fix
// request (and the text field of a full-screen screen). It remembers the issue and the action it was opened
// for, so a read of the issues under it changes nothing.
type input struct {
	number int
	action state.Action
	text   []rune
	// err is why the last send failed. The input hides the message line, so
	// the lines under the input show it, wrapped, until the user changes the text.
	err string
}

func (in *input) prompt() string {
	if in.action == state.ActionOpenPlan {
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
	case state.ActionRequestFix:
		m.screen = &input{number: n, action: a}
	case state.ActionAnswer:
		return m.openCompose(is, a), nil
	case state.ActionOpenPlan:
		m.screen = &planView{number: n}
	case state.ActionStart:
		return m.openCompose(is, a), nil
	case state.ActionRetry:
		starts, err := acts.RetryStartsOver(n)
		switch {
		case err != nil:
			m.msg, m.msgTone = oneLine(fmt.Sprintf("Could not read the session of #%d: %s", n, err)), toneAttention
		case starts:
			return m.openCompose(is, a), nil
		default:
			return m.act("retrying…", func() actedMsg {
				err := acts.Retry(context.Background(), n, "")
				return actedMsg{text: fmt.Sprintf("Retrying the session for #%d.", n), err: err,
					failed: fmt.Sprintf("Could not retry the session for #%d: ", n)}
			})
		}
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
			m.screen = &in
		}
		if msg.reopenCompose != nil {
			v := *msg.reopenCompose
			in := *v.input
			in.err = m.msg
			v.input = &in
			m.screen = &v
		}
		if msg.reopenPlan != nil {
			p := *msg.reopenPlan
			in := *p.input
			in.err = m.msg
			p.input = &in
			m.screen = &p
		}
	} else {
		m.msg, m.msgTone = msg.text, toneMuted
	}
	m.op = m.msg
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

// openPRs gives the URL of each open pull request of the selected issue to
// Actions.Open, in the order of the detail screen. These are the pull
// requests of Issue.PRs, the ones the detail screen lists: one per sub-issue. Merged pull requests are
// done, and closed ones were given up, so neither is opened. When there is
// none to open, the message line says so. The first error stops the rest.
func (m Model) openPRs() (Model, tea.Cmd) {
	if m.opts.Actions == nil || m.cursor >= len(m.issues) {
		return m, nil
	}
	var urls []string
	for _, pr := range m.issues[m.cursor].PRs() {
		if pr.State == state.PROpen {
			urls = append(urls, pr.URL)
		}
	}
	if len(urls) == 0 {
		m.msg, m.msgTone, m.msgTail = "no open pull requests", toneMuted, ""
		return m, nil
	}
	acts := m.opts.Actions
	return m, func() tea.Msg {
		for _, u := range urls {
			if err := acts.Open(u); err != nil {
				return openedMsg{err: err}
			}
		}
		return openedMsg{}
	}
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
// screen alike: every key is text except enter, shift+enter and ctrl+j (a line
// break), esc, backspace and ctrl+c.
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
	case "shift+enter", "ctrl+j":
		return in.appended("\n"), keyEdited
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

// with returns the input with s typed at the end, without control characters;
// a newline or tab becomes a space, so a key never adds a line.
func (in *input) with(s string) *input { return in.appended(textsafe.Line(s)) }

// pasted returns the input with the pasted s at the end. Its newlines and tabs
// stay, so the input grows by a line for each; the other control characters
// are dropped. A terminal may send \r\n or \r for a line break.
func (in *input) pasted(s string) *input {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return in.appended(textsafe.Multiline(s))
}

// appended is the only place text is added, for a key and for a paste. s is
// already free of control characters.
func (in *input) appended(s string) *input {
	next := *in
	next.err = ""
	next.text = append(in.text[:len(in.text):len(in.text)], []rune(s)...)
	return &next
}

// extraLines is how many lines the input is higher than one.
func (in *input) extraLines() int {
	n := 0
	for _, r := range in.text {
		if r == '\n' {
			n++
		}
	}
	return n
}

// openInput is the input the screen shows, if one is open.
func (m Model) openInput() *input {
	if p := m.planScreen(); p != nil {
		return p.input
	}
	return m.listInput()
}

// chrome is the lines around the body: the top line, the message line (a line
// more for each line break of an open input, and for each line of the error of
// a failed send) and the key line.
func (m Model) chrome() int {
	if in := m.openInput(); in != nil {
		return chromeLines + in.extraLines() + len(m.errLines(in))
	}
	return chromeLines
}

// updateInput handles a key while the input is open.
func (m Model) updateInput(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	next, k := m.listInput().press(msg)
	switch k {
	case keyQuit:
		return m, tea.Quit
	case keyCancel:
		m.screen = nil
	case keySubmit:
		return m.send()
	default:
		m.screen = next
	}
	return m, nil
}

// send sends the typed fix request. An empty
// text is not sent and the input stays open.
func (m Model) send() (Model, tea.Cmd) {
	in := m.listInput()
	text := strings.TrimSpace(string(in.text))
	if text == "" {
		return m, nil
	}
	acts, n := m.opts.Actions, in.number
	next, cmd := m.act("sending…", func() actedMsg {
		if err := acts.RequestFix(context.Background(), n, text); err != nil {
			return actedMsg{err: err, reopen: in, failed: fmt.Sprintf("Could not send the fix request for #%d: ", n)}
		}
		return actedMsg{text: fmt.Sprintf("Sent the fix request for #%d.", n)}
	})
	if cmd != nil {
		next.screen = nil
	}
	return next, cmd
}

// errLines is the error of the last failed send of in, wrapped to the width of
// the screen; nil when there is none.
func (m Model) errLines(in *input) []string {
	if in.err == "" {
		return nil
	}
	lines := wrap(in.err, m.rowWidth())
	for i, l := range lines {
		lines[i] = paint(toneAttention, l)
	}
	return lines
}

// inputBlock is the lines of the open input: its text, then the error of the
// last failed send.
func (m Model) inputBlock(in *input) []string {
	return append(m.inputLines(in), m.errLines(in)...)
}

// inputLines draws the input on the message lines, one for each line of the
// text. A line wider than the screen shows its end, where the user types on
// the last one.
func (m Model) inputLines(in *input) []string {
	w := m.rowWidth()
	prompt := in.prompt()
	caret := lipgloss.NewStyle().Reverse(true).Render(" ")
	text := strings.ReplaceAll(string(in.text), "\t", "    ")
	parts := strings.Split(text, "\n")
	out := make([]string, len(parts))
	for i, part := range parts {
		lead := ""
		if i == 0 {
			lead = prompt
		}
		avail := max(w-lipgloss.Width(lead)-1, 0)
		for lipgloss.Width(part) > avail && part != "" {
			_, size := utf8.DecodeRuneInString(part)
			part = part[size:]
		}
		line := paint(toneMuted, lead) + part
		if i == len(parts)-1 {
			line += caret
		}
		out[i] = lipgloss.NewStyle().MaxWidth(w).Render(line)
	}
	return out
}
