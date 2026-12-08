package tui

import "strings"

// clean makes text from GitHub safe to write to the terminal by dropping
// control characters (C0, DEL and C1, which includes ESC and so any escape
// sequence introducer). Tabs become spaces. With multiline, "\n" is kept as a
// line separator and "\r\n" is folded into it; otherwise CR and LF become
// spaces too.
func clean(s string, multiline bool) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			if multiline {
				return r
			}
			return ' '
		case r == '\r', r == '\t':
			return ' '
		case r < 0x20, r >= 0x7f && r <= 0x9f:
			return -1
		}
		return r
	}, s)
}

// cleanLine is clean for single-line text such as titles and labels.
func cleanLine(s string) string { return clean(s, false) }

// cleanBody is clean for multi-line text such as an issue body.
func cleanBody(s string) string { return clean(s, true) }
