package tui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

var sgrRe = regexp.MustCompile("\x1b\\[[0-9;]*m")

// balanced reports whether the last color sequence of a line is a reset: no
// color is left open at the end of the line.
func balanced(l string) bool {
	all := sgrRe.FindAllString(l, -1)
	if len(all) == 0 {
		return true
	}
	last := all[len(all)-1]
	return last == "\x1b[m" || last == "\x1b[0m"
}

func TestCodeColorsGoAndShell(t *testing.T) {
	cases := []struct {
		name, in string
		want     []string // SGR parameters that must show
	}{
		{"go", "```go\nfunc add(a int) string {\n\treturn \"x\" // 1\n}\nvar n = 42\n```",
			[]string{"1;38;5;206", "38;5;216", "38;5;183", "3;38;5;245", "38;5;225"}},
		{"shell", "```sh\n# note\nif [ -f x ]; then echo \"hi\"; fi\n```",
			[]string{"1;38;5;206", "38;5;216", "3;38;5;245"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lines := renderMarkdown(tc.in, 40, numbersInk)
			joined := strings.Join(lines, "\n")
			for _, s := range tc.want {
				if !strings.Contains(joined, s) {
					t.Errorf("lacks %q in %q", s, joined)
				}
			}
			for _, l := range lines {
				if !balanced(l) {
					t.Errorf("color left open: %q", l)
				}
			}
		})
	}
}

func TestCodeColorTextStaysTheSame(t *testing.T) {
	in := "func main() {\n\t/* a\n\tb */\n\tx := `r\nw`\n}"
	colored := renderMarkdown("```go\n"+in+"\n```", 30, numbersInk)
	plain := renderMarkdown("```\n"+in+"\n```", 30, numbersInk)
	// The first line of colored is the tag of the language.
	if len(colored) != len(plain)+1 {
		t.Fatalf("%d lines, want %d", len(colored), len(plain)+1)
	}
	for i, l := range plain {
		if strip(colored[i+1]) != strip(l) {
			t.Errorf("line %d: %q, want %q", i, strip(colored[i+1]), strip(l))
		}
	}
	// A comment that runs over lines is a comment on each of them.
	if !strings.Contains(colored[2], "3;38;5;245") || !strings.Contains(colored[3], "3;38;5;245") {
		t.Errorf("block comment not colored on both lines: %q %q", colored[2], colored[3])
	}
}

func TestCodeNoColorWithoutKnownLanguage(t *testing.T) {
	for _, lang := range []string{"", "nosuchlang", "text"} {
		lines := renderMarkdown("```"+lang+"\nfunc x() { return 1 }\n```", 40, numbersInk)
		for _, l := range lines {
			for _, c := range []string{"38;5;206", "38;5;216", "38;5;183", "38;5;245", "38;5;225"} {
				if strings.Contains(l, c) {
					t.Errorf("lang %q: %q has %q", lang, l, c)
				}
			}
		}
		if got := strip(lines[len(lines)-1]); !strings.Contains(got, "func x() { return 1 }") {
			t.Errorf("lang %q: text changed: %q", lang, got)
		}
	}
}

func TestCodeColorCutLine(t *testing.T) {
	in := "```go\nfmt.Println(\"a long string that does not fit in the box\", 12345) // and a comment\nreturn \"全角の文字列がはみ出す\"\n```"
	for _, w := range []int{60, 30, 20, 12, 8, 5, 3, 1} {
		for _, l := range renderMarkdown(in, w, numbersInk) {
			if got := ansi.StringWidth(l); got > w {
				t.Errorf("w=%d: %d wide: %q", w, got, strip(l))
			}
			if !balanced(l) {
				t.Errorf("w=%d: color left open: %q", w, l)
			}
		}
	}
	lines := renderMarkdown(in, 30, numbersInk)
	cut := lines[1]
	if got := strip(cut); !strings.HasSuffix(got, "…") || ansi.StringWidth(got) != 30 {
		t.Errorf("cut line = %q", got)
	}
	// The ellipsis is on the ground of the box only: no ink of the cut token.
	if !strings.Contains(cut, "\x1b[m\x1b[48;2;35;39;49m…\x1b[m") {
		t.Errorf("ellipsis follows an open color: %q", cut)
	}
}

func TestCodeColorControlCharacters(t *testing.T) {
	lines := renderMarkdown("```go\nx := \"a\x1b[31mb\x07\"\n```", 30, numbersInk)
	for _, l := range lines {
		if strings.Contains(l, "\x1b[31m") || strings.Contains(l, "\x07") {
			t.Errorf("control character reached the screen: %q", l)
		}
	}
}
