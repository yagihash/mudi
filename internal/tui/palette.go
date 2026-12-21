// Package tui is the Bubble Tea screen of mudi: the list of issues and the
// keys that move on it.
package tui

import (
	"image/color"

	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
)

// tone is the meaning of a color. One tone is one color and one color is one
// meaning; style is the only place that maps the one to the other.
type tone int

const (
	toneNone       tone = iota // no color
	toneBusy                   // working: running, PR open, sub-issues partly closed
	toneQueued                 // waiting for a slot
	toneAttention              // needs the user: needs input, Needs human, Unclear, Failed, Stopped
	toneNeedsInput             // needs input in a session cell: attention, inverted
	toneGood                   // merged, all sub-issues closed, PRs opened, commented
	toneMuted                  // finished, rejected, or nothing to show
	toneFaint                  // a rule: there to be seen only a little
)

var (
	colorBlue      color.Color = lipgloss.Color("39")
	colorLightBlue color.Color = lipgloss.Color("111")
	colorYellow    color.Color = lipgloss.Color("220")
	colorGreen     color.Color = lipgloss.Color("42")
	colorGray      color.Color = lipgloss.Color("244")
	colorWhite     color.Color = lipgloss.Color("255")
	colorFaint     color.Color = lipgloss.Color("238")
	colorBlack     color.Color = lipgloss.Color("0")

	// The background of the selected row: calm, and no tone's color.
	colorSelected color.Color = lipgloss.Color("#2e3a4d")
)

// The ink of Markdown (G16): the lavender of the text, the pink of a heading,
// a number, a bullet and a quote bar, the violet of a link, the pale violet of
// a number badge, and the red of an inline `code`. Only markdown.go uses these,
// and no state is shown in them, so a pink, a lavender, a violet or a red on
// the screen is never a status.
var (
	inkBody         color.Color = lipgloss.Color("#c8b8ec") // the text of a paragraph, a list item and a table cell
	inkPink         color.Color = lipgloss.Color("212")     // h2, numbers, top-level bullets, quote bars, code tags
	inkPinkDim      color.Color = lipgloss.Color("96")      // the line under h2, nested bullets, the rule line
	inkPinkLight    color.Color = lipgloss.Color("218")     // h3
	inkLink         color.Color = lipgloss.Color("#a98bff") // links, issue references, the alt of an image
	inkNumberText   color.Color = lipgloss.Color("#e6dcff") // the number on a badge (a plan's ordered list)
	inkNumberGround color.Color = lipgloss.Color("#3d3157") // the ground of a number badge
	inkH1Ground     color.Color = lipgloss.Color("#3a1f38") // the band of h1
	inkH1Text       color.Color = lipgloss.Color("#ffd7f0") // the text of h1
	inkTableHead    color.Color = lipgloss.Color("#4a2a40") // the ground of a table header
	inkTableRow     color.Color = lipgloss.Color("#21252e") // the ground of every second table row
	inkCodeFg       color.Color = lipgloss.Color("210")     // an inline `code`
	inkCodeGround   color.Color = lipgloss.Color("#2e2430") // the shade behind an inline `code`
	inkCodeBlock    color.Color = lipgloss.Color("#232731") // the ground of a fenced code block
)

// headerColors is the color of a section header: the name in the strong one,
// the count and the rule in the faint one. They are used by headers only.
//
// A header is an exception to "one color, one meaning": its color names the
// section. In progress is blue and Done is green because the user chose them
// so, and they happen to be the same as the colors of the busy and good
// tones, as intended. Purple (In review) and tan (On hold) are used by
// headers only.
func headerColors(sec state.Section) (strong, faint color.Color) {
	switch sec {
	case state.InReview:
		return lipgloss.Color("141"), lipgloss.Color("97")
	case state.OnHold:
		return lipgloss.Color("180"), lipgloss.Color("137")
	case state.InProgress:
		return colorBlue, lipgloss.Color("31")
	case state.Done:
		return colorGreen, lipgloss.Color("29")
	}
	return lipgloss.Color("252"), lipgloss.Color("243") // Not started
}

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
	case toneFaint:
		return s.Foreground(colorFaint)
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

// paintOn renders text in the style of a tone; on is the selected row, which
// puts its background under every cell (a tone that has a background keeps it).
func paintOn(t tone, text string, on bool) string {
	if !on {
		return paint(t, text)
	}
	if text == "" {
		return text
	}
	s := style(t)
	if t != toneNeedsInput {
		s = s.Background(colorSelected)
	}
	return s.Render(text)
}

// The ink of code: what a fenced code block with a known language is colored
// in. They are pinks of the Markdown ink, and the gray of a comment.
var (
	inkKeyword color.Color = lipgloss.Color("206") // a keyword, bold
	inkString  color.Color = lipgloss.Color("216") // a string
	inkNumber  color.Color = lipgloss.Color("183") // a number
	inkComment color.Color = lipgloss.Color("245") // a comment, italic
	inkFunc    color.Color = lipgloss.Color("225") // the name of a function
)

// codeInkStyle returns the style of an ink in a code block; no style changes
// the width of a text.
func codeInkStyle(k codeInk) lipgloss.Style {
	s := lipgloss.NewStyle()
	switch k {
	case inkKeywordTok:
		return s.Foreground(inkKeyword).Bold(true)
	case inkStringTok:
		return s.Foreground(inkString)
	case inkNumberTok:
		return s.Foreground(inkNumber)
	case inkCommentTok:
		return s.Foreground(inkComment).Italic(true)
	case inkFuncTok:
		return s.Foreground(inkFunc)
	}
	return s
}
