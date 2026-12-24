package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
)

// Actions is what the screen can ask for besides reading. The model never
// touches GitHub, a worktree or a process itself: the real implementation
// wraps launch.Queue, and a test gives a fake.
type Actions interface {
	// Start begins a session for the issue. queued is true when the limit of
	// running sessions made it wait for a free slot. body is the issue's body
	// as the user read it, here and below: the session is given that text.
	Start(ctx context.Context, number int, policy, body string) (queued bool, err error)
	// Restart begins a new session for an issue whose session ended (Done)
	// with the user's new request. queued is as in Start.
	Restart(ctx context.Context, number int, request, body string) (queued bool, err error)
	// Answer sends the user's answer to a session that needs input.
	Answer(ctx context.Context, number int, text string) error
	// RequestFix asks the session of an issue that is in review to change
	// its work; it continues the same session.
	RequestFix(ctx context.Context, number int, text string) error
	// RetryStartsOver says Retry of number starts from the first instruction,
	// so the compose screen takes a policy for it; false means it resumes.
	RetryStartsOver(number int) (bool, error)
	// Retry runs a failed session again.
	Retry(ctx context.Context, number int, policy, body string) error
	// Approve resumes the session of an issue stopped with a plan, with the
	// plan approved.
	Approve(ctx context.Context, number int) error
	// Reject ends the plan of an issue without running claude.
	Reject(ctx context.Context, number int) error
	// RevisePlan resumes the session of an issue stopped with a plan, asking
	// for the plan to change as text says.
	RevisePlan(ctx context.Context, number int, text string) error
	// Stop stops the session of an issue that runs or waits in the queue.
	Stop(ctx context.Context, number int) error
	// Continue gives a session the user stopped its next instruction: the
	// same session is resumed when it can be.
	Continue(ctx context.Context, number int, text, body string) error
	// Open shows url in the browser.
	Open(url string) error
}

// StatusError is what an operation returns when it was done but the issue's
// status on GitHub could not be set along with it. The screen shows the
// operation as done, with the reason after it; the session goes on.
type StatusError struct{ Err error }

func (e *StatusError) Error() string { return "could not set the issue status: " + e.Err.Error() }

func (e *StatusError) Unwrap() error { return e.Err }

// actedMsg is the result of an operation started by act: Start, Restart, Answer,
// RequestFix, Retry, Approve, Reject, RevisePlan, Stop or Continue. text is the message to
// show when err is nil or a *StatusError (the operation was done). When a send of typed text fails, reopen (the list's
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
	// reopenDraft is the draft screen to open again when an operation on the
	// draft fails.
	reopenDraft *draftView
	failed      string
	// refresh says the read that follows must read GitHub again.
	refresh bool
	// openDraft says to open the draft screen once the operation is done.
	openDraft bool
}

// openedMsg is the result of Open.
type openedMsg struct{ err error }

// input is the text field of the message line, open while the user types a fix
// request (and the text field of a full-screen screen). It remembers the issue and the action it was opened
// for, so a read of the issues under it changes nothing.
type input struct {
	// label is the prompt of an input that is not about an issue; when it is
	// empty, number and action say the prompt.
	label  string
	number int
	action state.Action
	text   []rune
	// after is how many runes of text come after the caret, so the zero value
	// puts the caret at the end, where the user types.
	after int
	// err is why the last send failed. The input hides the message line, so
	// the lines under the input show it, wrapped, until the user changes the text.
	err string
}

func (in *input) prompt() string {
	if in.label != "" {
		return in.label
	}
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
	case state.ActionStart, state.ActionRestart, state.ActionContinue:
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
				err := acts.Retry(context.Background(), n, "", is.Body)
				return actedMsg{text: fmt.Sprintf("Retrying the session for #%d.", n), err: err,
					failed: fmt.Sprintf("Could not retry the session for #%d: ", n)}
			})
		}
	}
	return m, nil
}

// act and run are the only places an operation starts. It runs op in the background and
// marks the screen busy until it is done, so a second enter can not send the
// same thing twice. When it can not start (busy, or no Actions) it returns a
// nil command and the model unchanged.
func (m Model) act(working string, op func() actedMsg) (Model, tea.Cmd) {
	if m.opts.Actions == nil {
		return m, nil
	}
	return m.run(working, op)
}

// run is act for an operation that is not one of Actions'.
func (m Model) run(working string, op func() actedMsg) (Model, tea.Cmd) {
	if m.busy {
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
	var se *StatusError
	if errors.As(msg.err, &se) {
		m.msg, m.msgTone = oneLine(msg.text+" But "+se.Error()), toneAttention
	} else if msg.err != nil {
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
		if msg.reopenDraft != nil {
			m.screen = msg.reopenDraft.failed(m.msg)
		}
	} else {
		m.msg, m.msgTone = msg.text, toneMuted
		if msg.openDraft {
			m = m.openDraft()
		}
	}
	m.op = m.msg
	if msg.refresh {
		return m.load(loadAfterCreate)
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

// press is the only place a key edits an input, for the list, the plan and
// the compose screen alike: every key is text except enter, shift+enter and
// ctrl+j (a line break), esc, backspace, delete, ctrl+c and the keys that move
// the caret: left and right by a character, up and down by a line, home and
// ctrl+a to the start of the line, end and ctrl+e to its end. So while an
// input is open no key reaches the screen under it.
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
		at := in.caret()
		if at == 0 {
			return in, keyEdited
		}
		return in.cut(in.prevCluster(at), at), keyEdited
	case "delete":
		at := in.caret()
		if at == len(in.text) {
			return in, keyEdited
		}
		return in.cut(at, in.nextCluster(at)), keyEdited
	case "left":
		return in.movedTo(in.prevCluster(in.caret())), keyEdited
	case "right":
		return in.movedTo(in.nextCluster(in.caret())), keyEdited
	case "up":
		return in.movedTo(in.lineMove(-1)), keyEdited
	case "down":
		return in.movedTo(in.lineMove(1)), keyEdited
	case "home", "ctrl+a":
		start, _ := in.lineAt(in.caret())
		return in.movedTo(start), keyEdited
	case "end", "ctrl+e":
		_, end := in.lineAt(in.caret())
		return in.movedTo(end), keyEdited
	}
	return in.with(msg.Text), keyEdited
}

// with returns the input with s typed at the caret, without control characters;
// a newline or tab becomes a space, so a key never adds a line.
func (in *input) with(s string) *input { return in.appended(textsafe.Line(s)) }

// pasted returns the input with the pasted s at the caret. Its newlines and tabs
// stay, so the input grows by a line for each; the other control characters
// are dropped. A terminal may send \r\n or \r for a line break.
func (in *input) pasted(s string) *input {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return in.appended(textsafe.Multiline(s))
}

// appended is the only place text is added, for a key and for a paste: s goes
// in at the caret, which stays after it (after the character s joins, when it
// is a mark that combines with the next one). s is already free of control
// characters. An empty s changes nothing, so a key without text keeps err.
func (in *input) appended(s string) *input {
	if s == "" {
		return in
	}
	at := in.caret()
	next := *in
	next.err = ""
	text := make([]rune, 0, len(in.text)+len(s))
	text = append(text, in.text[:at]...)
	text = append(text, []rune(s)...)
	next.text = append(text, in.text[at:]...)
	next.after = len(next.text) - next.snapped(at+utf8.RuneCountInString(s))
	return &next
}

// cut returns the input without the runes from i up to j, with the caret at i
// (or after the character the runes around i make once joined).
func (in *input) cut(i, j int) *input {
	next := *in
	next.err = ""
	text := make([]rune, 0, len(in.text)-(j-i))
	text = append(text, in.text[:i]...)
	next.text = append(text, in.text[j:]...)
	next.after = len(next.text) - next.snapped(i)
	return &next
}

// The caret moves by character as the screen shows it, a grapheme cluster: an
// emoji with its variation selector, a flag or a letter with combining marks
// is one character, and the caret never stops inside one.

// prevCluster is the start of the character before the index at; 0 at the start.
func (in *input) prevCluster(at int) int {
	prev := 0
	for _, b := range clusterStarts(in.text) {
		if b >= at {
			break
		}
		prev = b
	}
	return prev
}

// nextCluster is the end of the character the index at is on; len(text) at the end.
func (in *input) nextCluster(at int) int {
	for _, b := range clusterStarts(in.text) {
		if b > at {
			return b
		}
	}
	return len(in.text)
}

// snapped is the index at, or the end of the character it is inside.
func (in *input) snapped(at int) int {
	for _, b := range clusterStarts(in.text) {
		if b >= at {
			return b
		}
	}
	return len(in.text)
}

// clusterStarts is the index in rs where each character starts, then len(rs).
// A line break is a character of its own.
func clusterStarts(rs []rune) []int {
	out := []int{0}
	n := 0
	for _, c := range clusters(string(rs)) {
		n += utf8.RuneCountInString(c)
		out = append(out, n)
	}
	return out
}

// clusters is s cut into its characters.
func clusters(s string) []string {
	var out []string
	for s != "" {
		c, _ := ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
		if c == "" {
			_, size := utf8.DecodeRuneInString(s)
			c = s[:size]
		}
		out = append(out, c)
		s = s[len(c):]
	}
	return out
}

// cellWidth is how wide s is drawn in the input, where a tab is four spaces.
func cellWidth(s string) int { return lipgloss.Width(strings.ReplaceAll(s, "\t", "    ")) }

// caret is the index in text of the rune the caret is before; len(text) when it
// is at the end.
func (in *input) caret() int {
	return len(in.text) - min(max(in.after, 0), len(in.text))
}

// movedTo returns the input with the caret at the index at, kept within the
// text. The text and err stay.
func (in *input) movedTo(at int) *input {
	at = min(max(at, 0), len(in.text))
	if at == in.caret() {
		return in
	}
	next := *in
	next.after = len(in.text) - at
	return &next
}

// lineAt is the start of the line the index at is on and its end, the index of
// its line break or len(text).
func (in *input) lineAt(at int) (start, end int) {
	start, end = at, at
	for start > 0 && in.text[start-1] != '\n' {
		start--
	}
	for end < len(in.text) && in.text[end] != '\n' {
		end++
	}
	return start, end
}

// lineMove is where the caret goes when it moves by one line, up for -1 and
// down for 1: to the column it is at on the line above or below, or the end of
// that line when it is shorter. Columns count the width on the screen, so a
// wide character is two and a tab four. On the first line up, and on the last
// line down, the caret stays.
func (in *input) lineMove(dir int) int {
	at := in.caret()
	start, end := in.lineAt(at)
	col := cellWidth(string(in.text[start:at]))
	var from int
	switch {
	case dir < 0 && start > 0:
		from, _ = in.lineAt(start - 1)
	case dir > 0 && end < len(in.text):
		from = end + 1
	default:
		return at
	}
	_, to := in.lineAt(from)
	w, i := 0, from
	for _, c := range clusters(string(in.text[from:to])) {
		w += cellWidth(c)
		if w > col {
			return i
		}
		i += utf8.RuneCountInString(c)
	}
	return to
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
	if v := m.draftScreen(); v != nil {
		return v.revision()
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
		err := acts.RequestFix(context.Background(), n, text)
		return actedMsg{text: fmt.Sprintf("Sent the fix request for #%d.", n), err: err, reopen: in,
			failed: fmt.Sprintf("Could not send the fix request for #%d: ", n)}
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

// caretPos is where the caret of an open input is in some lines: the line,
// and the column (in cells) of the character it is before. The drawing of the
// input finds it while it lays the text out, so the two can not disagree; View
// puts the terminal's cursor there, which is the caret on the screen and where
// the terminal's IME shows the text being composed.
type caretPos struct{ row, col int }

// inputBlock is the lines of the open input: its text, then the error of the
// last failed send; and where the caret is in them.
func (m Model) inputBlock(in *input) ([]string, caretPos) {
	lines, at := m.inputLines(in)
	return append(lines, m.errLines(in)...), at
}

// inputLines draws the input on the message lines, one for each line of the
// text, and says where the caret is: on the character it is before, which
// keeps a column for it at the end of a line. A line wider than the screen
// shows its end; the line of the caret drops just enough of its start to show
// the caret. An input higher than the screen shows the lines around the caret.
func (m Model) inputLines(in *input) ([]string, caretPos) {
	w := m.rowWidth()
	prompt := in.prompt()
	at := in.caret()
	var out []string
	var caret caretPos
	start := 0
	for i, line := range strings.Split(string(in.text), "\n") {
		runes := []rune(line)
		lead := ""
		if i == 0 {
			lead = prompt
		}
		avail := max(w-lipgloss.Width(lead)-1, 0)
		var drawn string
		if at >= start && at <= start+len(runes) {
			before, under, rest := caretSplit(runes, at-start)
			// a wide character under the caret takes more than the one column kept for it
			before = trimStart(before, max(avail-(lipgloss.Width(under)-1), 0))
			drawn = before + under + rest
			// a prompt wider than the screen leaves the caret at its last column
			caret = caretPos{row: i, col: min(lipgloss.Width(lead)+lipgloss.Width(before), max(w-1, 0))}
		} else {
			drawn = trimStart(strings.ReplaceAll(line, "\t", "    "), avail)
		}
		out = append(out, lipgloss.NewStyle().MaxWidth(w).Render(paint(toneMuted, lead)+drawn))
		start += len(runes) + 1
	}
	if m.height > 0 {
		// the key line and the error stay under the input
		var from int
		out, from = around(out, caret.row, max(m.height-1-len(m.errLines(in)), 1))
		caret.row -= from
	}
	return out, caret
}

// trimStart is s without as many characters at its start as it takes to be at
// most w wide.
func trimStart(s string, w int) string {
	for width := lipgloss.Width(s); width > w && s != ""; {
		c, _ := ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
		if c == "" {
			_, size := utf8.DecodeRuneInString(s)
			c = s[:size]
		}
		s = s[len(c):]
		width -= lipgloss.Width(c)
	}
	return s
}

// around is at most n of lines, with the line row among them: the last n when
// row is one of them, else n from row down. from is the index in lines of the
// first line it keeps.
func around(lines []string, row, n int) (kept []string, from int) {
	if len(lines) <= n {
		return lines, 0
	}
	from = min(row, len(lines)-n)
	return lines[from : from+n], from
}

// caretSplit is a line of the input around the caret at the index at: the text
// before it, the character it is on (a space at the end of the line) and the
// text after it. A tab is four spaces, and the caret on one is on the first.
func caretSplit(line []rune, at int) (before, under, rest string) {
	tabs := func(s string) string { return strings.ReplaceAll(s, "\t", "    ") }
	before = tabs(string(line[:at]))
	if at == len(line) {
		return before, " ", ""
	}
	cs := clusters(string(line[at:]))
	rest = strings.Join(cs[1:], "")
	if cs[0] == "\t" {
		return before, " ", "   " + tabs(rest)
	}
	return before, cs[0], tabs(rest)
}
