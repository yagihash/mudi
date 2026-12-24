package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/sessionlog"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
)

// Lister reads the issues to show. The real one wraps board.List; the model
// never touches GitHub or a worktree itself. Like board.List, it may return
// issues and an error together (some records could not be read). The issues
// are then the list, also when there are none: only a *NoListError says that
// there is no list.
type Lister func(ctx context.Context) ([]state.Issue, error)

// NoListError is what a Lister returns when it has no list of issues at all:
// the list could not be read, and there is none from an earlier read either.
// The screen keeps the list it has then. An error of any other kind comes
// with the list, and no issues with such an error is a list without issues:
// taking it for a read that failed would leave issues on the screen that are
// no longer listed.
type NoListError struct{ Err error }

func (e *NoListError) Error() string { return e.Err.Error() }

func (e *NoListError) Unwrap() error { return e.Err }

// loadKind is why a read was started.
type loadKind int

const (
	loadAuto        loadKind = iota // the first read
	loadManual                      // the user asked for it with r
	loadAfterAction                 // an operation finished; its message stays
	loadPeriodic                    // the timer asked for it (Options.Interval)
	loadAfterCreate                 // like loadAfterAction, but GitHub is read again: an issue was created
)

// refreshKey marks the context of a read that must not use kept issues.
type refreshKey struct{}

// Refresh says whether the read that ctx belongs to was asked for by the user
// with r, or follows the creation of an issue: a Lister that keeps something it read earlier (the issues of
// GitHub) reads it again then, and may use what it has otherwise.
func Refresh(ctx context.Context) bool {
	v, _ := ctx.Value(refreshKey{}).(bool)
	return v
}

// WithRefresh returns ctx marked as the context of a read the user asked for
// with r (see Refresh). The model sets it itself; a test of a Lister uses it.
func WithRefresh(ctx context.Context) context.Context {
	return context.WithValue(ctx, refreshKey{}, true)
}

// tickMsg is the timer of the periodic read.
type tickMsg struct{}

// logMsg is the result of reading the Session log of one issue.
type logMsg struct {
	number  int
	entries []sessionlog.Entry
}

// readTimeout bounds one read of the issues, so a read that hangs ends with an
// error and the screen does not say "reloading…" for ever. A variable for tests.
var readTimeout = 2 * time.Minute

// loadedMsg is the result of a Lister call.
type loadedMsg struct {
	issues []state.Issue
	err    error
	kind   loadKind
	draft  state.Draft
	// unlisted is set when the read gave a list to compare with.
	unlisted    Unlisted
	hasUnlisted bool
}

// Unlisted is the issues that have a session but are not in the list: they
// were closed, or no longer match the query. Their sessions go on, and take
// slots, where no row shows them.
type Unlisted struct {
	Running, Queued []int // issue numbers
}

// Options is what the screen shows besides the issues.
type Options struct {
	Repo        config.Repo
	Query       string
	MaxSessions int // the limit of running sessions, from the config

	// Log reads the Session log of an issue; nil means no log is shown. The
	// model calls it when the selection changes and after each read of the
	// issues.
	Log func(state.Issue) ([]sessionlog.Entry, error)
	// Actions does what enter and o ask for; nil means they do nothing.
	Actions Actions
	// Unlisted finds the sessions of issues that are not among listed; nil
	// means none are looked for. It is called after each read that gave a
	// list.
	Unlisted func(listed []state.Issue) (Unlisted, error)
	// Drafts is the draft of a new issue; nil means n does nothing.
	Drafts Drafts
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// Interval is the time between the end of a read and the start of the
	// next periodic one; 0 means the screen only reads when it starts, after
	// an operation, and on r.
	Interval time.Duration
}

// Model is the list screen.
type Model struct {
	list Lister
	opts Options

	// issues is in screen order: grouped by section, in the order of
	// state.Sections. The cursor is an index into it, so j and k move across
	// the sections.
	issues []state.Issue
	cursor int

	tab Tab
	// splitPct is the share of the terminal the right side has, in percent,
	// moved by < and >; 0 means defaultRightPct. It lives as long as the
	// process: it is not saved.
	splitPct int
	log      []sessionlog.Entry // the Session log of the issue logOf
	// logOf is the issue number log belongs to, so a log that arrives after the
	// selection moved on is dropped.
	logOf int

	// screen is what is open over the list: the text field of the message
	// line (*input), the stop question on the message line (*confirmStop),
	// the plan screen, the compose screen or the draft screen. nil when the list is shown. Only
	// one is open at a time.
	screen screen
	// draft is the draft of a new issue as it was last read.
	draft state.Draft
	busy  bool // an operation runs; enter waits for it

	// Reads never overlap: loading says one is running, and a read asked for
	// meanwhile is kept in wanted (the strongest one) and started when the
	// running one ends. ticking says the timer of the periodic read is set,
	// so there is only one.
	loading bool
	wanted  loadKind
	hasWant bool
	ticking bool

	readFailed bool // the message on the screen is that the last read failed
	// unlisted is the sessions of issues that are not in issues.
	unlisted Unlisted

	// termWidth and termHeight are the terminal's size, 0 until it has told;
	// width and height are what is left inside the margin (see margins).
	termWidth, termHeight int
	width, height         int
	msg                   string
	msgTone               tone
	// msgTail is the end of msg that a reload added after the message of an
	// operation; messageText paints it apart from the rest.
	msgTail string
	// op is the message of the last operation. A reload the user asks for
	// while it is on the line is added to it instead of replacing it.
	op string
}

// New returns the list screen that reads its issues with list.
// The first read is Init's, so a read is running from the start.
func New(list Lister, opts Options) Model { return Model{list: list, opts: opts, loading: true} }

// Init starts the first read.
func (m Model) Init() tea.Cmd { return m.read(loadAuto) }

// read is the command of a read of the issues.
func (m Model) read(kind loadKind) tea.Cmd {
	list, drafts, unlisted := m.list, m.opts.Drafts, m.opts.Unlisted
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
		defer cancel()
		if kind == loadManual || kind == loadAfterCreate {
			ctx = WithRefresh(ctx)
		}
		issues, err := list(ctx)
		msg := loadedMsg{issues: issues, err: err, kind: kind}
		// A read can give a list and an error (some issues left out, a record
		// that is broken): the list is still what the screen shows, so the
		// sessions without a row are the ones not in it. Without a list, what
		// the screen had stays.
		var noList *NoListError
		if unlisted != nil && !errors.As(err, &noList) {
			if u, uerr := unlisted(issues); uerr == nil {
				msg.unlisted, msg.hasUnlisted = u, true
			}
		}
		if drafts != nil {
			msg.draft = drafts.Load()
		}
		return msg
	}
}

// load asks for a read. While one runs it starts nothing: the read is started
// when the running one ends. It is the only place that starts a read after
// Init, so two reads never run at once.
func (m Model) load(kind loadKind) (Model, tea.Cmd) {
	if m.loading {
		if !m.hasWant || kind == loadManual || m.wanted == loadPeriodic || (kind == loadAfterCreate && m.wanted != loadManual) {
			m.wanted = kind
		}
		m.hasWant = true
		return m, nil
	}
	m.loading = true
	return m, m.read(kind)
}

// afterLoad is what follows a finished read: the read that was asked for
// meanwhile, and otherwise the timer of the next periodic read.
func (m Model) afterLoad() (Model, tea.Cmd) {
	m.loading = false
	if m.hasWant {
		kind := m.wanted
		m.hasWant = false
		return m.load(kind)
	}
	if m.opts.Interval > 0 && !m.ticking {
		m.ticking = true
		return m, tea.Tick(m.opts.Interval, func(time.Time) tea.Msg { return tickMsg{} })
	}
	return m, nil
}

// Update handles keys, the size of the terminal and a finished read.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m = m.resized(msg.Width, msg.Height)
	case loadedMsg:
		m, logCmd := m.withDraft(msg.draft).withUnlisted(msg).loaded(msg)
		m, next := m.afterLoad()
		return m, tea.Batch(logCmd, next)
	case logMsg:
		if is, ok := m.selected(); ok && is.Number == msg.number {
			m.log, m.logOf = msg.entries, msg.number
		}
	case tickMsg:
		m.ticking = false
		if m.loading {
			return m, nil // the read that ends next sets the timer again
		}
		return m.load(loadPeriodic)
	case actedMsg:
		return m.acted(msg)
	case openedMsg:
		m = m.opened(msg)
	case tea.PasteMsg:
		if m.screen != nil {
			m.screen = m.screen.withPaste(msg.Content)
		}
	case tea.KeyPressMsg:
		switch m.screen.(type) {
		case *composeView:
			return m.updateCompose(msg)
		case *planView:
			return m.updatePlan(msg)
		case *draftView:
			return m.updateDraft(msg)
		case *input:
			return m.updateInput(msg)
		case *confirmStop:
			return m.updateConfirm(msg)
		}
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "j", "down":
			m.cursor = min(m.cursor+1, max(len(m.issues)-1, 0))
			return m.refreshLog()
		case "k", "up":
			m.cursor = max(m.cursor-1, 0)
			return m.refreshLog()
		case "tab":
			m.tab = m.tab.next()
		case "<":
			m = m.moveSplit(splitStepPct)
		case ">":
			m = m.moveSplit(-splitStepPct)
		case "enter":
			return m.enter()
		case "s":
			return m.askStop()
		case "n":
			return m.openDraft(), nil
		case "o":
			return m.open()
		case "p":
			return m.openPRs()
		case "r":
			m = m.reloadMsg("reloading…")
			return m.load(loadManual)
		}
	}
	return m, nil
}

// withUnlisted takes the sessions of issues that are not listed, from a read
// that looked for them.
func (m Model) withUnlisted(msg loadedMsg) Model {
	if msg.hasUnlisted {
		m.unlisted = msg.unlisted
	}
	return m
}

// loaded takes the result of a read. The cursor stays on the same issue when
// it is still there.
func (m Model) loaded(msg loadedMsg) (Model, tea.Cmd) {
	var noList *NoListError
	if errors.As(msg.err, &noList) {
		// A read that failed whole says nothing about the issues: the list the
		// screen had stays, and the error goes to the message line.
		m.readFailed = true
		m = m.readErrorMsg(msg.err)
		return m.refreshLog()
	}
	var keep int
	if m.cursor < len(m.issues) {
		keep = m.issues[m.cursor].Number
	}
	m.issues = inScreenOrder(msg.issues)
	m.cursor = 0
	for i, is := range m.issues {
		if is.Number == keep && keep != 0 {
			m.cursor = i
		}
	}
	m = m.keepPlan().keepCompose().keepConfirm()
	failed := m.readFailed
	m.readFailed = msg.err != nil
	switch {
	case msg.err != nil:
		m = m.readErrorMsg(msg.err)
	case failed && m.showsOp():
		m.msg, m.msgTail = m.op, ""
		if msg.kind == loadManual {
			m = m.reloadMsg(fmt.Sprintf("reloaded: %d issues", len(m.issues)))
		}
	case msg.kind == loadAfterAction || msg.kind == loadAfterCreate:
		// keep the message of the operation
	case msg.kind == loadPeriodic:
		// the timer reads quietly: a message of the user's (an operation, a
		// reload) stays, but the report of a failed read goes when it works again
		if failed {
			m.msg = ""
		}
	case msg.kind == loadManual:
		m = m.reloadMsg(fmt.Sprintf("reloaded: %d issues", len(m.issues)))
	default:
		m.msg = ""
	}
	return m.refreshLog()
}

// reloadMsg shows what the reload says. While the message of an operation is
// on the line it stays, and the reload follows it.
func (m Model) reloadMsg(text string) Model {
	if m.showsOp() {
		m.msg, m.msgTail = m.op+opSep+text, opSep+text
		return m
	}
	m.msg, m.msgTone, m.msgTail = text, toneMuted, ""
	return m
}

// showsOp reports whether the message of an operation is on the line, alone or
// with what a read said after it.
func (m Model) showsOp() bool {
	return m.op != "" && (m.msg == m.op || strings.HasPrefix(m.msg, m.op+opSep))
}

// readErrorMsg shows the error of a read. The message of an operation stays,
// with the error after it: the user has to see whether what they asked for was
// done.
func (m Model) readErrorMsg(err error) Model {
	text := readErrorStart + oneLine(err.Error())
	if m.showsOp() {
		m.msg, m.msgTail = m.op+opSep+text, opSep+text
		return m
	}
	m.msg, m.msgTone, m.msgTail = text, toneAttention, ""
	return m
}

// messageText is the message painted: in the tone of the message, except what
// a read added after an operation's message (msgTail), which is muted, or in
// the tone of an error, whatever the operation's tone is.
func (m Model) messageText() string {
	if m.msgTail != "" && strings.HasSuffix(m.msg, m.msgTail) {
		tail := toneMuted
		if strings.HasPrefix(m.msgTail, opSep+readErrorStart) {
			tail = toneAttention
		}
		return paint(m.msgTone, strings.TrimSuffix(m.msg, m.msgTail)) + paint(tail, m.msgTail)
	}
	return paint(m.msgTone, m.msg)
}

const opSep = "  ·  "

// readErrorStart starts the message of a read that failed.
const readErrorStart = "could not read: "

// inScreenOrder groups issues by state.SectionOf, in the order of
// state.Sections, and keeps the given order inside a section.
func inScreenOrder(issues []state.Issue) []state.Issue {
	out := make([]state.Issue, 0, len(issues))
	for _, sec := range state.Sections() {
		for _, is := range issues {
			if state.SectionOf(is) == sec {
				out = append(out, is)
			}
		}
	}
	return out
}

func oneLine(s string) string { return strings.Join(strings.Fields(textsafe.Line(s)), " ") }

// View draws the list, or the screen open over it. While an input is open the
// terminal's cursor is shown at its caret, a bar like a text field's; it is the
// only caret drawn, and the terminal's IME shows the text being composed
// there. Otherwise the cursor is hidden.
func (m Model) View() tea.View {
	screen, at := m.draw()
	v := tea.NewView(m.framed(screen))
	v.AltScreen = true
	if at != nil {
		x, y := m.frameMargins()
		v.Cursor = &tea.Cursor{Position: tea.Position{X: x + at.col, Y: y + at.row}, Shape: tea.CursorBar, Blink: true}
	}
	return v
}

// chromeLines is the lines around the list: the top line, the message line
// and the key line.
const chromeLines = 3

// Margins around every screen: the lines above and below and the columns at
// each side. A terminal too small for them gets none, so a screen never
// outgrows the terminal.
const (
	marginY = 1
	marginX = 2
)

// margins is the margin of a terminal of this size: x columns at each side
// and y lines above and below. The two axes are decided separately. The
// columns are left only when the terminal is wider than 2*marginX (more than
// 4 columns), and the lines only when it is taller than 2*marginY (more than
// 2 lines); a terminal of 3 lines gets the margin, so a single line is left
// for the screen. A terminal that is not larger than that gets no margin on
// that axis, so the screen keeps the whole terminal there.
func margins(termWidth, termHeight int) (x, y int) {
	if termWidth > 2*marginX {
		x = marginX
	}
	if termHeight > 2*marginY {
		y = marginY
	}
	return x, y
}

// resized remembers the terminal's size and the room inside the margin. This
// is the only place that subtracts the margin, and frameMargins the only one
// that says how much framed (and the cursor of View) adds.
func (m Model) resized(termWidth, termHeight int) Model {
	m.termWidth, m.termHeight = termWidth, termHeight
	m.width, m.height = termWidth, termHeight
	if termWidth > 0 && termHeight > 0 {
		x, y := margins(termWidth, termHeight)
		m.width, m.height = termWidth-2*x, termHeight-2*y
	}
	return m
}

// frameMargins is the margin framed puts around the screen: x columns at
// each side and y lines above and below; none until the terminal has told its
// size.
func (m Model) frameMargins() (x, y int) {
	if m.termWidth <= 0 || m.termHeight <= 0 {
		return 0, 0
	}
	return margins(m.termWidth, m.termHeight)
}

// framed puts the margin around a screen made for the room inside it.
func (m Model) framed(screen string) string {
	if m.termWidth <= 0 || m.termHeight <= 0 {
		return screen
	}
	x, y := m.frameMargins()
	pad := strings.Repeat(" ", x)
	lines := strings.Split(screen, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = pad + l
		}
	}
	blank := make([]string, y)
	return strings.Join(append(append(append([]string{}, blank...), lines...), blank...), "\n")
}

// render is the whole screen, without the margin (View adds it).
func (m Model) render() string {
	s, _ := m.draw()
	return s
}

// draw is the whole screen, without the margin, and where the caret of the
// open input is on it; nil when no input is open or it is cut off. The list is
// the top line, the list, the message line and the key line. With a known
// height the list is padded to a fixed size, so the key line is always on the
// last line.
func (m Model) draw() (string, *caretPos) {
	switch m.screen.(type) {
	case *composeView:
		return m.renderTyping(m.composeTyping())
	case *planView:
		return m.renderReading(m.planReading())
	case *draftView:
		return m.renderDraft()
	}
	leftW, rightW := m.split()
	lines, cursorLine := m.bodyLines(leftW)
	h, limited := m.bodyHeight()
	if limited {
		if len(lines) > h {
			// keep the cursor in view, with the window at the top when it fits (the
			// header of the cursor's section is the line above its first row, so it
			// stays with it whenever the window has two lines)
			start := min(max(cursorLine-h+1, 0), len(lines)-h)
			lines = lines[start : start+h]
		}
		for len(lines) < h {
			lines = append(lines, "")
		}
	}
	if rightW > 0 && (!limited || h > 0) {
		lines = joinColumns(lines, leftW, m.rightLines(rightW, h, limited))
	}
	all := append([]string{m.topLine()}, lines...)
	msg, at := m.messageLines()
	if at != nil {
		at.row += len(all)
	}
	all = append(all, msg...)
	all = append(all, m.keyLine())
	// a terminal lower than the chrome: the last lines, key line first
	all, at = m.lastLines(all, at)
	return strings.Join(all, "\n"), at
}

// lastLines is the last lines of a screen that fit the height, all of them
// while the height is not known, with the caret at on them moved to match: nil
// when its line is cut off.
func (m Model) lastLines(all []string, at *caretPos) ([]string, *caretPos) {
	if m.height <= 0 || len(all) <= m.height {
		return all, at
	}
	cut := len(all) - m.height
	if at != nil {
		if at.row < cut {
			at = nil
		} else {
			at = &caretPos{row: at.row - cut, col: at.col}
		}
	}
	return all[cut:], at
}

// defaultWidth is used until the terminal has told its size.
const defaultWidth = 80

func (m Model) rowWidth() int {
	if m.width <= 0 {
		return defaultWidth
	}
	return m.width
}

// bodyHeight is the number of lines the list may use; limited is false until
// the size of the terminal is known. On a terminal lower than the chrome it is 0.
func (m Model) bodyHeight() (h int, limited bool) {
	if m.height <= 0 {
		return 0, false
	}
	return max(m.height-m.chrome(), 0), true
}

// bodyLines is a header line per section that has issues, then its rows, with
// an empty line between sections. It also says which line holds the cursor.
func (m Model) bodyLines(width int) (lines []string, cursorLine int) {
	layout := NewLayout(m.issues, width)
	var current state.Section
	for i, is := range m.issues {
		if sec := state.SectionOf(is); sec != current {
			if current != 0 {
				lines = append(lines, "")
			}
			current = sec
			lines = append(lines, m.sectionHeader(sec, width))
		}
		if i == m.cursor {
			cursorLine = len(lines)
		}
		lines = append(lines, layout.Row(is, i == m.cursor))
	}
	return lines, cursorLine
}

// sectionHeader is the name in bold, the count and a rule to the end of width.
func (m Model) sectionHeader(sec state.Section, width int) string {
	n := 0
	for _, is := range m.issues {
		if state.SectionOf(is) == sec {
			n++
		}
	}
	strong, faint := headerColors(sec)
	name, count := sec.String(), fmt.Sprintf(" %d ", n)
	rule := max(width-lipgloss.Width(name)-lipgloss.Width(count), 0)
	line := lipgloss.NewStyle().Bold(true).Foreground(strong).Render(name) +
		lipgloss.NewStyle().Foreground(faint).Render(count+strings.Repeat("─", rule))
	if width > 0 {
		line = lipgloss.NewStyle().MaxWidth(width).Render(line)
	}
	return line
}

// screen is what is open over the list: *input, *confirmStop, *planView,
// *composeView or *draftView. A
// model holds one, so two can not be open together; keys and pastes go to it
// from Update.
type screen interface {
	// withPaste is the screen after text was pasted into its input, if it has
	// one open.
	withPaste(text string) screen
}

func (in *input) withPaste(text string) screen { return in.pasted(text) }

func (v *planView) withPaste(text string) screen {
	if v.input == nil {
		return v
	}
	next := *v
	next.input = v.input.pasted(text)
	return &next
}

func (v *composeView) withPaste(text string) screen {
	next := *v
	next.input = v.input.pasted(text)
	return &next
}

// listInput is the text field of the message line, nil when it is not open.
func (m Model) listInput() *input {
	in, _ := m.screen.(*input)
	return in
}

// planScreen is the plan screen, nil when it is not open.
func (m Model) planScreen() *planView {
	p, _ := m.screen.(*planView)
	return p
}

// composeScreen is the compose screen, nil when it is not open.
func (m Model) composeScreen() *composeView {
	v, _ := m.screen.(*composeView)
	return v
}
