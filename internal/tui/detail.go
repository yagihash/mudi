package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/yagihash/mudi/internal/textsafe"

	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/sessionlog"
	"github.com/yagihash/mudi/internal/state"
)

// Tab is a tab of the right side.
type Tab int

const (
	TabLog  Tab = iota // the Session log, the default
	TabBody            // the body of the issue
)

// next is the tab after t; there are two, so tab toggles.
func (t Tab) next() Tab {
	if t == TabLog {
		return TabBody
	}
	return TabLog
}

const (
	separator = " │ "
	// minSplitWidth is the narrowest terminal that shows the right side. Below
	// it the list gets the whole width: two cramped columns help nobody.
	minSplitWidth = 100
	minRightWidth = 40
)

// split returns the widths of the list and of the right side. The right side
// is two fifths of the terminal, but never narrower than minRightWidth; the
// list gets the rest. rightW is 0 when the terminal is too narrow for both.
func (m Model) split() (leftW, rightW int) {
	w := m.rowWidth()
	if w < minSplitWidth {
		return w, 0
	}
	rightW = max(w*2/5, minRightWidth)
	return w - lipgloss.Width(separator) - rightW, rightW
}

// selected is the issue under the cursor.
func (m Model) selected() (state.Issue, bool) {
	if m.cursor < len(m.issues) {
		return m.issues[m.cursor], true
	}
	return state.Issue{}, false
}

// refreshLog reads the Session log of the selected issue. It is read again
// whenever the selection changes or the issues are read again.
func (m Model) refreshLog() Model {
	m.log = nil
	is, ok := m.selected()
	if !ok || m.opts.Log == nil {
		return m
	}
	// A log that can not be read is shown as empty: the list already says
	// when a record is broken, and the log is only a view.
	m.log, _ = m.opts.Log(is)
	return m
}

func (m Model) now() time.Time {
	if m.opts.Now != nil {
		return m.opts.Now()
	}
	return time.Now()
}

// joinColumns puts the list lines and the right side lines side by side.
func joinColumns(left []string, leftW int, right []string) []string {
	n := max(len(left), len(right))
	out := make([]string, n)
	for i := range out {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		out[i] = l + strings.Repeat(" ", max(leftW-lipgloss.Width(l), 0)) + paint(toneMuted, separator) + r
	}
	return out
}

// rightLines is the right side: the title, the pull requests, the tabs and
// the content of the tab, as lines of at most w columns. With h > 0 it is cut
// to h lines.
func (m Model) rightLines(w, h int) []string {
	is, ok := m.selected()
	if !ok {
		return nil
	}
	var lines []string
	for _, l := range wrap(fmt.Sprintf("#%d %s", is.Number, textsafe.Line(is.Title)), w) {
		lines = append(lines, lipgloss.NewStyle().Bold(true).Render(l))
	}
	for _, pr := range is.PRs() {
		lines = append(lines, prLine(pr, w))
	}
	lines = append(lines, m.tabLine())
	room := 1 << 20
	if h > 0 {
		room = h - len(lines)
	}
	if m.tab == TabBody {
		lines = append(lines, bodyView(is.Body, w, room)...)
	} else {
		lines = append(lines, m.logView(is, w, room)...)
	}
	if h > 0 && len(lines) > h {
		lines = lines[:h]
	}
	for i, l := range lines {
		lines[i] = lipgloss.NewStyle().MaxWidth(w).Render(l)
	}
	return lines
}

func (m Model) tabLine() string {
	label := func(t Tab, name string) string {
		if m.tab == t {
			return lipgloss.NewStyle().Bold(true).Render(name)
		}
		return paint(toneMuted, name)
	}
	return label(TabLog, "Session log") + "  " + label(TabBody, "Body")
}

// prLine is "repo#number" as an OSC 8 link to the pull request: blue when it
// is open, green when merged, gray when closed. The owner is left out: the
// owner is almost always the same as the management repository's.
func prLine(pr state.PR, w int) string {
	tn := toneBusy
	switch pr.State {
	case state.PRMerged:
		tn = toneGood
	case state.PRClosed:
		tn = toneMuted
	}
	text := truncate(textsafe.Line(prLabel(pr.URL)), w)
	return paint(tn, "\x1b]8;;"+pr.URL+"\x1b\\"+text+"\x1b]8;;\x1b\\")
}

// prLabel is "repo#number" of https://github.com/owner/repo/pull/number.
// The URL was checked at the boundary to be on github.com; any other shape
// is shown as its path.
func prLabel(url string) string {
	path := strings.TrimPrefix(url, "https://github.com/")
	parts := strings.Split(path, "/")
	if len(parts) >= 4 && parts[2] == "pull" {
		if n, err := strconv.Atoi(parts[3]); err == nil && n > 0 {
			return fmt.Sprintf("%s#%d", parts[1], n)
		}
	}
	return path
}

// bodyView is the body of the issue wrapped to w columns, from the top, cut
// to room lines. It is plain text: no Markdown is rendered.
func bodyView(body string, w, room int) []string {
	if strings.TrimSpace(body) == "" {
		return []string{paint(toneMuted, "No description.")}
	}
	lines := wrap(strings.TrimSpace(body), w)
	if len(lines) > room {
		lines = lines[:max(room, 0)]
	}
	return lines
}

// logView is the state of the session on one line, then the Session log, the
// newest lines at the bottom: what does not fit is cut from the top. A session
// that waits for an answer ends it with a box that is always in view.
func (m Model) logView(is state.Issue, w, room int) []string {
	var box []string
	if _, ok := state.Question(is.Session); ok {
		box = strings.Split(lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).BorderForeground(colorYellow).
			Foreground(colorYellow).Width(w).
			Render("Claude is waiting for your answer. Press enter to answer."), "\n")
	}
	started := m.now()
	for _, e := range m.log {
		if !e.At.IsZero() {
			started = e.At
			break
		}
	}
	var s state.Session = is.Session
	if s == nil {
		s = state.NotStarted()
	}
	lines := []string{paint(toneMuted, sessionlog.Status(s, started, m.now()))}

	var entries []string
	if len(m.log) == 0 {
		entries = []string{paint(toneMuted, "The session log is empty.")}
	}
	for _, e := range m.log {
		entries = append(entries, entryLines(e, w)...)
	}
	keep := max(room-len(lines)-len(box), 0)
	if len(entries) > keep {
		entries = entries[len(entries)-keep:]
	}
	return append(append(lines, entries...), box...)
}

// logPrefixWidth is the width of "15:04 think ".
const logPrefixWidth = len("15:04 think ")

// entryLines is one log entry: time, kind and text, with the text wrapped
// under itself.
func entryLines(e sessionlog.Entry, w int) []string {
	at := "--:--"
	if !e.At.IsZero() {
		at = e.At.Local().Format("15:04")
	}
	kind := fmt.Sprintf("%-5s", e.Kind)
	prefix := paint(toneMuted, at) + " " + paint(kindTone(e.Kind), kind) + " "
	indent := strings.Repeat(" ", logPrefixWidth)
	var out []string
	for i, l := range wrap(textsafe.Line(e.Text), max(w-logPrefixWidth, 1)) {
		if i == 0 {
			out = append(out, prefix+l)
		} else {
			out = append(out, indent+l)
		}
	}
	if len(out) == 0 {
		out = []string{prefix}
	}
	return out
}

func kindTone(k sessionlog.Kind) tone {
	switch k {
	case sessionlog.Ask, sessionlog.End:
		return toneAttention
	case sessionlog.Done:
		return toneGood
	case sessionlog.Wait:
		return toneQueued
	case sessionlog.You:
		return toneBusy
	case sessionlog.Read, sessionlog.Think:
		return toneMuted
	}
	return toneNone
}

// wrap breaks text into lines of at most w columns, keeping its own line
// breaks. A word longer than a line is broken.
func wrap(text string, w int) []string {
	out := strings.Split(lipgloss.NewStyle().Width(max(w, 1)).Render(text), "\n")
	for i, l := range out {
		out[i] = strings.TrimRight(l, " ")
	}
	return out
}
