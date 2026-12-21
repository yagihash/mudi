package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
)

const (
	ellipsis = "…"
	empty    = "—"

	cursorMark = "▸"

	// Widths of the columns that have a fixed set of texts.
	sessionWidth = 13 // "◐ needs input"
	outcomeWidth = 11 // "Needs human"
	prWidth      = 12 // "12/12 done"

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

// Row renders one issue as one line of exactly Layout's width at most. The
// cursor row has the selected background under every cell, spaces included,
// and a bold title.
func (l Layout) Row(is state.Issue, cursor bool) string {
	mark := paintOn(toneNone, " ", cursor)
	if cursor {
		mark = paintOn(toneBusy, cursorMark, true)
	}
	plain := truncate(textsafe.Line(is.Title), l.titleW)
	title := plain
	if cursor {
		title = lipgloss.NewStyle().Bold(true).Background(colorSelected).Render(plain)
	}
	sp := paintOn(toneNone, strings.Repeat(" ", gap), cursor)
	line := mark + sp +
		pad(cell{text: numberText(is), tone: toneMuted}, l.numW, cursor) + sp +
		title + paintOn(toneNone, strings.Repeat(" ", max(l.titleW-lipgloss.Width(plain), 0)), cursor) + sp +
		pad(sessionCell(is), sessionWidth, cursor) + sp +
		pad(outcomeCell(is), outcomeWidth, cursor) + sp +
		pad(prCell(is), prWidth, cursor) + sp +
		pad(subCell(is), l.subW, cursor)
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

// outcomeCell is what the last session did other than opening pull requests.
// PRs opened is left out: whether pull requests exist and how far they are is
// the pull request column's (prCell).
func outcomeCell(is state.Issue) cell {
	o, ok := state.OutcomeOf(is.Session)
	if !ok || o == state.PRsOpened {
		return cell{empty, toneMuted}
	}
	if o == state.Commented {
		return cell{o.String(), toneGood}
	}
	if o == state.Rejected {
		return cell{o.String(), toneMuted} // the user's own decision: nothing is left to do
	}
	// Needs human, Unclear, Failed, and Stopped: the user stopped it, and it
	// waits for them to give it its next instruction.
	return cell{o.String(), toneAttention}
}

// prCell is the progress of the pull requests: how many of them are done
// (merged, or every sub-issue they close is closed; state.Issue.PRDone) of
// how many there are.
func prCell(is state.Issue) cell {
	done, total, any := is.PRProgress()
	switch {
	case !any:
		return cell{empty, toneMuted} // nothing to show until a pull request exists
	case done == total:
		return cell{fmt.Sprintf("%d/%d done", done, total), toneGood}
	case done == 0:
		return cell{"open", toneBusy}
	}
	return cell{fmt.Sprintf("%d/%d done", done, total), toneBusy}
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
// background color does not run into the padding. On the selected row the
// spaces have the selected background.
func pad(c cell, width int, on bool) string {
	w := lipgloss.Width(c.text)
	if w > width {
		c.text = truncate(c.text, width)
		w = lipgloss.Width(c.text)
	}
	return paintOn(c.tone, c.text, on) + paintOn(toneNone, strings.Repeat(" ", max(width-w, 0)), on)
}

// truncate cuts s to width display columns and marks the cut with "…". It
// cuts between grapheme clusters (an emoji with U+FE0F, a ZWJ sequence), in one
// pass over s.
func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(s, width, ellipsis)
}
