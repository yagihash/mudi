package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/sessionlog"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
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
	// minLeftWidth is the narrowest list: the list's width at minSplitWidth.
	// The fixed columns of a row take about 50 cells, so a narrower list clips
	// the rightmost column and leaves the title a cell or two. 3 is the display
	// width of separator.
	minLeftWidth = minSplitWidth - 3 - minRightWidth

	// defaultRightPct is the share of the terminal the right side starts with,
	// in percent, and splitStepPct is what < and > move the border by.
	defaultRightPct = 50
	splitStepPct    = 5
)

// rightPct is the share of the terminal the right side asks for, in percent.
// The model keeps it, not a width, so the border stays at the same place
// relative to the terminal when its size changes.
func (m Model) rightPct() int {
	if m.splitPct == 0 {
		return defaultRightPct
	}
	return m.splitPct
}

// split returns the widths of the list and of the right side. The right side
// is rightPct of the terminal, but the list keeps at least minLeftWidth and
// the right side at least minRightWidth; the list gets the rest. rightW is 0
// when the terminal is too narrow for both.
func (m Model) split() (leftW, rightW int) {
	w := m.rowWidth()
	sepW := lipgloss.Width(separator)
	if w < minSplitWidth {
		return w, 0
	}
	rightW = max(min(w*m.rightPct()/100, w-sepW-minLeftWidth), minRightWidth)
	return w - sepW - rightW, rightW
}

// moveSplit moves the border by delta percent of the terminal: a positive
// delta widens the right side. It moves from the share split shows, which a
// narrow terminal may have cut, and keeps the share within what the current
// width can show, so a key pressed at a limit is not stored up for later. A
// key that asks to go further past a limit changes nothing, so a share chosen
// on a wider terminal survives it. It does nothing while the right side is
// hidden.
func (m Model) moveSplit(delta int) Model {
	w := m.rowWidth()
	if w < minSplitWidth {
		return m
	}
	ceilPct := func(cols int) int { return (cols*100 + w - 1) / w }
	lo := ceilPct(minRightWidth)                                     // the smallest share that gives minRightWidth
	hi := max(ceilPct(w-lipgloss.Width(separator)-minLeftWidth), lo) // the smallest that reaches the list's minimum; split cuts it to the column
	cur := m.rightPct()
	if (delta > 0 && cur >= hi) || (delta < 0 && cur <= lo) {
		return m
	}
	cur = min(max(cur, lo), hi)
	m.splitPct = min(max(cur+delta, lo), hi)
	return m
}

// selected is the issue under the cursor.
func (m Model) selected() (state.Issue, bool) {
	if m.cursor < len(m.issues) {
		return m.issues[m.cursor], true
	}
	return state.Issue{}, false
}

// refreshLog is the command that reads the Session log of the selected issue.
// It runs when the selection changes and after each read of the issues, off the
// update loop: the log is a file read. The log of another issue is dropped at
// once, the one of the same issue stays until the new one arrives.
func (m Model) refreshLog() (Model, tea.Cmd) {
	is, ok := m.selected()
	if !ok || m.opts.Log == nil {
		m.log, m.logOf = nil, 0
		return m, nil
	}
	if m.logOf != is.Number {
		m.log, m.logOf = nil, is.Number
	}
	read := m.opts.Log
	return m, func() tea.Msg {
		// A log that can not be read is shown as empty: the list already says
		// when a record is broken, and the log is only a view.
		entries, _ := read(is)
		return logMsg{number: is.Number, entries: entries}
	}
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
// the content of the tab, as lines of at most w columns. When limited it is cut
// to h lines; the box of a session that waits for an answer is set aside first,
// so it stays in view however long the title and the pull requests are.
func (m Model) rightLines(w, h int, limited bool) []string {
	is, ok := m.selected()
	if !ok {
		return nil
	}
	var box []string
	if m.tab == TabLog {
		box = answerBox(is, w)
	}
	var head []string
	for _, l := range wrap(fmt.Sprintf("#%d %s", is.Number, textsafe.Line(is.Title)), w) {
		head = append(head, lipgloss.NewStyle().Bold(true).Render(l))
	}
	if wf := waitingForLines(is, w); wf != nil {
		head = append(head, "")
		head = append(head, wf...)
	}
	if prs := prLines(is, w); prs != nil {
		head = append(head, "")
		head = append(head, prs...)
	}
	if un := untrackedLines(is, w); un != nil {
		head = append(head, "")
		head = append(head, un...)
	}
	head = append(head, "")
	head = append(head, m.tabLines(w)...)
	room := 1 << 20
	if limited {
		box = box[:min(len(box), h)]
		avail := h - len(box)
		head = head[:min(len(head), avail)]
		room = avail - len(head)
	}
	lines := head
	if m.tab == TabBody {
		lines = append(lines, bodyView(is.Body, w, room)...)
	} else {
		lines = append(lines, m.logView(is, w, room)...)
	}
	lines = append(lines, box...)
	for i, l := range lines {
		lines[i] = lipgloss.NewStyle().MaxWidth(w).Render(l)
	}
	return lines
}

// answerBox is the box that says Claude waits for an answer; nil when it does not.
func answerBox(is state.Issue, w int) []string {
	if _, ok := state.Question(is.Session); !ok {
		return nil
	}
	return strings.Split(lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).BorderForeground(colorYellow).
		Foreground(colorYellow).Width(w).
		Render(waitingText(is)), "\n")
}

func waitingText(is state.Issue) string {
	if state.PlanActions(is) {
		return "Claude is waiting on its plan. Press enter to review it."
	}
	return "Claude is waiting for your answer. Press enter to answer."
}

// waitingForLines is what the ended session of is said it waits for
// (state.WaitingFor): a heading, then the text wrapped to w columns and
// indented like the pull requests. nil when it said nothing.
func waitingForLines(is state.Issue, w int) []string {
	if is.Session == nil {
		return nil
	}
	text := textsafe.Line(state.WaitingFor(is.Session))
	if strings.TrimSpace(text) == "" {
		return nil
	}
	const indent = "  "
	out := []string{paint(toneMuted, "Waiting for")}
	for _, l := range wrap(text, max(w-len(indent), 1)) {
		out = append(out, indent+l)
	}
	return out
}

// untrackedShown is how many pull requests untrackedLines names.
const untrackedShown = 5

// untrackedLines says why an issue without any pull request in the list is
// in review: its session reported pull requests that no sub-issue leads to
// (state.UntrackedPRs), so mudi can not tell when they are merged. The URLs
// are what claude wrote, so they are shown as text, not as links. nil when
// there are none.
func untrackedLines(is state.Issue, w int) []string {
	urls := state.UntrackedPRs(is)
	if len(urls) == 0 {
		return nil
	}
	const indent = "  "
	out := []string{paint(toneAttention, "Pull requests without a sub-issue")}
	for _, l := range wrap("mudi can not follow them: link each to a sub-issue (enter asks Claude), or close the issue when they are merged.", max(w-len(indent), 1)) {
		out = append(out, indent+paint(toneMuted, l))
	}
	for i, u := range urls {
		if i == untrackedShown {
			out = append(out, indent+paint(toneMuted, fmt.Sprintf("and %d more", len(urls)-untrackedShown)))
			break
		}
		out = append(out, indent+truncate(textsafe.Line(u), max(w-len(indent), 0)))
	}
	return out
}

// tabLines is the tabs and the rule under them, w columns wide. The rule is
// the border between the tabs and their content: bright under the current tab,
// faint under the rest.
func (m Model) tabLines(w int) []string {
	const gap = "   "
	names := []struct {
		t    Tab
		name string
	}{{TabLog, "Session log"}, {TabBody, "Body"}}
	var tabs, rule strings.Builder
	used := 0
	for i, n := range names {
		if i > 0 {
			tabs.WriteString(gap)
			used += len(gap)
			rule.WriteString(paint(toneFaint, strings.Repeat("━", len(gap))))
		}
		width := lipgloss.Width(n.name)
		if m.tab == n.t {
			tabs.WriteString(lipgloss.NewStyle().Bold(true).Foreground(colorWhite).Render(n.name))
			rule.WriteString(lipgloss.NewStyle().Foreground(colorWhite).Render(strings.Repeat("━", width)))
		} else {
			tabs.WriteString(paint(toneMuted, n.name))
			rule.WriteString(paint(toneFaint, strings.Repeat("━", width)))
		}
		used += width
	}
	if w > used {
		rule.WriteString(paint(toneFaint, strings.Repeat("━", w-used)))
	}
	return []string{tabs.String(), rule.String()}
}

// prLines is the section of the pull requests of is: a heading, then one line
// each with the state, the link and the title, in columns. An unmerged pull
// request whose sub-issues are all closed (state.Issue.PRDone) keeps its state
// and has "sub-issue closed" before its title, which is why the list counts it
// as done. nil when there are none.
func prLines(is state.Issue, w int) []string {
	prs := is.PRs()
	if len(prs) == 0 {
		return nil
	}
	const indent, gap = "  ", "  "
	labels := make([]string, len(prs))
	refW := 0
	for i, pr := range prs {
		labels[i] = textsafe.Line(prLabel(pr.URL))
		refW = max(refW, lipgloss.Width(labels[i]))
	}
	out := []string{paint(toneMuted, "Pull requests")}
	for i, pr := range prs {
		mark, tn := "○ open", toneBusy
		switch pr.State {
		case state.PRMerged:
			mark, tn = "✓ merged", toneGood
		case state.PRClosed:
			mark, tn = "× closed", toneMuted
		}
		mark += strings.Repeat(" ", max(prMarkWidth-lipgloss.Width(mark), 0))
		ref := truncate(labels[i], max(w-len(indent)-prMarkWidth-len(gap), 0))
		link := "\x1b]8;;" + pr.URL + "\x1b\\" + style(tn).Underline(true).Render(ref) + "\x1b]8;;\x1b\\"
		line := indent + paint(tn, mark) + gap + link
		room := w - len(indent) - prMarkWidth - len(gap) - refW - len(gap)
		title := pr.Title
		if pr.State != state.PRMerged && is.PRDone(pr) {
			if title == "" {
				title = subClosedNote
			} else {
				title = subClosedNote + " · " + title
			}
		}
		if title != "" && room > 0 {
			line += strings.Repeat(" ", refW-lipgloss.Width(ref)) + gap + paint(toneMuted, truncate(title, room))
		}
		out = append(out, line)
	}
	return out
}

// subClosedNote is put before the title of an unmerged pull request whose
// sub-issues are all closed.
const subClosedNote = "sub-issue closed"

// prMarkWidth is the width of the widest mark, "✓ merged".
const prMarkWidth = 8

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

// bodyView is the body of the issue as Markdown laid out for w columns, from
// the top, cut to room lines. Numbers of ordered lists are pink.
func bodyView(body string, w, room int) []string {
	if strings.TrimSpace(body) == "" {
		return []string{paint(toneMuted, "No description.")}
	}
	lines := renderMarkdown(strings.TrimSpace(body), w, numbersInk)
	if len(lines) > room {
		lines = lines[:max(room, 0)]
	}
	return lines
}

// logView is the state of the session on one line, then the Session log, the
// newest lines at the bottom: what does not fit in room is cut from the top.
func (m Model) logView(is state.Issue, w, room int) []string {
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

	keep := max(room-len(lines), 0)
	entries := logTail(m.log, w, keep)
	if len(m.log) == 0 {
		entries = []string{paint(toneMuted, "The session log is empty.")}
	}
	if len(entries) > keep {
		entries = entries[len(entries)-keep:]
	}
	return append(lines, entries...)[:min(len(lines)+len(entries), max(room, 0))]
}

// logTail is the end of the log laid out for w columns: its newest entries,
// whole, as many as it takes to fill keep lines (all of them when the log is
// shorter). The screen is drawn again for every key and every read, and a log
// grows for as long as its session lives, so only the entries that can be
// seen are laid out: a frame costs what it shows, not what the log holds.
func logTail(log []sessionlog.Entry, w, keep int) []string {
	first, n := len(log), 0
	var laid [][]string // the lines of log[first:], newest entry first
	for first > 0 && n < keep {
		first--
		ls := entryLines(log[first], w)
		laid = append(laid, ls)
		n += len(ls)
	}
	out := make([]string, 0, n)
	for i := len(laid) - 1; i >= 0; i-- {
		out = append(out, laid[i]...)
	}
	return out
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
