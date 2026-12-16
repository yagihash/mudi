package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestRenderMarkdownHTMLTagsAreNotShown(t *testing.T) {
	tests := []struct {
		name, in string
		w        int
		want     []string
	}{
		{"sub", "H<sub>2</sub>O", 20, []string{"  H2O"}},
		{"sup small", "x<sup>2</sup> <small>y</small>", 20, []string{"  x2 y"}},
		{"bold em strike", "<b>a</b> <strong>b</strong> <i>c</i> <em>d</em> <s>e</s> <del>f</del> <strike>g</strike>", 40, []string{"  a b c d e f g"}},
		{"code kbd", "press <kbd>Ctrl</kbd> and <code>x</code>", 40, []string{"  press Ctrl and x"}},
		{"upper case", "<B>a</B> <SUB>b</SUB>", 20, []string{"  a b"}},
		{"attributes", `<b class="x" id='y' hidden>a</b>`, 20, []string{"  a"}},
		{"unclosed", "<b>a b", 20, []string{"  a b"}},
		{"closing without opener", "a</b> b</sub>", 20, []string{"  a b"}},
		{"link", `<a href="https://x.example/a">docs</a>`, 20, []string{"  docs"}},
		{"link without href", `<a name="top">docs</a>`, 20, []string{"  docs"}},
		{"img", `<img alt="logo" src="https://x.example/l.png">`, 20, []string{"  image: logo"}},
		{"img no alt", `a <img src="https://x.example/l.png"/> b`, 20, []string{"  a image b"}},
		{"br", "a<br>b<br/>c<br />d", 20, []string{"  a", "  b", "  c", "  d"}},
		{"br twice", "a<br><br>b", 20, []string{"  a", "  ", "  b"}},
		{"hr", "a\n<hr>\nb", 20, []string{"  a", "", "━━━━━━━━━━━━━━━━━━━━", "", "  b"}},
		{"unknown tags", "<foo bar=1>a</foo> <span>b</span><center>c</center>", 20, []string{"  a bc"}},
		{"div centered", "<div align=\"center\">\n\nhello\n\n</div>\nafter", 20, []string{"  hello", "", "  after"}},
		{"div one line", "a\n<div>b</div>\nc", 20, []string{"  a", "", "  b", "", "  c"}},
		{"p", "a\n<p>b</p>\nc", 20, []string{"  a", "", "  b", "", "  c"}},
		{"table tags", "<table><tr><td>a</td><td>b</td></tr></table>", 20, []string{"  ab"}},
		{"less than", "a < b and a <- b and 1<2", 30, []string{"  a < b and a <- b and 1<2"}},
		{"bare angle", "x <y", 20, []string{"  x <y"}},
		{"autolink stays", "<https://x.example/a>", 30, []string{"  <https://x.example/a>"}},
		{"unclosed quote stays", `<a href="x>t`, 20, []string{`  <a href="x>t`}},
		{"in code span", "`<b>x</b>` and <b>y</b>", 30, []string{"  <b>x</b> and y"}},
		{"in fence", "```html\n<b>x</b>\n```", 30, []string{"  html", " 1  <b>x</b>"}},
		{"with markdown", "<b>**a**</b> `c` <sub>_e_</sub>", 30, []string{"  a c e"}},
		{"control", "<b>a\x1b]8;;x\x07</b>", 20, []string{"  a]8;;x"}},
		{"comment", "a <!-- <b> --> <b>b</b>", 20, []string{"  a  b"}},
		{"in list", "- <b>a</b>\n- b<br>c", 20, []string{"  • a", "  • b", "    c"}},
		{"in quote", "> a<br>b", 20, []string{"  ┃ a", "  ┃ b"}},
		{"in heading", "## a <sub>b</sub>", 20, []string{"  a b", "  ───"}},
		{"list item div", "- item <div>x</div>", 30, []string{"  • item x"}},
		{"list item p", "1. a <p>b</p>", 30, []string{"  1  a b"}},
		{"list item details", "- a <details>b</details>\n- c", 30, []string{"  • a b", "  • c"}},
		{"code hr", "<code><hr></code>", 30, []string{"  <hr>"}},
		{"kbd br", "a <kbd><br></kbd> b", 30, []string{"  a <br> b"}},
		{"code div between", "a <code>x <div> y</code> <div>z</div>", 40, []string{"  a x <div> y", "", "  z"}},
		{"in table", "| a<br>b | <b>c</b> |\n|---|---|\n| <kbd>d</kbd> | e |", 30, []string{" a b  c ", " d  e "}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := plainLines(renderMarkdown(tc.in, tc.w, numbersInk))
			for i := range got {
				got[i] = strings.ReplaceAll(got[i], " ", "")
				if tc.name == "in table" || tc.name == "in fence" {
					got[i] = strings.TrimRight(got[i], " ")
				}
			}
			want := tc.want
			if tc.name == "in table" || tc.name == "in fence" {
				want = make([]string, len(tc.want))
				for i, l := range tc.want {
					want[i] = strings.TrimRight(l, " ")
				}
			}
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Fatalf("got %q, want %q", got, want)
			}
		})
	}
}

// folded is a details heading at 40 columns: the note is at the right edge.
func folded(left string) string {
	const note = "(folded on GitHub)"
	return left + strings.Repeat(" ", 40-len([]rune(left))-len(note)) + note
}

func TestRenderMarkdownDetails(t *testing.T) {
	tests := []struct {
		name, in string
		want     []string
	}{
		{"summary", "<details>\n<summary>More</summary>\n\nbody\n\n</details>", []string{folded("  ▸ More"), "", "  body"}},
		{"one line", "<details><summary>More</summary>body</details>", []string{folded("  ▸ More"), "", "  body"}},
		{"no summary", "<details>\n\nbody\n</details>", []string{folded("  ▸ Details"), "", "  body"}},
		{"upper case", "<DETAILS><SUMMARY>More</SUMMARY>\nbody\n</DETAILS>", []string{folded("  ▸ More"), "", "  body"}},
		{"markup in summary", "<details><summary><b>Big</b> <i>c</i></summary>\nx", []string{folded("  ▸ Big c"), "", "  x"}},
		{"unclosed details", "<details>\n<summary>S</summary>\nx", []string{folded("  ▸ S"), "", "  x"}},
		{"empty", "<details></details>", []string{folded("  ▸ Details")}},
		{"code inside", "<details><summary>S</summary>\n\n```go\nx := 1\n```\n\n</details>", []string{folded("  ▸ S"), "", "  go", " 1  x := 1"}},
		{"stray summary", "<summary>S</summary>\nx", []string{"  ▸ S", "", "  x"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := plainLines(renderMarkdown(tc.in, 40, numbersInk))
			for i := range got {
				got[i] = strings.TrimRight(strings.ReplaceAll(got[i], "\u00a0", ""), " ")
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("long title puts the note under it", func(t *testing.T) {
		got := plainLines(renderMarkdown("<details><summary>xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx</summary>", 40, numbersInk))
		if len(got) != 2 || !strings.HasSuffix(got[1], "(folded on GitHub)") || strings.Contains(got[0], "folded") {
			t.Fatalf("got %q", got)
		}
	})
}

func TestRenderMarkdownHTMLColor(t *testing.T) {
	tests := []struct {
		in   string
		subs []string
	}{
		{"<sub>x</sub>", []string{"38;5;244"}},
		{"<b>x</b>", []string{"\x1b[1;"}},
		{"<i>x</i>", []string{"\x1b[3;"}},
		{"<s>x</s>", []string{";9m"}},
		{"<kbd>x</kbd>", []string{"38;5;210", "48;2;46;36;48"}},
		{`<a href="https://x.example/a">t</a>`, []string{"\x1b[4;", "38;2;169;139;255", "\x1b]8;;https://x.example/a\a", "\x1b]8;;\a"}},
		{`<img alt="a" src="u">`, []string{"38;2;169;139;255"}},
		{"<details><summary>S</summary>", []string{"38;5;212", "\x1b[1;", "38;5;244"}},
	}
	for _, tc := range tests {
		got := strings.Join(renderMarkdown(tc.in, 40, numbersInk), "\n")
		for _, s := range tc.subs {
			if !strings.Contains(got, s) {
				t.Errorf("%q: %q lacks %q", tc.in, got, s)
			}
		}
		if strings.Contains(ansi.Strip(got), "<") {
			t.Errorf("%q: a tag is shown: %q", tc.in, ansi.Strip(got))
		}
	}
	// A link whose href cannot be opened is underlined only.
	got := strings.Join(renderMarkdown(`<a href="file:///etc/passwd">t</a>`, 40, numbersInk), "")
	if strings.Contains(got, "\x1b]8") {
		t.Errorf("non-http link opened: %q", got)
	}
}

func TestRenderMarkdownHTMLIsTheSameTwiceAndFits(t *testing.T) {
	in := "<div align=\"center\">\n<img alt=\"a very long alt text for a picture\" src=\"x\">\n</div>\n\n" +
		"<details><summary>A summary that is long enough to wrap around</summary>\n\n" +
		"text <kbd>ctrl-c</kbd> with <sub>small words that go on</sub> and <br> a break, <a href=\"https://x.example/\">a link that wraps</a>\n\n<hr>\n</details>\n\n" +
		"| <b>h</b> | h2 |\n|---|---|\n| a<br>b | <foo>c</foo> |\n"
	for _, w := range []int{40, 30, 20, 10, 3, 1} {
		a := renderMarkdown(in, w, numbersInk)
		for _, l := range a {
			if got := ansi.StringWidth(l); got > w {
				t.Errorf("w=%d: %q is %d wide", w, strip(l), got)
			}
		}
		if b := renderMarkdown(in, w, numbersInk); strings.Join(a, "\n") != strings.Join(b, "\n") {
			t.Errorf("w=%d: not the same twice", w)
		}
	}
}

func TestParseTag(t *testing.T) {
	for _, s := range []string{"<", "<>", "< b>", "<-", "<3>", "<b", `<a href="x>`, "<https://x>", "</>", "<b\n>"} {
		if _, _, ok := parseTag([]rune(s)); ok {
			t.Errorf("%q is read as a tag", s)
		}
	}
	tag, n, ok := parseTag([]rune(`<IMG Alt = "a > b" src=u.png / >rest`))
	if !ok || tag.name != "img" || tag.attrs["alt"] != "a > b" || tag.attrs["src"] != "u.png" || n != len(`<IMG Alt = "a > b" src=u.png / >`) {
		t.Errorf("got %+v %d %v", tag, n, ok)
	}
}

func TestParseInlineHTMLLinearOnUnclosed(t *testing.T) {
	for _, in := range []string{
		strings.Repeat(`<a "`, 20000),
		strings.Repeat("<b>", 20000),
		strings.Repeat("<code>", 20000),
		strings.Repeat("<details><summary>", 5000),
	} {
		renderMarkdown(in, 40, numbersInk)
	}
}

func TestRenderMarkdownHTMLTagsInHTMLCodeAreText(t *testing.T) {
	for in, inner := range map[string]string{"<code><hr></code>": "<hr>", "<kbd><br></kbd>": "<br>"} {
		got := renderMarkdown(in, 40, numbersInk)
		if len(got) != 1 {
			t.Fatalf("%q: got %q, want one line", in, got)
		}
		if !strings.Contains(got[0], "48;2;46;36;48") || !strings.Contains(ansi.Strip(got[0]), inner) {
			t.Errorf("%q: %q is not the tag as code text", in, got[0])
		}
	}
}

func TestRenderMarkdownHTMLBlockTagsInListItems(t *testing.T) {
	for _, c := range []struct {
		name, in string
		want     []string
	}{
		{"div and p", "- item <div>x</div>\n- next\n\n1. a <p>b</p>\n2. c", []string{"  • item x", "  • next", "", "  1  a b", "  2  c"}},
		{"details", "- <details><summary>S</summary>body</details>", []string{"  • S body"}},
		{"continuation", "- a\n  cont <p>b</p>", []string{"  • a", "    cont b"}},
		{"quoted", "> - a <div>b</div>\n> - c", []string{"  ┃ - a b", "  ┃ - c"}},
	} {
		for _, w := range []int{80, 40} {
			got := plainLines(renderMarkdown(c.in, w, numbersInk))
			for _, l := range got {
				if ansi.StringWidth(l) > w {
					t.Errorf("%s w=%d: %q is wider", c.name, w, l)
				}
			}
			if w == 80 {
				for i := range got {
					got[i] = strings.TrimRight(got[i], " ")
				}
				if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
					t.Errorf("%s: got %q, want %q", c.name, got, c.want)
				}
			}
		}
	}
}
