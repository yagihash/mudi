package tui

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/yagihash/mudi/internal/state"
)

// Lister reads the issues to show. The real one wraps board.List; the model
// never touches GitHub or a worktree itself. Like board.List, it may return
// issues and an error together (some records could not be read).
type Lister func(ctx context.Context) ([]state.Issue, error)

// loadedMsg is the result of a Lister call.
type loadedMsg struct {
	issues []state.Issue
	err    error
	manual bool // the user asked for it with r
}

// Model is the list screen.
type Model struct {
	list Lister

	// issues is in screen order: grouped by section, in the order of
	// state.Sections. The cursor is an index into it, so j and k move across
	// the sections.
	issues []state.Issue
	cursor int

	width, height int
	msg           string
}

// New returns the list screen that reads its issues with list.
func New(list Lister) Model { return Model{list: list} }

// Init starts the first read.
func (m Model) Init() tea.Cmd { return m.load(false) }

func (m Model) load(manual bool) tea.Cmd {
	list := m.list
	return func() tea.Msg {
		issues, err := list(context.Background())
		return loadedMsg{issues: issues, err: err, manual: manual}
	}
}

// Update handles keys, the size of the terminal and a finished read.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case loadedMsg:
		m = m.loaded(msg)
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "j", "down":
			m.cursor = min(m.cursor+1, max(len(m.issues)-1, 0))
		case "k", "up":
			m.cursor = max(m.cursor-1, 0)
		case "r":
			m.msg = "reloading…"
			return m, m.load(true)
		}
	}
	return m, nil
}

// loaded takes the result of a read. The cursor stays on the same issue when
// it is still there.
func (m Model) loaded(msg loadedMsg) Model {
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
	switch {
	case msg.err != nil:
		m.msg = "could not read: " + oneLine(msg.err.Error())
	case msg.manual:
		m.msg = fmt.Sprintf("reloaded: %d issues", len(m.issues))
	default:
		m.msg = ""
	}
	return m
}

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

func oneLine(s string) string { return strings.Join(strings.Fields(sanitize(s)), " ") }

// View draws the list.
func (m Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

// render is the whole screen as a string.
func (m Model) render() string {
	lines, cursorLine := m.bodyLines()
	if h := m.bodyHeight(); h > 0 && len(lines) > h {
		// keep the cursor in view, with the window at the top when it fits
		start := min(max(cursorLine-h+1, 0), len(lines)-h)
		lines = lines[start : start+h]
	}
	return strings.Join(lines, "\n")
}

// defaultWidth is used until the terminal has told its size.
const defaultWidth = 80

func (m Model) rowWidth() int {
	if m.width <= 0 {
		return defaultWidth
	}
	return m.width
}

// bodyHeight is the number of lines the list may use; 0 means no limit yet
// (the size of the terminal is not known).
func (m Model) bodyHeight() int { return m.height }

// bodyLines is a header line per section that has issues, then its rows. It
// also says which line holds the cursor.
func (m Model) bodyLines() (lines []string, cursorLine int) {
	layout := NewLayout(m.issues, m.rowWidth())
	var current state.Section
	for i, is := range m.issues {
		if sec := state.SectionOf(is); sec != current {
			current = sec
			lines = append(lines, m.sectionHeader(sec))
		}
		if i == m.cursor {
			cursorLine = len(lines)
		}
		lines = append(lines, layout.Row(is, i == m.cursor))
	}
	return lines, cursorLine
}

func (m Model) sectionHeader(sec state.Section) string {
	n := 0
	for _, is := range m.issues {
		if state.SectionOf(is) == sec {
			n++
		}
	}
	return paint(toneMuted, fmt.Sprintf("%s (%d)", sec, n))
}
