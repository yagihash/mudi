package tui

import (
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/yagihash/mudi/internal/state"
)

func TestRenderMarkdownInlinePlain(t *testing.T) {
	tests := []struct {
		name, in string
		w        int
		want     []string
	}{
		{"strike", "a ~~gone~~ b", 20, []string{"  a gone b"}},
		{"strike unclosed", "a ~~gone b", 20, []string{"  a ~~gone b"}},
		{"link no url", "see [docs](https://x.example/a).", 40, []string{"  see docs."}},
		{"bare url", "go to https://x.example/a, now", 40, []string{"  go to https://x.example/a, now"}},
		{"bare url paren", "(see https://x.example/a)", 40, []string{"  (see https://x.example/a)"}},
		{"image", "![logo](https://x.example/l.png) here", 40, []string{"  image: logo here"}},
		{"image empty alt", "![](https://x.example/l.png)", 40, []string{"  image"}},
		{"comment inline", "a <!-- hidden --> b", 20, []string{"  a  b"}},
		{"comment own line", "a\n<!-- hidden -->\nb", 20, []string{"  a", "  b"}},
		{"comment multiline", "a\n<!--\nhidden\n-->\nb", 20, []string{"  a", "  b"}},
		{"comment then text", "<!-- a --> keep me\n<!-- b -->\nafter", 20, []string{"  keep me", "  after"}},
		{"comment text before", "keep <!-- a -->\n<!-- b -->\nafter", 20, []string{"  keep", "  after"}},
		{"two comments after text", "x <!-- a --> <!-- b -->\ny", 20, []string{"  x", "  y"}},
		{"two comments in a list", "- x <!-- a --><!-- b -->\n- y", 20, []string{"  • x", "  • y"}},
		{"comment in code span", "x `<!-- c -->` y", 20, []string{"  x <!-- c --> y"}},
		{"comment after code span", "`a` <!-- c --> b", 20, []string{"  a  b"}},
		{"fence in comment", "a\n<!--\n```\nhidden\n```\n-->\nb", 20, []string{"  a", "  b"}},
		{"fence after comment", "a <!-- ``` -->\n```\ncode\n```", 20, []string{"  a", "", " 1  code            "}},
		{"comment in double-tick span", "x ``a`<!-- c -->b`` y", 30, []string{"  x a`<!-- c -->b y"}},
		{"comment after double-tick span", "``a`b`` <!-- c --> d", 30, []string{"  a`b  d"}},
		{"comment in span of a longer run", "`` a ` <!-- c --> ``", 30, []string{"  a ` <!-- c -->"}},
		{"comment after unmatched ticks", "`` a <!-- c --> b", 30, []string{"  `` a  b"}},
		{"double-tick code with a tick", "x ``a`b`` y", 30, []string{"  x a`b y"}},
		{"unclosed tick run is text", "x `a y", 30, []string{"  x `a y"}},
		{"unclosed double tick run is text", "x ``a` y", 30, []string{"  x ``a` y"}},
		{"comment unclosed", "a <!-- b", 20, []string{"  a <!-- b"}},
		{"html tag", "a <b>x</b> c", 20, []string{"  a x c"}},
		{"pink number", "1. first\n2. second", 20, []string{"  1  first", "  2  second"}},
		{"control", "a\x1b]8;;x\x07b", 20, []string{"  a]8;;xb"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := plainLines(renderMarkdown(tc.in, tc.w, numbersInk))
			for i := range got {
				got[i] = strings.ReplaceAll(got[i], "\u00a0", "")
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenderMarkdownNumbers(t *testing.T) {
	pink := strings.Join(renderMarkdown("1. a", 20, numbersInk), "")
	if !strings.Contains(pink, "1;38;5;212") || strings.Contains(pink, "48;5;220") || strings.Contains(strip(pink), "1.") {
		t.Errorf("pink number: %q", pink)
	}
	badge := strings.Join(renderMarkdown("1. a", 20, numbersBadge), "")
	// The badge is pale violet bold on a dark violet ground: no tone's yellow.
	if !strings.Contains(badge, "\x1b[1;38;2;230;220;255;48;2;61;49;87m 1 \x1b[m") || strings.Contains(badge, "220m") || strings.Contains(badge, "48;5;220") {
		t.Errorf("badge: %q", badge)
	}
	ls := plainLines(renderMarkdown("1. aaa bbb ccc", 10, numbersInk))
	if strings.Join(ls, "|") != "  1  aaa|     bbb|     ccc" {
		t.Errorf("hang: %q", ls)
	}
}

func TestRenderMarkdownInlineColor(t *testing.T) {
	tests := []struct {
		in   string
		subs []string
	}{
		{"~~x~~", []string{";9m"}},
		{"[t](https://x.example/a)", []string{"\x1b[4;", "\x1b]8;;https://x.example/a\a", "\x1b]8;;\a"}},
		{"see https://x.example/a.", []string{"\x1b[4;", "\x1b]8;;https://x.example/a\a"}},
		{"![a](https://x.example/l)", []string{"38;2;169;139;255"}},
		{"[t](https://x.example/a)", []string{"38;2;169;139;255"}},
		{"see #31 now", []string{"38;2;169;139;255"}},
		{"_e_", []string{"\x1b[3;"}},
		{"~~s~~", []string{"38;5;244"}},
		{"`c`", []string{"38;5;210", "48;2;46;36;48"}},
	}
	for _, tc := range tests {
		got := strings.Join(renderMarkdown(tc.in, 40, numbersInk), "\n")
		for _, s := range tc.subs {
			if !strings.Contains(got, s) {
				t.Errorf("%q: %q lacks %q", tc.in, got, s)
			}
		}
	}
	// A URL that is not http(s) is underlined but never made openable.
	got := strings.Join(renderMarkdown("[t](file:///etc/passwd)", 40, numbersInk), "")
	if strings.Contains(got, "\x1b]8") {
		t.Errorf("non-http link opened: %q", got)
	}
}

func TestRenderMarkdownInlineWidth(t *testing.T) {
	in := "全角の~~打ち消し~~と [リンクの文字](https://example.com/very/long/url) と https://example.com/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa と ![画像](https://x.example/i)\n" +
		"1. 番号つきの項目で https://example.com/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa を含める"
	for _, nm := range []numberStyle{numbersInk, numbersBadge} {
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
		{"heading blank before", "intro\n# Title\ntext", 10, []string{"  intro", "", "  Title   ", "", "  text"}},
		{"h1 wraps in the band", "# aaa bbb", 7, []string{"  aaa  ", "  bbb  "}},
		{"h1 keeps inline", "# a `c` b", 12, []string{"  a \u00a0c\u00a0 b   "}},
		{"h2 underline", "## Sub", 10, []string{"  Sub", "  ───"}},
		{"h2 underline when wrapped", "## Sub text", 9, []string{"  Sub", "  text", "  ────"}},
		{"h2 underline stops at the width", "## Sub textss", 9, []string{"  Sub", "  textss", "  ──────"}},
		{"h2 underline of wide text", "## 全角の見出し", 20, []string{"  全角の見出し", "  ────────────"}},
		{"h2 longer than the width", "## aaaaaaaaaaaaaaaa", 10, []string{"  aaaaaaaa", "  aaaaaaaa", "  ────────"}},
		{"h2 narrow", "## ab", 3, []string{"ab", "──"}},
		{"heading first", "### Sub\ntext", 10, []string{"  Sub", "", "  text"}},
		{"h4 is an h3", "#### Sub", 10, []string{"  Sub"}},
		{"blanks collapse", "a\n\n\n\nb", 10, []string{"  a", "", "  b"}},
		{"lines of a paragraph stay together", "a\nb", 10, []string{"  a", "  b"}},
		{"two blanks before h2", "a\n## H\nb", 10, []string{"  a", "", "", "  H", "  ─", "", "  b"}},
		{"two blanks before h3", "a\n\n### H\nb", 10, []string{"  a", "", "", "  H", "", "  b"}},
		{"one blank before h1", "a\n# H\nb", 10, []string{"  a", "", "  H       ", "", "  b"}},
		{"headings in a row", "## A\n### B\n## C", 10, []string{"  A", "  ─", "", "", "  B", "", "", "  C", "  ─"}},
		{"list after a paragraph", "a\n- b\n- c\n\n- d\nz", 10, []string{"  a", "", "  • b", "  • c", "  • d", "", "  z"}},
		{"quote between blocks", "a\n> q\nb", 10, []string{"  a", "", "  ┃ q", "", "  b"}},
		{"code between blocks", "a\n```\nx\n```\nb", 10, []string{"  a", "", " 1  x     ", "", "  b"}},
		{"table between blocks", "a\n| a |\n|---|\n| c |\nb", 10, []string{"  a", "", " a ", " c ", "", "  b"}},
		{"rule between blocks", "a\n---\nb", 6, []string{"a", "", "━━━━━━", "", "b"}},
		{"image blocks", "a\n![x](https://x.example/i)\n![y](https://x.example/j)\nb", 20, []string{"  a", "", "  image: x", "", "  image: y", "", "  b"}},
		{"code at the start", "```\nx\n```\n## H", 10, []string{" 1  x     ", "", "", "  H", "  ─"}},
		{"nested", "- a\n  - b\n    - c\n- d", 20, []string{"  • a", "      ◦ b", "          ◦ c", "  • d"}},
		{"nested numbers", "1. a\n   - b long long long\n2. c", 14, []string{"  1  a", "      ◦ b long", "        long", "        long", "  2  c"}},
		{"numbers hang under the text", "1. aaa bbb ccc\n2. d", 8, []string{"  1  aaa", "     bbb", "     ccc", "  2  d"}},
		{"nested odd indent", "- a\n   - b", 20, []string{"  • a", "      ◦ b"}},
		{"tasks", "- [ ] todo\n- [x] done\n- [X] Done", 24, []string{"  ○  todo", "  ✓  done", "  ✓  Done    2 of 3 done"}},
		{"tasks summary at the right of the last line", "- [x] a\n  more\n\nafter", 24, []string{"  ✓  a", "     more    1 of 1 done", "", "  after"}},
		{"tasks summary of a list that starts under another", "  - [x] a\n  - [ ] b\n\n# H", 24, []string{"  ✓  a", "  ○  b       1 of 2 done", "", "  H                     "}},
		{"tasks over a blank line are one list", "- [x] a\n- [ ] b\n\n- [ ] c", 24, []string{"  ✓  a", "  ○  b", "  ○  c       1 of 3 done"}},
		{"tasks over a blank line at 40 columns", "- [x] a\n- [ ] b\n\n- [ ] c", 40, []string{"  ✓  a", "  ○  b", "  ○  c                       1 of 3 done"}},
		{"tasks over a blank line, narrow", "- [x] a\n\n- [ ] long task text here", 20, []string{"  ✓  a", "  ○  long task text", "     here", "         1 of 2 done"}},
		{"a plain item after a blank line joins the task list", "- [x] a\n\n- b", 24, []string{"  ✓  a", "  • b        1 of 1 done"}},
		{"two task lists", "- [x] a\n\ntext\n\n- [ ] b\n- [ ] c", 24, []string{"  ✓  a       1 of 1 done", "", "  text", "", "  ○  b", "  ○  c       0 of 2 done"}},
		{"no blank between items split by a blank", "- [x] a\n\n- [ ] b\n- [x] c", 24, []string{"  ✓  a", "  ○  b", "  ✓  c       2 of 3 done"}},
		{"summary on the next line when it does not fit", "- [x] a long task line", 24, []string{"  ✓  a long task line", "             1 of 1 done"}},
		{"a list without tasks has no summary", "- a\n- b", 20, []string{"  • a", "  • b"}},
		{"task hang", "- [ ] aaa bbb ccc", 8, []string{"  ○  aaa", "     bbb", "     ccc", "0 of 1 d"}},
		{"task no text", "- [x]\n- [ ]\n- [ ] a", 24, []string{"  ✓  ", "  ○  ", "  ○  a       1 of 3 done"}},
		{"quote in list", "- item\n  > q\n- next", 20, []string{"  • item", "    ┃ q", "  • next"}},
		{"quote in nested list", "1. a\n   - b\n     > q long long", 18, []string{"  1  a", "      ◦ b", "        ┃ q long", "        ┃ long"}},
		{"quote after list", "- item\n> q", 20, []string{"  • item", "", "  ┃ q"}},
		{"quote", "> quoted text here", 14, []string{"  ┃ quoted", "  ┃ text here"}},
		{"quote bold", "> a **b**", 12, []string{"  ┃ a b"}},
		{"rule", "---", 11, []string{"━━━━━━━━━━━"}},
		{"rule dash", "a\n\n---\n\nb", 6, []string{"a", "", "━━━━━━", "", "b"}},
		{"rule stars", "***", 4, []string{"━━━━"}},
		{"rule spaced", "- - -", 4, []string{"━━━━"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := plainLines(renderMarkdown(tc.in, tc.w, numbersInk))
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
		{"# T", "48;2;58;31;56"},      // the band of h1
		{"# T", "1;38;2;255;215;240"}, // its pale pink bold text
		{"## T", "1;38;5;212"},
		{"## T", "38;5;96m─"}, // the line under it
		{"### T", "1;38;5;218"},
		{"- a", "38;5;212m•"},
		{"- a\n  - b", "38;5;96m◦"},
		{"1. a", "1;38;5;212"},
		{"- [x] a", "38;5;42m✓"},
		{"- [x] a", "38;5;244;9"}, // the struck, gray text
		{"- [x] a", "38;5;244m1 of 1 done"},
		{"- [ ] a", "38;5;244m○"},
		{"> q", "38;5;212m┃"}, // the bar
		{"> q", "3;38;5;244"}, // the text, in italic
		{"---", "38;5;96"},
	}
	for _, tc := range tests {
		if got := strings.Join(renderMarkdown(tc.in, 20, numbersInk), "\n"); !strings.Contains(got, tc.sub) {
			t.Errorf("%q: %q lacks %q", tc.in, got, tc.sub)
		}
	}
	if got := strings.Join(renderMarkdown("# T", 20, numbersInk), ""); strings.Contains(got, "38;5;212") {
		t.Errorf("h1 has a pink mark: %q", got)
	}
	if got := strings.Join(renderMarkdown("- [ ] a", 20, numbersInk), ""); strings.Contains(got, "38;5;42") {
		t.Errorf("open task is green: %q", got)
	}
}

func TestRenderMarkdownBlocksWidth(t *testing.T) {
	in := "# 全角の見出しがとても長くなる\n- 親の項目 全角の文章が長く続いて折り返す\n  - 子の項目 全角の文章が長く続いて折り返す\n    - [x] 孫のタスク 全角の文章が長く続く\n> 引用の文章も全角で長く続いて折り返します\n---\n1. 番号 https://example.com/aaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, nm := range []numberStyle{numbersInk, numbersBadge} {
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
		{"code", "```\nfoo\n  bar\n```", 12, []string{" 1  foo     ", " 2    bar   "}},
		{"code line numbers align", "```\n1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n```", 10, []string{
			"  1  1    ", "  2  2    ", "  3  3    ", "  4  4    ", "  5  5    ", "  6  6    ", "  7  7    ", "  8  8    ", "  9  9    ", " 10  10   "}},
		{"code lang", "a\n```go\nx := 1\n```\nb", 14, []string{"  a", "", "  go          ", " 1  x := 1    ", "", "  b"}},
		{"code lang no room", "```go\nabcdefghij\n```", 14, []string{"  go          ", " 1  abcdefghij"}},
		{"code cut", "```\nabcdefghijkl\n```", 8, []string{" 1  abc…"}},
		{"code keeps markup", "```\n# no **bold** <!-- x -->\n```", 34, []string{" 1  # no **bold** <!-- x -->      "}},
		{"code lang cut", "```golang\nx\n```", 8, []string{"  gola… ", " 1  x   "}},
		{"code unclosed", "```\nx", 8, []string{" 1  x   "}},
		{"code no room for numbers", "```\nx\n```", 6, []string{"  x   "}},
		{"code tab", "```\n\tx\n```", 10, []string{" 1      x "}},
		{"code empty lang only", "```go\n```", 6, []string{"  go  ", "      "}},
		{"code path", "```go cmd/main.go\nx\n```", 24, []string{"  go  cmd/main.go       ", " 1  x                   "}},
		{"code path cut", "```go cmd/main.go\nx\n```", 12, []string{"  go  cmd/… ", " 1  x       "}},
		{"code empty", "```\n```", 4, []string{"    "}},
		{"table", "| a | bb |\n|---|---|\n| c | d |", 40, []string{" a  bb ", " c  d  "}},
		{"table cut", "| aaaaaa | b |\n|---|---|\n| cccccc | d |", 9, []string{" aaa…  b ", " ccc…  d "}},
		{"table inline", "| **a** |\n|---|\n| `c` |", 20, []string{" a   ", " \u00a0c\u00a0 "}},
		{"table not a table", "a | b\nc", 20, []string{"  a | b", "  c"}},
		{"table short row", "| a | b |\n|---|---|\n| c |", 20, []string{" a  b ", " c    "}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := plainLines(renderMarkdown(tc.in, tc.w, numbersInk))
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenderMarkdownCodeAndTablesColor(t *testing.T) {
	code := strings.Join(renderMarkdown("```go\nx\n```", 12, numbersInk), "\n")
	for _, s := range []string{"48;2;35;39;49", "38;5;244", "48;5;212"} {
		if !strings.Contains(code, s) {
			t.Errorf("code box lacks %q: %q", s, code)
		}
	}
	tab := strings.Join(renderMarkdown("| a |\n|---|\n| b |", 12, numbersInk), "\n")
	for _, s := range []string{"1;38;5;212;48;2;74;42;64"} {
		if !strings.Contains(tab, s) {
			t.Errorf("table lacks %q: %q", s, tab)
		}
	}
}

func TestRenderMarkdownCodeAndTablesWidth(t *testing.T) {
	in := "```go\n全角のコード行がとても長く続いて、枠に入りきらない場合\nshort\n```\n\n" +
		"| 見出し一 | header two | 三 |\n|---|:-:|--:|\n| 全角のセルがとても長い | https://example.com/aaaaaaaaaaaaaaaaaaaaaaaa | x |\n| a | [リンク](https://x.example/a) | y |\n"
	for _, w := range []int{60, 40, 20, 12, 5, 1} {
		for _, l := range renderMarkdown(in, w, numbersInk) {
			if got := ansi.StringWidth(l); got > w {
				t.Errorf("w=%d: line %q is %d wide", w, strip(l), got)
			}
		}
	}
	// Code boxes are full width.
	for _, l := range renderMarkdown("```\nab\n```", 20, numbersInk) {
		if ansi.StringWidth(l) != 20 {
			t.Errorf("box line %q is not 20 wide", strip(l))
		}
	}
}

func TestRenderMarkdownNarrow(t *testing.T) {
	// A number wider than the width keeps the first character of the text.
	for _, nm := range []numberStyle{numbersInk, numbersBadge} {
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
			for _, l := range renderMarkdown(in, w, numbersInk) {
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
		for _, l := range renderMarkdown(c.in, c.w, numbersInk) {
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
	got := plainLines(renderMarkdown(in, 40, numbersInk))
	if joined := strings.ReplaceAll(strings.Join(got, ""), "  ", ""); joined != in {
		t.Fatalf("lost text: got %d bytes, want %d", len(joined), len(in))
	}
}

func TestRenderMarkdownQuoteInListNarrow(t *testing.T) {
	in := "- a\n  > quoted words that wrap over lines"
	for w := 3; w <= 9; w++ {
		lines := renderMarkdown(in, w, numbersInk)
		for i, l := range lines {
			if got := ansi.StringWidth(l); got > w {
				t.Errorf("w=%d: line %q is %d wide", w, strip(l), got)
			}
			// The item line has no bar; every line of the quote has one.
			if has := strings.Contains(strip(l), "┃"); has != (i > 0) {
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
	got := plainLines(renderMarkdown(unclosedComments(n), 40, numbersInk))
	if len(got) != n+1 {
		t.Fatalf("got %d lines, want %d", len(got), n+1)
	}
	if got[0] != "  a <!-- b" || got[n] != "  end" {
		t.Errorf("lines changed: first %q, last %q", got[0], got[n])
	}
}

func BenchmarkRenderMarkdownUnclosedComments(b *testing.B) {
	text := unclosedComments(5000)
	for i := 0; i < b.N; i++ {
		renderMarkdown(text, 40, numbersInk)
	}
}

// bareText is the text of lines without colors, the margin of a paragraph and
// the columns of the shade around an inline code.
func bareText(lines []string) string {
	var out []string
	for _, l := range plainLines(lines) {
		out = append(out, strings.TrimPrefix(strings.ReplaceAll(l, "\u00a0", ""), "  "))
	}
	return strings.Join(out, "\n")
}

func TestRenderMarkdownInlineCodeHasAColumnOfShadeOnEachSide(t *testing.T) {
	got := renderMarkdown("run `go test` now", 40, numbersInk)
	if len(got) != 1 || strip(got[0]) != "  run \u00a0go test\u00a0 now" {
		t.Fatalf("got %q", plainLines(got))
	}
	want := "\x1b[38;5;210;48;2;46;36;48m\u00a0go test\u00a0\x1b[m"
	if !strings.Contains(got[0], want) {
		t.Errorf("the shade does not hold the pads: %q", got[0])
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
		got := bareText(renderMarkdown(in, 40, numbersInk))
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestRenderMarkdownUnclosedBoldLongLine(t *testing.T) {
	in := strings.Repeat("**a ", 5000) + "~~b"
	if got := renderMarkdown(in, 40, numbersInk); len(got) == 0 {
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
			got := bareText(renderMarkdown(tc.in, tc.w, numbersInk))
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

// A line full of markers that never close is read in linear time. This takes
// no clock, which a busy runner would skew: it sets one line of about a quarter
// megabyte for each kind of marker and renders it once. A linear reader takes
// about 0.05s per kind (0.4s with -race); a quadratic one needs far longer, so
// it runs out of a deadline set far above any noise (10s: about 200 times the
// linear time, 25 times with -race), which is not a measurement. The output is
// checked too:
// markers that cannot open a span stay as written and no line is wider than the screen.
func TestMarkdownLinearOnUnclosed(t *testing.T) {
	const w, reps = 80, 50000
	units := []string{"** a ", "~~ a ", "`` a ", "` a ``", "**a ", "~~a ", "`a ", "`a <!-- ", "<!-- `a "}
	for _, unit := range units {
		line := strings.Repeat(unit, reps)
		done := make(chan []string, 1)
		go func() { done <- renderMarkdown(line, w, numbersInk) }()
		var got []string
		select {
		case got = <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("%q: not rendered in 10s (about 0.05s when linear, 0.4s with -race)", unit)
		}
		if len(got) == 0 {
			t.Fatalf("%q: no output", unit)
		}
		for _, l := range got {
			if ansi.StringWidth(l) > w {
				t.Fatalf("%q: line of width %d on a screen of %d", unit, ansi.StringWidth(l), w)
			}
		}
		// Only these never open a span (a space follows the marker), so
		// their markers must all survive; the other units may pair up.
		if unit == "** a " || unit == "~~ a " {
			if n := strings.Count(bareText(got), unit[:2]); n != reps {
				t.Errorf("%q: %d markers in the output, want %d", unit, n, reps)
			}
		}
	}
}

func TestInkIsNotAStateColor(t *testing.T) {
	colors := []color.Color{colorBlue, colorLightBlue, colorYellow, colorGreen, colorGray, colorWhite, colorFaint, colorSelected}
	for _, sec := range state.Sections() {
		strong, faint := headerColors(sec)
		colors = append(colors, strong, faint)
	}
	for name, ink := range map[string]color.Color{
		"pink": inkPink, "dim pink": inkPinkDim, "light pink": inkPinkLight, "body": inkBody, "link": inkLink,
		"number text": inkNumberText, "number ground": inkNumberGround,
		"h1 ground": inkH1Ground, "h1 text": inkH1Text, "table head": inkTableHead, "table row": inkTableRow,
		"code": inkCodeFg, "code ground": inkCodeGround, "code block": inkCodeBlock,
	} {
		for _, c := range colors {
			if ink == c {
				t.Errorf("%s is the same as a state color %v", name, c)
			}
		}
	}
}

func TestRenderMarkdownEveryElementAt40Columns(t *testing.T) {
	in := "# 全角の見出しがとても長く続いて折り返す\n## Second heading that is longer than forty columns wide\n### Third\n" +
		"text `code span that is long enough to wrap around` and ![a picture with a long alt text](https://x.example/i.png)\n\n" +
		"1. numbered item that is long enough to wrap around the line\n- [x] done task that is long enough to wrap around the line\n- [ ] open\n\n" +
		"> quote that is long enough to wrap around the line, and more\n\n---\n\n" +
		"```golang\nline one is long enough to be cut at the right edge of the box\nshort\n```\n\n" +
		"| header one | header two | header three |\n|---|---|---|\n| a long cell that makes the table wide | b | cc |\n"
	for _, w := range []int{40, 30, 20, 10} {
		for _, nm := range []numberStyle{numbersInk, numbersBadge} {
			for _, l := range renderMarkdown(in, w, nm) {
				if got := ansi.StringWidth(l); got > w {
					t.Errorf("w=%d: %q is %d wide", w, strip(l), got)
				}
			}
		}
	}
}

func TestRenderMarkdownIssueReferenceIsViolet(t *testing.T) {
	got := strings.Join(renderMarkdown("see #31, not a#31 or #x", 40, numbersInk), "")
	if !strings.Contains(got, "\x1b[38;2;169;139;255m#31\x1b[m") {
		t.Errorf("#31 is not violet: %q", got)
	}
	if strings.Count(got, "38;2;169;139;255") != 1 {
		t.Errorf("a #31 that is not a reference is violet: %q", got)
	}
}

func TestRenderMarkdownDoneTaskIsStruckAndGray(t *testing.T) {
	got := strings.Join(renderMarkdown("- [x] done **bold** and `c`", 40, numbersInk), "")
	if !strings.Contains(got, "38;5;244;9md") || !strings.Contains(got, "38;5;244;9mb") || strings.Contains(got, "38;5;255") {
		t.Errorf("done text: %q", got)
	}
	if !strings.Contains(got, "48;2;46;36;48") {
		t.Errorf("code lost its shade: %q", got)
	}
}

func TestRenderMarkdownTableRowGrounds(t *testing.T) {
	ls := renderMarkdown("| a |\n|---|\n| b |\n| c |\n| d |", 12, numbersInk)
	if len(ls) != 4 {
		t.Fatalf("got %q", plainLines(ls))
	}
	for i, want := range []bool{false, false, true, false} { // the head, then every second row
		head := strings.Contains(ls[i], "48;2;74;42;64")
		row := strings.Contains(ls[i], "48;2;33;37;46")
		if i == 0 && !head || i > 0 && head {
			t.Errorf("row %d: head ground = %v", i, head)
		}
		if i > 0 && row != want {
			t.Errorf("row %d: lighter ground = %v", i, row)
		}
	}
}

func TestRenderMarkdownH1KeepsInlineInTheBand(t *testing.T) {
	got := renderMarkdown("# a `c` ~~s~~ [l](https://x.example/a)", 40, numbersInk)[0]
	for _, sub := range []string{"48;2;46;36;48", ";9m", "\x1b]8;;https://x.example/a\a", "38;2;169;139;255;48;2;58;31;56"} {
		if !strings.Contains(got, sub) {
			t.Errorf("h1 lacks %q: %q", sub, got)
		}
	}
}

func TestRenderMarkdownIsTheSameTwice(t *testing.T) {
	in := "# T\n- [x] a\n\n- [ ] b\n```go x\n```\n"
	a := strings.Join(renderMarkdown(in, 30, numbersInk), "\n")
	b := strings.Join(renderMarkdown(in, 30, numbersInk), "\n")
	if a != b {
		t.Errorf("not the same:\n%q\n%q", a, b)
	}
}

const gapDoc = "# Title\n\nintro line\nsecond line\n\n## Steps\n### Sub\n\n1. one\n   - nested\n     - deeper\n2. two\n\n- [x] done\n- [ ] todo\n> quote\n```go\nx := 1\n```\n| a | b |\n|---|---|\n| 1 | 2 |\n![alt](https://x.example/i.png)\n---\n## Last\n\n\n\n\nend"

// The blank lines of a text: none at the start or the end, one between
// blocks, two before an h2 and an h3, and never three in a row.
func TestRenderMarkdownBlankLines(t *testing.T) {
	for _, w := range []int{80, 40, 20, 8} {
		got := plainLines(renderMarkdown(gapDoc, w, numbersInk))
		if got[0] == "" || got[len(got)-1] == "" {
			t.Errorf("w=%d: blank at the start or the end: %q", w, got)
		}
		run := 0
		for _, l := range got {
			if strings.TrimSpace(l) == "" {
				run++
			} else {
				run = 0
			}
			if run > 2 {
				t.Fatalf("w=%d: three blank lines in a row:\n%s", w, strings.Join(got, "\n"))
			}
			if ansi.StringWidth(l) > w {
				t.Errorf("w=%d: %q is wider", w, l)
			}
		}
	}
	got := strings.Join(plainLines(renderMarkdown(gapDoc, 40, numbersInk)), "\n")
	for _, sub := range []string{"second line\n\n\n  Steps\n  ─────\n\n\n  Sub\n\n  1  one", "  2  two\n\n  ✓  done", "1 of 2 done\n\n  ┃ quote\n\n  go "} {
		if !strings.Contains(got, sub) {
			t.Errorf("lacks %q:\n%s", sub, got)
		}
	}
}

// bodySGR is the lavender of the text of a Markdown (inkBody).
const bodySGR = "38;2;200;184;236"

func TestRenderMarkdownTextIsLavender(t *testing.T) {
	for _, nm := range []numberStyle{numbersInk, numbersBadge} {
		for _, tc := range []struct{ name, in, text string }{
			{"paragraph", "plain words", "\x1b[" + bodySGR + "mplain words\x1b[m"},
			{"bullet", "- an item", "\x1b[" + bodySGR + "man item\x1b[m"},
			{"ordered", "1. an item", "\x1b[" + bodySGR + "man item\x1b[m"},
			{"task", "- [ ] open task", "\x1b[" + bodySGR + "mopen task\x1b[m"},
			{"continuation", "- one\n  more", "\x1b[" + bodySGR + "mmore\x1b[m"},
			{"table cell", "| h |\n|---|\n| cell |", "\x1b[" + bodySGR + "mcell"},
			{"html", "<p>in a tag</p>", "\x1b[" + bodySGR + "min a tag\x1b[m"},
		} {
			got := strings.Join(renderMarkdown(tc.in, 40, nm), "\n")
			if !strings.Contains(got, tc.text) {
				t.Errorf("%s: text is not lavender: %q", tc.name, got)
			}
		}
	}
}

func TestRenderMarkdownLavenderOnAGround(t *testing.T) {
	// The second row of a table has a ground: the text keeps its lavender on it.
	ls := renderMarkdown("| a |\n|---|\n| b |\n| c |", 12, numbersInk)
	if !strings.Contains(ls[2], bodySGR+";48;2;33;37;46mc") {
		t.Errorf("lavender lost on the row ground: %q", ls[2])
	}
}

func TestRenderMarkdownLavenderStaysInTheText(t *testing.T) {
	for _, tc := range []struct{ name, in string }{
		{"code block", "```\nplain code\n```"},
		{"go code", "```go\nx := y\n```"},
		{"inline code", "`c`"},
		{"h1", "# Title"},
		{"h2", "## Title"},
		{"h3", "### Title"},
		{"bold", "**b**"},
		{"em", "_e_"},
		{"strike", "~~s~~"},
		{"link", "[t](https://x.example/a)"},
		{"reference", "#31"},
		{"quote", "> quoted"},
		{"done task", "- [x] done"},
		{"rule", "---"},
	} {
		got := strings.Join(renderMarkdown(tc.in, 40, numbersInk), "\n")
		if strings.Contains(got, bodySGR) {
			t.Errorf("%s is lavender: %q", tc.name, got)
		}
	}
}

func TestRenderMarkdownLinkIsNotTheText(t *testing.T) {
	got := strings.Join(renderMarkdown("see [t](https://x.example/a) and #31", 40, numbersInk), "")
	if !strings.Contains(got, "\x1b[4;38;2;169;139;255;4mt") {
		t.Errorf("link is not underlined violet: %q", got)
	}
	if !strings.Contains(got, "\x1b[38;2;169;139;255m#31") {
		t.Errorf("reference is not violet: %q", got)
	}
	if inkLink == inkBody {
		t.Error("a link has the color of the text")
	}
}
