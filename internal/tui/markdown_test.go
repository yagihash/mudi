package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestRenderMarkdownInlinePlain(t *testing.T) {
	// The first line of a long number keeps the first character of the text.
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
	got := make([]string, 0)
	for _, l := range renderMarkdown("### 全角", 1, numbersGray) {
		got = append(got, strip(l))
	}
	if strings.Join(got, "|") != "…|…" {
		t.Errorf("heading at w=1 = %q", got)
	}
	got = nil
	for _, l := range renderMarkdown("全角", 2, numbersGray) {
		got = append(got, strip(l))
	}
	if strings.Join(got, "|") != "全|角" {
		t.Errorf("text at w=2 = %q", got)
	}
}
