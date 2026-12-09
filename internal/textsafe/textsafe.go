// Package textsafe is the one place that decides which characters of a text
// that came from outside (GitHub, claude, config.toml, the user) must not
// reach a terminal, a log or a prompt.
package textsafe

import (
	"strings"
	"unicode"
)

// IsUnsafe reports whether r is dropped by Multiline and Line. It is true for:
//
//   - every control character (unicode.IsControl): C0 including ESC, DEL and
//     C1, and also newline and tab, which Multiline keeps and Line turns into
//     a space;
//   - U+061C ARABIC LETTER MARK, U+200E LEFT-TO-RIGHT MARK and U+200F
//     RIGHT-TO-LEFT MARK;
//   - U+202A–U+202E, the embedding and override characters (LRE, RLE, PDF,
//     LRO, RLO);
//   - U+2066–U+2069, the isolate characters (LRI, RLI, FSI, PDI).
//
// Callers that take a single-line value use it to reject newline and tab too.
func IsUnsafe(r rune) bool {
	switch {
	case unicode.IsControl(r):
		return true
	case r == 0x061C, r == 0x200E, r == 0x200F:
		return true
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

// Multiline drops the characters IsUnsafe reports, except that newline and
// tab stay.
func Multiline(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if IsUnsafe(r) {
			return -1
		}
		return r
	}, s)
}

// Line drops the characters IsUnsafe reports, and turns newline and tab into
// a space: the result is one line.
func Line(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		if IsUnsafe(r) {
			return -1
		}
		return r
	}, s)
}
