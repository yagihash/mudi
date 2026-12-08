// Package tui is the Bubble Tea model that lists issues. It owns state and
// rendering only; it does not start a program, read configuration, or launch
// anything for the selected issue.
package tui

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"

	"github.com/yagihash/mudi/internal/github"
)

// Source fetches issues. *github.Client satisfies it.
type Source interface {
	Search(ctx context.Context, query string) (github.SearchResult, error)
}

// Handoff starts the work on an issue (it clones, opens a worktree and starts
// Claude Code, in the real program). On success it returns a short message to
// show. The TUI knows nothing about how that is done.
type Handoff func(ctx context.Context, issue github.Issue) (string, error)

// Option configures a Model.
type Option func(*Model)

// WithHandoff sets the function the start key calls.
func WithHandoff(h Handoff) Option { return func(m *Model) { m.handoff = h } }

type state int

const (
	stateLoading state = iota
	stateList
	stateError
	stateEmpty
	stateDetail
)

// loadedMsg carries the result of a search.
type loadedMsg struct {
	seq    int
	result github.SearchResult
	err    error
}

// handoffMsg carries the result of a handoff.
type handoffMsg struct {
	issue github.Issue
	msg   string
	err   error
}

// Model is the issue list.
type Model struct {
	src   Source
	query string

	seq    int // id of the latest load; older results are dropped
	state  state
	issues []github.Issue
	result github.SearchResult // what the last search said about its completeness
	err    error

	body   []string // wrapped body of the open issue
	scroll int
	cursor int
	offset int // index of the first visible row

	handoff Handoff
	busy    bool   // a handoff is running
	quit    bool   // q was pressed during a handoff; quit once it has stopped
	notice  string // result of the last handoff, shown in place of the key hints

	root       context.Context // cancelled when the program quits
	cancel     context.CancelFunc
	loadCtx    context.Context // context of the latest load
	loadCancel context.CancelFunc

	width, height int
}

// New returns a model that lists the issues matching query.
func New(src Source, query string, opts ...Option) Model {
	m := Model{src: src, query: query, width: 80, height: 24}
	for _, o := range opts {
		o(&m)
	}
	m.root, m.cancel = context.WithCancel(context.Background())
	m.loadCtx, m.loadCancel = context.WithCancel(m.root)
	return m
}

// Init starts the first load.
func (m Model) Init() tea.Cmd { return m.load() }

func (m Model) load() tea.Cmd {
	src, query, seq, ctx := m.src, m.query, m.seq, m.loadCtx
	return func() tea.Msg {
		result, err := src.Search(ctx, query)
		return loadedMsg{seq: seq, result: result, err: err}
	}
}

// Update handles a message.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.clamp()
		if m.state == stateDetail {
			m.wrapBody()
		}
	case loadedMsg:
		if msg.seq != m.seq {
			return m, nil
		}
		m.issues, m.result, m.err = msg.result.Issues, msg.result, msg.err
		m.cursor, m.offset = 0, 0
		switch {
		case msg.err != nil:
			m.state = stateError
		case len(m.issues) == 0:
			m.state = stateEmpty
		default:
			m.state = stateList
		}
	case handoffMsg:
		m.busy = false
		if m.quit {
			return m, tea.Quit
		}
		if msg.err != nil {
			m.notice = fmt.Sprintf("Failed to start #%d: %v", msg.issue.Number, msg.err)
		} else {
			m.notice = fmt.Sprintf("Started #%d: %s", msg.issue.Number, msg.msg)
		}
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	act := actionFor(msg)
	if act == actQuit {
		m.cancel() // also stops a running load or handoff
		if m.busy {
			// Leave only once the handoff has stopped, so that it can clean up.
			m.quit = true
			m.notice = "Handing over; cancelling and waiting for it to stop ..."
			return m, nil
		}
		return m, tea.Quit
	}
	if m.busy {
		return m, nil // wait for the handoff; only quit is accepted
	}
	m.notice = ""
	if act == actStart && (m.state == stateList || m.state == stateDetail) && m.handoff != nil {
		is := m.issues[m.cursor]
		m.busy = true
		m.notice = fmt.Sprintf("Starting #%d ...", is.Number)
		h, ctx := m.handoff, m.root
		return m, func() tea.Msg {
			out, err := h(ctx, is)
			return handoffMsg{issue: is, msg: out, err: err}
		}
	}
	if act == actReload {
		// Reloading while loading cancels the previous load and starts over.
		m.loadCancel()
		m.loadCtx, m.loadCancel = context.WithCancel(m.root)
		m.seq++
		m.state = stateLoading
		return m, m.load()
	}
	switch m.state {
	case stateList:
		if act == actOpen {
			m.state = stateDetail
			m.scroll = 0
			m.wrapBody()
			return m, nil
		}
		m.moveCursor(act)
	case stateDetail:
		if act == actBack {
			m.state = stateList
			return m, nil
		}
		m.scrollBody(act)
	}
	return m, nil
}

// wrapBody wraps the open issue's body to the screen width.
func (m *Model) wrapBody() {
	m.body = nil
	body := cleanBody(m.issues[m.cursor].Body)
	body = strings.TrimRight(body, "\n")
	if body == "" {
		m.scroll = 0
		return
	}
	for _, line := range strings.Split(body, "\n") {
		m.body = append(m.body, wrap(line, m.width)...)
	}
	m.scroll = min(m.scroll, m.maxScroll())
}

// bodyRows is the number of body lines that fit under the heading.
func (m Model) bodyRows() int { return max(m.height-3, 1) }

func (m Model) maxScroll() int { return max(len(m.body)-m.bodyRows(), 0) }

func (m *Model) scrollBody(act action) {
	switch act {
	case actUp:
		m.scroll--
	case actDown:
		m.scroll++
	case actPageUp:
		m.scroll -= m.bodyRows()
	case actPageDown:
		m.scroll += m.bodyRows()
	case actTop:
		m.scroll = 0
	case actBottom:
		m.scroll = m.maxScroll()
	}
	m.scroll = min(max(m.scroll, 0), m.maxScroll())
}

// rows is the number of issue rows that fit: the screen minus the header and
// the footer.
func (m Model) rows() int { return max(m.height-2, 1) }

func (m *Model) moveCursor(act action) {
	switch act {
	case actUp:
		m.cursor--
	case actDown:
		m.cursor++
	case actPageUp:
		m.cursor -= m.rows()
	case actPageDown:
		m.cursor += m.rows()
	case actTop:
		m.cursor = 0
	case actBottom:
		m.cursor = len(m.issues) - 1
	default:
		return
	}
	m.clamp()
}

// clamp keeps the cursor in range and the window around it.
func (m *Model) clamp() {
	m.cursor = min(max(m.cursor, 0), max(len(m.issues)-1, 0))
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+m.rows() {
		m.offset = m.cursor - m.rows() + 1
	}
	m.offset = max(m.offset, 0)
}

// View renders the screen.
func (m Model) View() string {
	var b strings.Builder
	switch m.state {
	case stateLoading:
		b.WriteString("Loading issues...\n")
	case stateError:
		fmt.Fprintf(&b, "Error: %v\n", m.err)
	case stateEmpty:
		b.WriteString("No issues found.\n")
	case stateDetail:
		is := m.issues[m.cursor]
		b.WriteString(truncate(fmt.Sprintf("%s #%d %s", is.Repo, is.Number, cleanLine(is.Title)), m.width) + "\n")
		b.WriteString(truncate(cleanLine(is.URL), m.width) + "\n")
		if len(m.body) == 0 {
			b.WriteString("(no description)\n")
		}
		end := min(m.scroll+m.bodyRows(), len(m.body))
		for _, l := range m.body[min(m.scroll, end):end] {
			b.WriteString(l + "\n")
		}
	case stateList:
		b.WriteString(m.listHeader() + "\n")
		end := min(m.offset+m.rows(), len(m.issues))
		for i := m.offset; i < end; i++ {
			b.WriteString(m.row(i))
			b.WriteByte('\n')
		}
	}
	b.WriteString(m.footer())
	return m.fit(b.String())
}

// fit drops the lines that do not fit on a screen of m.height lines. The
// header and the footer take two or three lines, so on a very small terminal
// the lowest lines are the ones lost.
func (m Model) fit(s string) string {
	if m.height <= 0 {
		return s
	}
	lines := strings.SplitAfter(s, "\n")
	if len(lines) <= m.height {
		return s
	}
	return strings.TrimSuffix(strings.Join(lines[:m.height], ""), "\n")
}

func (m Model) row(i int) string {
	is := m.issues[i]
	marker := "  "
	if i == m.cursor {
		marker = "> "
	}
	line := fmt.Sprintf("%s%s #%d %s", marker, cleanLine(is.Repo.String()), is.Number, cleanLine(is.Title))
	if len(is.Labels) > 0 {
		line += " [" + cleanLine(strings.Join(is.Labels, ", ")) + "]"
	}
	return truncate(line, m.width)
}

// listHeader is the count line above the list. It says so when GitHub has
// more matches than the list shows, or the search may be incomplete.
func (m Model) listHeader() string {
	h := fmt.Sprintf("%d issues", len(m.issues))
	if m.result.Truncated {
		h = fmt.Sprintf("%d of %d issues (GitHub shows at most 1000)", len(m.issues), m.result.Total)
	}
	if m.result.Incomplete {
		h += " (incomplete: GitHub search timed out)"
	}
	return truncate(h, m.width)
}

func (m Model) footer() string {
	if m.notice != "" {
		return truncate(m.notice, m.width)
	}
	switch m.state {
	case stateList:
		return "↑/↓ j/k move · enter open · s start · r reload · g/G top/bottom · q quit"
	case stateDetail:
		return "↑/↓ j/k scroll · pgup/pgdn page · s start · esc back · r reload · q quit"
	case stateLoading:
		return "q quit"
	}
	return "r reload · q quit"
}

// truncate shortens s to at most width columns, counting East Asian wide
// characters as two.
func truncate(s string, width int) string {
	w := 0
	for i, r := range s {
		rw := runewidth.RuneWidth(r)
		if w+rw > width {
			return s[:i]
		}
		w += rw
	}
	return s
}

// wrap splits s into lines of at most width columns. An empty s gives one
// empty line.
func wrap(s string, width int) []string {
	var out []string
	for {
		head := truncate(s, width)
		if head == s {
			return append(out, s)
		}
		if head == "" {
			// A single character wider than the screen: emit it alone so
			// the loop makes progress.
			_, n := utf8.DecodeRuneInString(s)
			head = s[:n]
		}
		out = append(out, head)
		s = s[len(head):]
	}
}
