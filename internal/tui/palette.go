// Package tui is the Bubble Tea screen of mudi: the list of issues and the
// keys that move on it.
package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// tone is the meaning of a color. One tone is one color and one color is one
// meaning; style is the only place that maps the one to the other.
type tone int

const (
	toneNone       tone = iota // no color
	toneBusy                   // working: running, PR open, sub-issues partly closed
	toneQueued                 // waiting for a slot
	toneAttention              // needs the user: needs input, Needs human, Unclear, Failed
	toneNeedsInput             // needs input in a session cell: attention, inverted
	toneGood                   // merged, all sub-issues closed, PRs opened, commented
	toneMuted                  // finished, rejected, or nothing to show
)

var (
	colorBlue      color.Color = lipgloss.Color("39")
	colorLightBlue color.Color = lipgloss.Color("111")
	colorYellow    color.Color = lipgloss.Color("220")
	colorGreen     color.Color = lipgloss.Color("42")
	colorGray      color.Color = lipgloss.Color("244")
	colorBlack     color.Color = lipgloss.Color("0")
)

// style returns the style of a tone. No style changes the width of a text.
func style(t tone) lipgloss.Style {
	s := lipgloss.NewStyle()
	switch t {
	case toneBusy:
		return s.Foreground(colorBlue)
	case toneQueued:
		return s.Foreground(colorLightBlue)
	case toneAttention:
		return s.Foreground(colorYellow)
	case toneNeedsInput:
		return s.Foreground(colorBlack).Background(colorYellow)
	case toneGood:
		return s.Foreground(colorGreen)
	case toneMuted:
		return s.Foreground(colorGray)
	}
	return s
}

// paint renders text in the style of a tone.
func paint(t tone, text string) string {
	if text == "" || t == toneNone {
		return text
	}
	return style(t).Render(text)
}
