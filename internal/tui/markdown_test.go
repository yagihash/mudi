package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestRenderMarkdownInlinePlain(t *testing.T) {
	tests := []struct {
		name, in string
		w        int
		want     []string
	}{
		{"strike", "a ~~gone~~ b", 20, []string{"a gone b"}},
		{"strike unclosed", "a ~~gone b", 20, []string{"a ~~gone b"}},
		{"link no url", "see [docs](https://x.example/a).", 40, []string{"see docs."}},
		{"bare url", "go to https://x.example/a, now", 40, []string{"go to https://x.example/a, now"}},
		{"bare url paren", "(see https://x.example/a)", 40, []string{"(see https://x.example/a)"}},
		{"image", "![logo](https://x.example/l.png) here", 40, []string{"[image: logo] here"}},
		{"image empty alt", "![](https://x.example/l.png)", 40, []string{"[image: ]"}},
		{"comment inline", "a <!-- hidden --> b", 20, []string{"a  b"}},
		{"comment own line", "a\n<!-- hidden -->\nb", 20, []string{"a", "b"}},
		{"comment multiline", "a\n<!--\nhidden\n-->\nb", 20, []string{"a", "b"}},
		{"comment then text", "<!-- a --> keep me\n<!-- b -->\nafter", 20, []string{"keep me", "after"}},
		{"comment text before", "keep <!-- a -->\n<!-- b -->\nafter", 20, []string{"keep", "after"}},
		{"two comments after text", "x <!-- a --> <!-- b -->\ny", 20, []string{"x", "y"}},
		{"two comments in a list", "- x <!-- a --><!-- b -->\n- y", 20, []string{"• x", "• y"}},
		{"comment in code span", "x `<!-- c -->` y", 20, []string{"x <!-- c --> y"}},
		{"comment after code span", "`a` <!-- c --> b", 20, []string{"a  b"}},
		{"fence in comment", "a\n<!--\n```\nhidden\n```\n-->\nb", 20, []string{"a", "b"}},
		{"fence after comment", "a <!-- ``` -->\n```\ncode\n```", 20, []string{"a", "  code              "}},
		{"comment in double-tick span", "x ``a`<!-- c -->b`` y", 30, []string{"x a`<!-- c -->b y"}},
		{"comment after double-tick span", "``a`b`` <!-- c --> d", 30, []string{"a`b  d"}},
		{"comment in span of a longer run", "`` a ` <!-- c --> ``", 30, []string{"a ` <!-- c -->"}},
		{"comment after unmatched ticks", "`` a <!-- c --> b", 30, []string{"`` a  b"}},
		{"double-tick code with a tick", "x ``a`b`` y", 30, []string{"x a`b y"}},
		{"unclosed tick run is text", "x `a y", 30, []string{"x `a y"}},
		{"unclosed double tick run is text", "x ``a` y", 30, []string{"x ``a` y"}},
		{"comment unclosed", "a <!-- b", 20, []string{"a <!-- b"}},
		{"html tag", "a <b>x</b> c", 20, []string{"a <b>x</b> c"}},
		{"gray number", "1. first\n2. second", 20, []string{"1. first", "2. second"}},
		{"control", "a\x1b]8;;x\x07b", 20, []string{"a]8;;xb"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := plainLines(renderMarkdown(tc.in, tc.w, numbersGray))
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenderMarkdownNumbers(t *testing.T) {
	gray := strings.Join(renderMarkdown("1. a", 20, numbersGray), "")
	if !strings.Contains(gray, "38;5;244") || strings.Contains(gray, "48;5;220") {
		t.Errorf("gray number: %q", gray)
	}
	badge := strings.Join(renderMarkdown("1. a", 20, numbersBadge), "")
	if !strings.Contains(badge, "48;5;220") {
		t.Errorf("badge: %q", badge)
	}
	ls := plainLines(renderMarkdown("1. aaa bbb ccc", 9, numbersGray))
	if strings.Join(ls, "|") != "1. aaa|   bbb|   ccc" {
		t.Errorf("hang: %q", ls)
	}
}

func TestRenderMarkdownInlineColor(t *testing.T) {
	tests := []struct {
		in   string
		subs []string
	}{
		{"~~x~~", []string{"\x1b[9m"}},
		{"[t](https://x.example/a)", []string{"\x1b[4;", "\x1b]8;;https://x.example/a\a", "\x1b]8;;\a"}},
		{"see https://x.example/a.", []string{"\x1b[4;", "\x1b]8;;https://x.example/a\a"}},
		{"![a](https://x.example/l)", []string{"38;5;244"}},
	}
	for _, tc := range tests {
		got := strings.Join(renderMarkdown(tc.in, 40, numbersGray), "\n")
		for _, s := range tc.subs {
			if !strings.Contains(got, s) {
				t.Errorf("%q: %q lacks %q", tc.in, got, s)
			}
		}
	}
	// A URL that is not http(s) is underlined but never made openable.
	got := strings.Join(renderMarkdown("[t](file:///etc/passwd)", 40, numbersGray), "")
	if strings.Contains(got, "\x1b]8") {
		t.Errorf("non-http link opened: %q", got)
	}
}

func TestRenderMarkdownInlineWidth(t *testing.T) {
	in := "全角の~~打ち消し~~と [リンクの文字](https://example.com/very/long/url) と https://example.com/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa と ![画像](https://x.example/i)\n" +
		"1. 番号つきの項目で https://example.com/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa を含める"
	for _, nm := range []numberStyle{numbersGray, numbersBadge} {
		for _, w := range []int{40, 20, 8} {
			for _, l := range renderMarkdown(in, w, nm) {
				if got := ansi.StringWidth(l); got > w {
					t.Errorf("w=%d: line %q is %d wide", w, strip(l), got)
				}
			}
		}
	}
}

func TestRenderMarkdownBlocks(t *testing.T) {
	tests := []struct {
		name, in string
		w        int
		want     []string
	}{
		{"heading blank before", "intro\n# Title\ntext", 10, []string{"intro", "", "Title ────", "text"}},
		{"heading first", "### Sub\ntext", 10, []string{"Sub", "text"}},
		{"blanks collapse", "a\n\n\n\nb", 10, []string{"a", "", "b"}},
		{"nested", "- a\n  - b\n    - c\n- d", 20, []string{"• a", "  • b", "    • c", "• d"}},
		{"nested numbers", "1. a\n   - b long long long\n2. c", 12, []string{"1. a", "  • b long", "    long", "    long", "2. c"}},
		{"nested odd indent", "- a\n   - b", 20, []string{"• a", "  • b"}},
		{"tasks", "- [ ] todo\n- [x] done\n- [X] Done", 20, []string{"☐ todo", "☑ done", "☑ Done"}},
		{"task hang", "- [ ] aaa bbb ccc", 8, []string{"☐ aaa", "  bbb", "  ccc"}},
		{"task no text", "- [x]\n- [ ]\n- [ ] a", 20, []string{"☑ ", "☐ ", "☐ a"}},
		{"quote in list", "- item\n  > q\n- next", 20, []string{"• item", "  ▏ q", "• next"}},
		{"quote in nested list", "1. a\n   - b\n     > q long long", 14, []string{"1. a", "  • b", "    ▏ q long", "    ▏ long"}},
		{"quote after list", "- item\n> q", 20, []string{"• item", "▏ q"}},
		{"quote", "> quoted text here", 12, []string{"▏ quoted", "▏ text here"}},
		{"quote bold", "> a **b**", 12, []string{"▏ a b"}},
		{"rule dash", "a\n\n---\n\nb", 6, []string{"a", "", "──────", "", "b"}},
		{"rule stars", "***", 4, []string{"────"}},
		{"rule spaced", "- - -", 4, []string{"────"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := plainLines(renderMarkdown(tc.in, tc.w, numbersGray))
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenderMarkdownBlocksColor(t *testing.T) {
	tests := []struct {
		in, sub string
	}{
		{"# T", "38;5;238"},
		{"# T", "\x1b[1;"},
		{"- [x] a", "38;5;42"},
		{"> q", "38;5;244"},
		{"---", "38;5;244"},
	}
	for _, tc := range tests {
		if got := strings.Join(renderMarkdown(tc.in, 20, numbersGray), "\n"); !strings.Contains(got, tc.sub) {
			t.Errorf("%q: %q lacks %q", tc.in, got, tc.sub)
		}
	}
	if got := strings.Join(renderMarkdown("- [ ] a", 20, numbersGray), ""); strings.Contains(got, "38;5;42") {
		t.Errorf("open task is green: %q", got)
	}
}

func TestRenderMarkdownBlocksWidth(t *testing.T) {
	in := "# 全角の見出しがとても長くなる\n- 親の項目 全角の文章が長く続いて折り返す\n  - 子の項目 全角の文章が長く続いて折り返す\n    - [x] 孫のタスク 全角の文章が長く続く\n> 引用の文章も全角で長く続いて折り返します\n---\n1. 番号 https://example.com/aaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, nm := range []numberStyle{numbersGray, numbersBadge} {
		for _, w := range []int{40, 20, 8, 3} {
			for _, l := range renderMarkdown(in, w, nm) {
				if got := ansi.StringWidth(l); got > w {
					t.Errorf("w=%d: line %q is %d wide", w, strip(l), got)
				}
			}
		}
	}
}

func TestRenderMarkdownCodeAndTables(t *testing.T) {
	tests := []struct {
		name, in string
		w        int
		want     []string
	}{
		{"code", "```\nfoo\n  bar\n```", 10, []string{"  foo     ", "    bar   "}},
		{"code lang", "a\n```go\nx := 1\n```\nb", 14, []string{"a", "  x := 1    go", "b"}},
		{"code lang no room", "```go\nabcdefghij\n```", 14, []string{"            go", "  abcdefghij  "}},
		{"code cut", "```\nabcdefghijkl\n```", 8, []string{"  abcde…"}},
		{"code keeps markup", "```\n# no **bold** <!-- x -->\n```", 30, []string{"  # no **bold** <!-- x -->    "}},
		{"code lang cut", "```golang\nx\n```", 8, []string{"   gola…", "  x     "}},
		{"code unclosed", "```\nx", 5, []string{"  x  "}},
		{"code tab", "```\n\tx\n```", 8, []string{"      x "}},
		{"code empty lang only", "```go\n```", 6, []string{"    go"}},
		{"table", "| a | bb |\n|---|---|\n| c | d |", 40, []string{
			"┌───┬────┐", "│ a │ bb │", "├───┼────┤", "│ c │ d  │", "└───┴────┘"}},
		{"table cut", "| aaaaaa | b |\n|---|---|\n| cccccc | d |", 13, []string{
			"┌───────┬───┐", "│ aaaa… │ b │", "├───────┼───┤", "│ cccc… │ d │", "└───────┴───┘"}},
		{"table inline", "| **a** |\n|---|\n| `c` |", 20, []string{"┌───┐", "│ a │", "├───┤", "│ c │", "└───┘"}},
		{"table not a table", "a | b\nc", 20, []string{"a | b", "c"}},
		{"table short row", "| a | b |\n|---|---|\n| c |", 20, []string{"┌───┬───┐", "│ a │ b │", "├───┼───┤", "│ c │   │", "└───┴───┘"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := plainLines(renderMarkdown(tc.in, tc.w, numbersGray))
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenderMarkdownCodeAndTablesColor(t *testing.T) {
	code := strings.Join(renderMarkdown("```go\nx\n```", 12, numbersGray), "\n")
	for _, s := range []string{"48;2;42;47;58", "38;5;244"} {
		if !strings.Contains(code, s) {
			t.Errorf("code box lacks %q: %q", s, code)
		}
	}
	tab := strings.Join(renderMarkdown("| a |\n|---|\n| b |", 12, numbersGray), "\n")
	for _, s := range []string{"38;5;244", "\x1b[1;"} {
		if !strings.Contains(tab, s) {
			t.Errorf("table lacks %q: %q", s, tab)
		}
	}
}

func TestRenderMarkdownCodeAndTablesWidth(t *testing.T) {
	in := "```go\n全角のコード行がとても長く続いて、枠に入りきらない場合\nshort\n```\n\n" +
		"| 見出し一 | header two | 三 |\n|---|:-:|--:|\n| 全角のセルがとても長い | https://example.com/aaaaaaaaaaaaaaaaaaaaaaaa | x |\n| a | [リンク](https://x.example/a) | y |\n"
	for _, w := range []int{60, 40, 20, 12, 5, 1} {
		for _, l := range renderMarkdown(in, w, numbersGray) {
			if got := ansi.StringWidth(l); got > w {
				t.Errorf("w=%d: line %q is %d wide", w, strip(l), got)
			}
		}
	}
	// Code boxes are full width.
	for _, l := range renderMarkdown("```\nab\n```", 20, numbersGray) {
		if ansi.StringWidth(l) != 20 {
			t.Errorf("box line %q is not 20 wide", strip(l))
		}
	}
}

func TestRenderMarkdownNarrow(t *testing.T) {
	// A number wider than the width keeps the first character of the text.
	for _, nm := range []numberStyle{numbersGray, numbersBadge} {
		ls := renderMarkdown("123456. abcdef ghi", 6, nm)
		if len(ls) == 0 || !strings.Contains(strip(ls[0]), "a") {
			t.Errorf("numbers %v: lost the text: %q", nm, ls)
		}
		for _, l := range ls {
			if ansi.StringWidth(l) > 6 {
				t.Errorf("numbers %v: line %q too wide", nm, strip(l))
			}
		}
	}
	// A full-width character wider than w is shown as "…", in headings and text.
	for _, in := range []string{"# 全角", "## 全角", "全角", "- 全角", "> 全角", "1. 全角"} {
		for _, w := range []int{1, 2} {
			for _, l := range renderMarkdown(in, w, numbersGray) {
				if got := ansi.StringWidth(l); got > w {
					t.Errorf("%q w=%d: line %q is %d wide", in, w, strip(l), got)
				}
			}
		}
	}
	for _, c := range []struct {
		in   string
		w    int
		want string
	}{
		{"### 全角", 1, "…|…"},
		{"全角", 1, "…|…"},
		{"全角", 2, "全|角"},
	} {
		var got []string
		for _, l := range renderMarkdown(c.in, c.w, numbersGray) {
			got = append(got, strip(l))
		}
		if strings.Join(got, "|") != c.want {
			t.Errorf("%q w=%d = %q, want %q", c.in, c.w, got, c.want)
		}
	}
}

func TestRenderMarkdownManyUnclosedComments(t *testing.T) {
	// Each "<!--" has no "-->" after it; the text comes back as it is.
	in := strings.Repeat("<!--", 5000)
	got := plainLines(renderMarkdown(in, 40, numbersGray))
	if joined := strings.Join(got, ""); joined != in {
		t.Fatalf("lost text: got %d bytes, want %d", len(joined), len(in))
	}
}

func TestRenderMarkdownQuoteInListNarrow(t *testing.T) {
	in := "- a\n  > quoted words that wrap over lines"
	for w := 3; w <= 9; w++ {
		lines := renderMarkdown(in, w, numbersGray)
		for i, l := range lines {
			if got := ansi.StringWidth(l); got > w {
				t.Errorf("w=%d: line %q is %d wide", w, strip(l), got)
			}
			// The item line has no bar; every line of the quote has one.
			if has := strings.Contains(strip(l), "▏"); has != (i > 0) {
				t.Errorf("w=%d: line %d %q: bar = %v", w, i, strip(l), has)
			}
		}
	}
}

// unclosedComments is a text of n lines that each open a comment nothing closes.
func unclosedComments(n int) string {
	return strings.Repeat("a <!-- b\n", n) + "end"
}

func TestRenderMarkdownUnclosedCommentsAcrossLines(t *testing.T) {
	const n = 20000
	got := plainLines(renderMarkdown(unclosedComments(n), 40, numbersGray))
	if len(got) != n+1 {
		t.Fatalf("got %d lines, want %d", len(got), n+1)
	}
	if got[0] != "a <!-- b" || got[n] != "end" {
		t.Errorf("lines changed: first %q, last %q", got[0], got[n])
	}
}

func BenchmarkRenderMarkdownUnclosedComments(b *testing.B) {
	text := unclosedComments(5000)
	for i := 0; i < b.N; i++ {
		renderMarkdown(text, 40, numbersGray)
	}
}

func TestRenderMarkdownCodeSpanSpaces(t *testing.T) {
	cases := map[string]string{
		"a`` x ``z":     "axz",
		"a`` x``z":      "a xz",
		"a``x ``z":      "ax z",
		"a` `z":         "a z",
		"a`  `z":        "a  z",
		"a`  b  `z":     "a b z",
		"a `` `b` `` z": "a `b` z",
	}
	for in, want := range cases {
		got := strings.Join(plainLines(renderMarkdown(in, 40, numbersGray)), "\n")
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestRenderMarkdownUnclosedBoldLongLine(t *testing.T) {
	in := strings.Repeat("**a ", 5000) + "~~b"
	if got := renderMarkdown(in, 40, numbersGray); len(got) == 0 {
		t.Fatal("no lines")
	}
}

func TestParseInlineMixedClosing(t *testing.T) {
	tests := []struct {
		name, in string
		w        int
		want     string
	}{
		{"bold after unclosed", "** a **b** c", 30, "** a b c"},
		{"unclosed then closed strike", "~~ x ~~y~~ z", 30, "~~ x y z"},
		{"closed bold then unclosed", "**a** **b", 30, "a **b"},
		{"tick runs of different size", "`a`` b ``c`` d` e", 30, "a`` b ``c`` d e"},
		{"unclosed double then single", "``a `b` c", 30, "``a b c"},
		{"mid-run close", "```a`` b``` c", 30, "a`` b c"},
		{"same count twice", "`a` `b` `c", 30, "a b `c"},
		{"short run closes over longer runs", "` `` ``` `x`", 30, "`` ```x`"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.Join(plainLines(renderMarkdown(tc.in, tc.w, numbersGray)), "\n")
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// A line of markers that never close is read in time linear in its length:
// doubling it must not much more than double what parseInline allocates.
func TestParseInlineLinearOnUnclosed(t *testing.T) {
	for _, unit := range []string{"** a ", "~~ a ", "`` a ", "` a ``", "**a ", "~~a ", "`a "} {
		allocs := func(n int) float64 {
			line := strings.Repeat(unit, n)
			return testing.AllocsPerRun(3, func() { parseInline(line) })
		}
		one, two := allocs(5000), allocs(10000)
		if two > 2.5*one+50 {
			t.Errorf("%q: allocs %v for 5000 units, %v for 10000", unit, one, two)
		}
	}
}

// A line that is n times longer must take about n times as long, whatever
// markers it is full of and whether or not they allocate. A quadratic reader
// would take 256 times as long for 16 times the units, a linear one 16
// times; the bound of 64 leaves room for noise (GC, a busy runner), and the
// least of several runs is compared.
func TestMarkdownLinearOnUnclosed(t *testing.T) {
	units := []string{"** a ", "~~ a ", "`` a ", "` a ``", "**a ", "~~a ", "`a ", "`a <!-- ", "<!-- `a "}
	least := func(f func()) time.Duration {
		best := time.Duration(1<<63 - 1)
		for k := 0; k < 5; k++ {
			start := time.Now()
			f()
			if d := time.Since(start); d < best {
				best = d
			}
		}
		return best
	}
	for _, unit := range units {
		inline := func(n int) time.Duration {
			line := strings.Repeat(unit, n)
			return least(func() { parseInline(line) })
		}
		prose := func(n int) time.Duration {
			lines := []string{strings.Repeat(unit, n)}
			return least(func() {
				noEnd := false
				proseLine(lines, 0, &noEnd)
			})
		}
		for name, f := range map[string]func(int) time.Duration{"parseInline": inline, "proseLine": prose} {
			one, big := f(2000), f(32000)
			if big > 64*one {
				t.Errorf("%s %q: %v for 2000 units, %v for 32000", name, unit, one, big)
			}
		}
	}
}
