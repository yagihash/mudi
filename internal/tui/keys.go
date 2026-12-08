package tui

import tea "github.com/charmbracelet/bubbletea"

// action is something a key press asks the model to do. Keys are mapped to
// actions in one place so that new bindings (for example selecting an issue)
// only need an entry in keyMap and a case in Update.
type action int

const (
	actNone action = iota
	actQuit
	actUp
	actDown
	actPageUp
	actPageDown
	actTop
	actBottom
	actOpen
	actBack
	actReload
	actStart
)

var keyMap = map[string]action{
	"q":      actQuit,
	"ctrl+c": actQuit,
	"up":     actUp,
	"k":      actUp,
	"down":   actDown,
	"j":      actDown,
	"pgup":   actPageUp,
	"ctrl+b": actPageUp,
	"pgdown": actPageDown,
	"ctrl+f": actPageDown,
	"home":   actTop,
	"g":      actTop,
	"end":    actBottom,
	"G":      actBottom,
	"enter":  actOpen,
	"esc":    actBack,
	"h":      actBack,
	"r":      actReload,
	"s":      actStart,
}

func actionFor(msg tea.KeyMsg) action { return keyMap[msg.String()] }
