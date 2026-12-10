package textsafe

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMultilineAndLine(t *testing.T) {
	tests := []struct {
		name, in, multi, line string
	}{
		{"plain Japanese", "日本語のタイトル", "日本語のタイトル", "日本語のタイトル"},
		{"ESC", "a\x1b[31mb", "a[31mb", "a[31mb"},
		{"NUL and DEL", "a\x00b\x7fc", "abc", "abc"},
		{"C1", "a\u009bb\u0085c", "abc", "abc"},
		{"RLO", "a‮b", "ab", "ab"},
		{"LRE..PDF", "‪‫‬‭", "", ""},
		{"isolates", "a⁦b⁧c⁨d⁩", "abcd", "abcd"},
		{"LRM and RLM", "a‎b‏c", "abc", "abc"},
		{"ALM", "a؜b", "ab", "ab"},
		{"newline", "a\nb", "a\nb", "a b"},
		{"tab", "a\tb", "a\tb", "a b"},
		{"CR", "a\rb", "ab", "ab"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Multiline(tc.in); got != tc.multi {
				t.Errorf("Multiline(%q) = %q, want %q", tc.in, got, tc.multi)
			}
			if got := Line(tc.in); got != tc.line {
				t.Errorf("Line(%q) = %q, want %q", tc.in, got, tc.line)
			}
		})
	}
}

func TestIsUnsafe(t *testing.T) {
	for _, r := range []rune{0, 0x1b, 0x7f, 0x85, '\n', '\t', 0x061c, 0x200e, 0x200f, 0x202a, 0x202e, 0x2066, 0x2069} {
		if !IsUnsafe(r) {
			t.Errorf("IsUnsafe(%U) = false", r)
		}
	}
	for _, r := range []rune{'a', ' ', 'あ', 0x2065, 0x202f, 0x200d} {
		if IsUnsafe(r) {
			t.Errorf("IsUnsafe(%U) = true", r)
		}
	}
}

func FuzzMultilineAndLine(f *testing.F) {
	for _, s := range []string{"", "a\x1bb", "x‮y", "a\nb\tc", "日本語"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		m, l := Multiline(s), Line(s)
		for _, r := range m {
			if r != '\n' && r != '\t' && IsUnsafe(r) {
				t.Fatalf("Multiline(%q) = %q keeps %U", s, m, r)
			}
		}
		for _, r := range l {
			if IsUnsafe(r) {
				t.Fatalf("Line(%q) = %q keeps %U", s, l, r)
			}
		}
		if strings.ContainsAny(l, "\n\t") {
			t.Fatalf("Line(%q) = %q has newline or tab", s, l)
		}
		if utf8.ValidString(s) && !utf8.ValidString(m) {
			t.Fatalf("Multiline(%q) made invalid UTF-8", s)
		}
	})
}
