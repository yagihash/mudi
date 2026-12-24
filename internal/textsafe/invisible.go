package textsafe

import (
	"fmt"
	"strings"
	"unicode"
)

// The characters below are not dropped by Multiline and Line, since some have
// a use (an emoji made of several, a word that must not break). They show
// nothing on a screen, and a model still reads them, so they can carry a text
// the user does not see: Reveal shows them, and DropHidden takes them out of
// what mudi writes.

// isInvisible reports whether r shows nothing by itself: the format
// characters (the zero-width ones, the soft hyphen, the Tags block), the
// variation selectors, the fillers that Unicode gives no width, and the code
// points it keeps for more of these.
func isInvisible(r rune) bool {
	switch {
	case r < 0x80:
		return false
	case unicode.Is(unicode.Cf, r), unicode.Is(unicode.Variation_Selector, r),
		unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r):
		return true
	}
	return r >= 0xE0000 && r <= 0xE0FFF
}

// isEmojiSelector is the choice between the text and the emoji look of the
// character before it.
func isEmojiSelector(r rune) bool { return r == 0xFE0E || r == 0xFE0F }

// isJoiner is ZERO WIDTH NON-JOINER and ZERO WIDTH JOINER, which emoji and
// several scripts are written with.
func isJoiner(r rune) bool { return r == 0x200C || r == 0x200D }

// inUse reports whether the invisible rs[i] does what it is there for: an
// emoji selector right after a visible character, or a joiner between two
// characters outside ASCII.
func inUse(rs []rune, i int) bool {
	if i == 0 {
		return false
	}
	prev := rs[i-1]
	if isEmojiSelector(rs[i]) {
		return !isInvisible(prev) && !unicode.IsSpace(prev)
	}
	if !isJoiner(rs[i]) || i+1 == len(rs) {
		return false
	}
	return prev >= 0x80 && (!isInvisible(prev) || isEmojiSelector(prev)) && rs[i+1] >= 0x80 && !isInvisible(rs[i+1])
}

// Reveal is s with each invisible character written out, "[U+200B]", and a
// run of the Tags block, which spells ASCII, with what it says:
// `[U+E0000 tags: "text"]`. The parts of an emoji stay. A text without hidden
// characters comes back as it is.
func Reveal(s string) string {
	if strings.IndexFunc(s, isInvisible) < 0 {
		return s
	}
	rs := []rune(s)
	var b strings.Builder
	for i := 0; i < len(rs); {
		r := rs[i]
		if !isInvisible(r) || inUse(rs, i) {
			b.WriteRune(r)
			i++
			continue
		}
		if isTag(r) {
			var said strings.Builder
			for ; i < len(rs) && isTag(rs[i]); i++ {
				said.WriteRune(rs[i] - 0xE0000)
			}
			fmt.Fprintf(&b, "[U+E0000 tags: %q]", said.String())
			continue
		}
		n := 1
		for i+n < len(rs) && rs[i+n] == r {
			n++
		}
		if n == 1 {
			fmt.Fprintf(&b, "[U+%04X]", r)
		} else {
			fmt.Fprintf(&b, "[U+%04X x%d]", r, n)
		}
		i += n
	}
	return b.String()
}

// isTag is a tag character that stands for a printable ASCII one.
func isTag(r rune) bool { return r >= 0xE0020 && r <= 0xE007E }

// DropHidden is s without the invisible characters that can carry a text: the
// Tags block, and every invisible one that follows another. A single one after
// a visible character stays: a zero-width space keeps "@name" from being a
// mention on GitHub, and a kanji has a selector for its variant.
func DropHidden(s string) string {
	if strings.IndexFunc(s, isInvisible) < 0 {
		return s
	}
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		if isInvisible(r) && !inUse(rs, i) {
			if r >= 0xE0000 && r <= 0xE00FF || (i > 0 && isInvisible(rs[i-1])) {
				continue
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}
