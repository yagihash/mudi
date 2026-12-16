package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func plainLines(ls []string) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = strip(l)
	}
	return out
}

func TestPlanMarkdownPlain(t *testing.T) {
	tests := []struct {
		name, in string
		w        int
		want     []string
	}{
		{"h1 band", "# Title", 20, []string{"  Title             "}},
		{"h2 rule", "## Steps", 20, []string{"  Steps", "  " + strings.Repeat("─", 5)}},
		{"h3", "### Sub", 20, []string{"  Sub"}},
		{"number badge", "1. first", 20, []string{"   1  first"}},
		{"number hang", "1. aaa bbb ccc\n\n2. ddd", 10, []string{"   1  aaa", "      bbb", "      ccc", "   2  ddd"}},
		{"number continuation", "1. one\n   more text here\n2. two", 12, []string{"   1  one", "      more", "      text", "      here", "   2  two"}},
		{"bold", "a **b** c", 20, []string{"  a b c"}},
		{"code", "run `go test` now", 30, []string{"  run \u00a0go test\u00a0 now"}},
		{"em", "a _b_ and *c*", 30, []string{"  a b and c"}},
		{"unclosed", "a **b and `c and _d", 30, []string{"  a **b and `c and _d"}},
		{"snake", "use snake_case_name here", 30, []string{"  use snake_case_name here"}},
		{"bullet", "- one\n* two three four", 10, []string{"  • one", "  • two", "    three", "    four"}},
		{"link", "see [the docs](https://x.example/a) ok", 40, []string{"  see the docs ok"}},
		{"paragraph", "plain\nlines", 20, []string{"  plain", "  lines"}},
		{"control", "a\x1b[31mred\x07", 20, []string{"  a[31mred"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := plainLines(planMarkdown(tc.in, tc.w))
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPlanMarkdownColor(t *testing.T) {
	tests := []struct {
		in   string
		subs []string
	}{
		{"# T", []string{"\x1b[1;"}},
		{"1. x", []string{"\x1b[1;"}},
		{"**b**", []string{"\x1b[1;"}},
		{"`c`", []string{"48;2;46;36;48"}},
		{"_e_", []string{"38;5;244"}},
		{"## H", []string{"38;5;96", "38;5;212"}},
	}
	for _, tc := range tests {
		got := strings.Join(planMarkdown(tc.in, 40), "\n")
		for _, s := range tc.subs {
			if !strings.Contains(got, s) {
				t.Errorf("%q: %q lacks %q", tc.in, got, s)
			}
		}
	}
	if got := strings.Join(planMarkdown("plain", 40), ""); got != "  \x1b[38;2;200;184;236mplain\x1b[m" {
		t.Errorf("plain text is not only lavender: %q", got)
	}
	if got := strings.Join(planMarkdown("1. x", 40), ""); strings.Contains(got, "48;5;220") || !strings.Contains(got, "48;2;61;49;87") {
		t.Errorf("number badge is not violet: %q", got)
	}
}

func TestPlanMarkdownWidth(t *testing.T) {
	in := "# 全角の見出しがとても長くなる場合の確認用です\n## 二番目の見出しがやはり長い文章になります\n" +
		"1. 全角を含む番号つきの項目で、折り返しても札の右にそろうことを確かめます。\n   続きの段落もそろいます。\n\n" +
		"2. second with a verylongwordthatcannotfitinthelineatallwhatsoeverrrrrrrrrrrrrrrrrr and `code spans` too\n" +
		"- 箇条書き **太字の項目** と _斜体_ の文章を折り返す\n" +
		"普通の段落も [リンクの文字](https://example.com/very/long/url) を含めて折り返します。"
	for _, w := range []int{60, 30, 12, 8} {
		for _, l := range planMarkdown(in, w) {
			if got := ansi.StringWidth(l); got > w {
				t.Errorf("w=%d: line %q is %d wide", w, strip(l), got)
			}
		}
	}
	ls := plainLines(planMarkdown(in, 60))
	hung := 0
	for i, l := range ls {
		if strings.HasPrefix(l, "   1  ") || strings.HasPrefix(l, "   2  ") {
			for _, next := range ls[i+1:] {
				if next == "" || strings.HasPrefix(next, "   2 ") || strings.HasPrefix(next, "  •") {
					break
				}
				if !strings.HasPrefix(next, "      ") {
					t.Errorf("continuation not hung: %q", next)
				}
				hung++
			}
		}
	}
	if hung == 0 {
		t.Error("no continuation lines were checked")
	}
}

func TestPlanMarkdownRule(t *testing.T) {
	for _, w := range []int{8, 20, 60} {
		ls := plainLines(planMarkdown("## Heading", w))
		last := ls[len(ls)-1]
		widest := 0
		for _, l := range ls[:len(ls)-1] {
			widest = max(widest, ansi.StringWidth(l))
		}
		if want := "  " + strings.Repeat("─", widest-2); last != want {
			t.Errorf("w=%d: line under the heading is %q, want %q", w, last, want)
		}
	}
}
