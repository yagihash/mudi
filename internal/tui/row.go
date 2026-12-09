package tui

import (
	"fmt"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
)

const (
	ellipsis = "…"
	empty    = "—"

	cursorMark = "▸"

	// Widths of the columns that have a fixed set of texts.
	sessionWidth = 13 // "◐ needs input"
	outcomeWidth = 11 // "Needs human"
	prWidth      = 10 // "1/2 merged"

	gap = 1 // spaces between columns
)

// cell is the text of a column and the tone it is shown in.
type cell struct {
	text string
	tone tone
}

// Layout is the widths of the columns of the list. The widths of the number
// and sub columns follow the longest text of the whole list, so the same
// column starts at the same place in every row, whatever the cursor or the
// number of digits.
type Layout struct {
	width  int // total width of a row
	numW   int
	subW   int
	titleW int
}

// NewLayout measures issues and gives the title the rest of width.
func NewLayout(issues []state.Issue, width int) Layout {
	l := Layout{width: width, subW: 3}
	for _, is := range issues {
		l.numW = max(l.numW, lipgloss.Width(numberText(is)))
		l.subW = max(l.subW, lipgloss.Width(subCell(is).text))
	}
	fixed := 1 + gap + l.numW + gap + // cursor, number
		gap + sessionWidth + gap + outcomeWidth + gap + prWidth + gap + l.subW
	l.titleW = max(width-fixed, 1)
	return l
}

// Row renders one issue as one line of exactly Layout's width at most.
func (l Layout) Row(is state.Issue, cursor bool) string {
	mark := " "
	if cursor {
		mark = paint(toneBusy, cursorMark)
	}
	plain := truncate(sanitize(is.Title), l.titleW)
	title := plain
	if cursor {
		title = lipgloss.NewStyle().Bold(true).Render(plain)
	}
	sp := strings.Repeat(" ", gap)
	line := mark + sp +
		pad(cell{text: numberText(is), tone: toneMuted}, l.numW) + sp +
		title + strings.Repeat(" ", max(l.titleW-lipgloss.Width(plain), 0)) + sp +
		pad(sessionCell(is), sessionWidth) + sp +
		pad(outcomeCell(is), outcomeWidth) + sp +
		pad(prCell(is), prWidth) + sp +
		pad(subCell(is), l.subW)
	if l.width > 0 {
		line = lipgloss.NewStyle().MaxWidth(l.width).Render(line)
	}
	return line
}

func numberText(is state.Issue) string { return fmt.Sprintf("#%d", is.Number) }

func sessionCell(is state.Issue) cell {
	var s state.Session = is.Session
	if s == nil {
		s = state.NotStarted()
	}
	switch s.Kind() {
	case state.KindRunning:
		return cell{"● running", toneBusy}
	case state.KindNeedsInput:
		return cell{"◐ needs input", toneNeedsInput}
	case state.KindQueued:
		return cell{"◌ queued", toneQueued}
	case state.KindEnded:
		return cell{"○ ended", toneMuted}
	}
	return cell{empty, toneMuted}
}

func outcomeCell(is state.Issue) cell {
	o, ok := state.OutcomeOf(is.Session)
	if !ok {
		return cell{empty, toneMuted}
	}
	switch o {
	case state.PRsOpened, state.Commented:
		return cell{o.String(), toneGood}
	}
	return cell{o.String(), toneAttention} // Needs human, Unclear, Failed
}

func prCell(is state.Issue) cell {
	merged, total := is.PRCounts()
	switch {
	case total == 0:
		return cell{empty, toneMuted}
	case merged == total:
		return cell{"merged", toneGood}
	case merged == 0:
		return cell{"open", toneBusy}
	}
	return cell{fmt.Sprintf("%d/%d merged", merged, total), toneBusy}
}

func subCell(is state.Issue) cell {
	closed, total := is.SubCounts()
	switch {
	case total == 0:
		return cell{empty, toneMuted}
	case closed == total:
		return cell{fmt.Sprintf("%d/%d", closed, total), toneGood}
	}
	return cell{fmt.Sprintf("%d/%d", closed, total), toneBusy}
}

// pad paints a cell and fills the rest of width with plain spaces, so a
// background color does not run into the padding.
func pad(c cell, width int) string {
	w := lipgloss.Width(c.text)
	if w > width {
		c.text = truncate(c.text, width)
		w = lipgloss.Width(c.text)
	}
	return paint(c.tone, c.text) + strings.Repeat(" ", max(width-w, 0))
}

// truncate cuts s to width display columns and marks the cut with "…". It
// measures every candidate as a whole with lipgloss.Width, because the width
// of a grapheme cluster (an emoji with U+FE0F, say) is not the sum of the
// widths of its runes.
func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	best := 0 // byte length of the longest prefix that fits with the ellipsis
	for i := range s {
		if lipgloss.Width(s[:i]+ellipsis) > width {
			break
		}
		best = i
	}
	out := s[:best] + ellipsis
	if lipgloss.Width(out) > width { // not even the ellipsis fits
		return ""
	}
	return out
}

// sanitize drops the control characters of a text that came from outside, so
// it can not move the cursor or recolor the terminal. A newline or a tab
// becomes a space: a row is one line.
func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}
