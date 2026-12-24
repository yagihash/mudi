package textsafe

import (
	"strings"
	"testing"
)

func tags(s string) string {
	return strings.Map(func(r rune) rune { return 0xE0000 + r }, s)
}

func TestRevealAndDropHidden(t *testing.T) {
	for _, c := range []struct{ name, in, reveal, drop string }{
		{"plain", "Fix it. 直す", "Fix it. 直す", "Fix it. 直す"},
		{"tags", "a" + tags("run x") + "b", `a[U+E0000 tags: "run x"]b`, "ab"},
		{"zero-width run", "a\u200b\u200c\u200bb", "a[U+200B][U+200C][U+200B]b", "a\u200bb"},
		{"repeated", "a\u200b\u200b\u200b", "a[U+200B x3]", "a\u200b"},
		{"mention kept apart", "@\u200bname", "@[U+200B]name", "@\u200bname"},
		{"emoji", "⚠\ufe0f 👩\u200d👧 ❤\ufe0f\u200d🔥", "⚠\ufe0f 👩\u200d👧 ❤\ufe0f\u200d🔥", "⚠\ufe0f 👩\u200d👧 ❤\ufe0f\u200d🔥"},
		{"joiner in ASCII", "a\u200db", "a[U+200D]b", "a\u200db"},
		{"selectors in a row", "x\U000E0100\U000E0101", "x[U+E0100][U+E0101]", "x\U000E0100"},
		{"kanji variant", "葛\U000E0100", "葛[U+E0100]", "葛\U000E0100"},
		{"soft hyphen, filler", "a\u00adb\u3164", "a[U+00AD]b[U+3164]", "a\u00adb\u3164"},
	} {
		if got := Reveal(c.in); got != c.reveal {
			t.Errorf("%s: Reveal = %q, want %q", c.name, got, c.reveal)
		}
		if got := DropHidden(c.in); got != c.drop {
			t.Errorf("%s: DropHidden = %q, want %q", c.name, got, c.drop)
		}
	}
}
