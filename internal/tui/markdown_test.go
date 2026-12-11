package tui

import (
	"strings"
	"testing"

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
