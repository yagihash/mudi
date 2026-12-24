package tui

import (
	"errors"
	"fmt"
	"iter"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alecthomas/chroma/v3"
	"github.com/alecthomas/chroma/v3/lexers"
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

func TestHighlightSizeLimit(t *testing.T) {
	line := "x := 1"
	over := make([]string, maxHighlightLines+1)
	for i := range over {
		over[i] = line
	}
	if highlight("go", over) != nil {
		t.Errorf("a block of %d lines was colored", len(over))
	}
	if highlight("go", over[:maxHighlightLines]) == nil {
		t.Errorf("a block of %d lines was not colored", maxHighlightLines)
	}
	big := []string{strings.Repeat("a", maxHighlightBytes+1)}
	if highlight("go", big) != nil {
		t.Error("a block over the byte limit was colored")
	}
	// Over the limit the block is shown as a block without a language is.
	in := "```go\n" + big[0] + "\n```"
	colored := renderMarkdown(in, 30, numbersInk)
	if got := plainLines(colored); len(got) < 2 || !strings.Contains(got[1], "aaaa") {
		t.Errorf("block over the limit not drawn: %q", got)
	}
}

// A crafted block far over the highlight limit must not take much longer to
// draw than ordinary code at the limit. The comparison is relative, so a slow
// machine or -race does not trip it. Blocks just under the limit are not
// compared: their ratio is close to any sensible bound and only adds noise.
func TestHighlightCraftedOverLimitBlocksAreFast(t *testing.T) {
	// Over the limit the crafted block is not colored, so it takes less than
	// ordinary code at the limit: measured ratio up to ~0.2 (also with -race).
	// Without the limit, a crafted block at the limit alone takes ~14x an
	// ordinary one (~21x with -race) and 8x the size takes at least 64x that,
	// so 10 is about 50x above the measured ratio and ~100x below a regression.
	const factor = 10
	// ordinary code of n bytes, new text on every run so nothing is kept.
	ordinary := func(lang string, n int) string {
		var sb strings.Builder
		fmt.Fprintf(&sb, "// %d\n", time.Now().UnixNano())
		for sb.Len() < n {
			sb.WriteString("x := foo(1, \"a\") // c\n")
		}
		return "```" + lang + "\n" + sb.String() + "```"
	}
	crafted := map[string]func(n int) string{
		"js":       func(n int) string { return strings.Repeat("/*a", n/3) },
		"markdown": func(n int) string { return strings.Repeat("**a ", n/4) },
	}
	draw := func(in string) time.Duration {
		t0 := time.Now()
		renderMarkdown(in, 40, numbersInk)
		return time.Since(t0)
	}
	for lang, mk := range crafted {
		draw(ordinary(lang, 100)) // load the lexer outside the timing
		// The fastest of a few runs, so one slow run does not inflate the ratio.
		base := draw(ordinary(lang, maxHighlightBytes-100))
		for i := 1; i < 5; i++ {
			base = min(base, draw(ordinary(lang, maxHighlightBytes-100)))
		}
		n := 8 * maxHighlightBytes
		got := draw("```" + lang + "\n" + fmt.Sprintf("%d ", time.Now().UnixNano()) + mk(n) + "\n```")
		t.Logf("%s %d bytes: ordinary %v, crafted %v, ratio %.2f", lang, n, base, got, float64(got)/float64(base))
		if got > factor*base {
			t.Errorf("%s %d bytes: crafted %v, ordinary %v", lang, n, got, base)
		}
	}
}

func TestRenderMarkdownIsReused(t *testing.T) {
	// Several code blocks just under the highlight limit: laying them out is
	// slow, drawing the kept lines is not.
	// The time makes the text new on every run (-count), so the first
	// drawing is never already kept.
	var sb strings.Builder
	fmt.Fprintf(&sb, "run %d\n\n", time.Now().UnixNano())
	for i := 0; i < 8; i++ {
		sb.WriteString("```go\n")
		n := 0
		for n < maxHighlightBytes-100 {
			l := "x := foo(1, \"a\") // c\n"
			sb.WriteString(l)
			n += len(l)
		}
		sb.WriteString("```\n\nbody\n\n")
	}
	in := sb.String()
	const w = 60

	t0 := time.Now()
	a := renderMarkdown(in, w, numbersInk)
	first := time.Since(t0)

	const again = 20
	t0 = time.Now()
	for i := 0; i < again; i++ {
		renderMarkdown(in, w, numbersInk)
	}
	rest := time.Since(t0)
	t.Logf("first %v, %d reused %v", first, again, rest)
	// Measured: the first drawing takes ~200 ms (~1.7 s with -race), the 20
	// reused ones well under 3 ms. Drawing every time would take about
	// again*first, so the 5*first bound leaves a wide margin for slow
	// machines and -race.
	if rest > 5*first {
		t.Errorf("%d reused drawings took %v, the first took %v", again, rest, first)
	}

	b := renderMarkdown(in, w, numbersInk)
	if strings.Join(a, "\n") != strings.Join(b, "\n") {
		t.Error("the second drawing differs")
	}
	orig := b[0]
	b[0] = "changed"
	if c := renderMarkdown(in, w, numbersInk); c[0] != orig {
		t.Error("the kept lines were changed by a caller")
	}
	if d := renderMarkdown(in, w+1, numbersInk); strings.Join(d, "\n") == strings.Join(a, "\n") {
		t.Error("a new width should draw again")
	}
}

// panicLexer is a lexer whose tokens stop partway with a panic, as chroma's
// token iterator does when lexing fails (a regular expression timeout).
type panicLexer struct{ chroma.Lexer }

func (l panicLexer) Tokenise(text string, options ...chroma.TokeniseOption) (iter.Seq[chroma.Token], error) {
	return func(yield func(chroma.Token) bool) {
		if !yield(chroma.Token{Type: chroma.Keyword, Value: "x"}) {
			return
		}
		panic(errors.New("lexing failed"))
	}, nil
}

func TestSplitTokensLexingFails(t *testing.T) {
	if got := splitTokens(panicLexer{lexers.Get("go")}, "x := 1", 1, time.Now().Add(time.Minute)); got != nil {
		t.Errorf("a text the lexer failed on was split: %v", got)
	}
	if got := splitTokens(lexers.Get("go"), "x := 1", 1, time.Now().Add(time.Minute)); got == nil {
		t.Error("a text the lexer can split was not split")
	}
}

func TestHighlightMatchTimeout(t *testing.T) {
	if chroma.MatchTimeout != highlightMatchTimeout {
		t.Errorf("chroma.MatchTimeout = %v, want %v", chroma.MatchTimeout, highlightMatchTimeout)
	}
}

// slowLexer is a lexer that is busy with its first token until end is closed.
type slowLexer struct {
	chroma.Lexer
	runs *atomic.Int32
	end  chan struct{}
}

func (l slowLexer) Config() *chroma.Config { return &chroma.Config{Name: "slow for the test"} }

func (l slowLexer) Tokenise(string, ...chroma.TokeniseOption) (iter.Seq[chroma.Token], error) {
	l.runs.Add(1)
	<-l.end
	return nil, errors.New("too late")
}

func TestHighlightGivesUpOnASlowLexerAndDoesNotTryItAgain(t *testing.T) {
	old := highlightBudget
	highlightBudget = 20 * time.Millisecond
	t.Cleanup(func() { highlightBudget = old })
	l := slowLexer{runs: new(atomic.Int32), end: make(chan struct{})}
	t.Cleanup(func() { close(l.end) })
	for range 3 {
		if out := splitInTime(l, "x", 1); out != nil {
			t.Errorf("colored: %v", out)
		}
	}
	if n := l.runs.Load(); n != 1 {
		t.Errorf("ran the lexer %d times, want once", n)
	}
}

// A real block that takes a lexer many seconds within the size limit.
func TestHighlightCraftedBlockUnderTheLimitIsFast(t *testing.T) {
	from := time.Now()
	renderMarkdown("```objectpascal\n"+strings.Repeat("0", 4000)+"\n```", 60, numbersInk)
	if took := time.Since(from); took > 5*time.Second {
		t.Errorf("took %v", took)
	}
}

func TestTrimStartOfALongLineIsFast(t *testing.T) {
	from := time.Now()
	if got := trimStart(strings.Repeat("あ", 50000)+"end", 5); got != "あend" {
		t.Errorf("trimStart = %q", got)
	}
	if took := time.Since(from); took > 2*time.Second {
		t.Errorf("took %v", took)
	}
}
