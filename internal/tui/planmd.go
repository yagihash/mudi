package tui

import (
	"image/color"
	"regexp"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yagihash/mudi/internal/textsafe"
)

// colorCode is the faint background of an inline `code`.
var colorCode color.Color = lipgloss.Color("#2a2f3a")

// kind is how a run of text inside a line is shown.
type kind int

const (
	kindPlain kind = iota
	kindBold
	kindCode
	kindEm
)

func (k kind) style() lipgloss.Style {
	s := lipgloss.NewStyle()
	switch k {
	case kindBold:
		return s.Bold(true).Foreground(colorWhite)
	case kindCode:
		return s.Background(colorCode)
	case kindEm:
		return s.Foreground(colorGray)
	}
	return s
}

type run struct {
	text string
	kind kind
}

// parseInline turns the markers of a line (**bold**, `code`, _em_, *em*,
// [text](url)) into runs and drops them. A marker that is not closed stays as
// text.
func parseInline(s string) []run {
	var out []run
	var buf strings.Builder
	flush := func() {
		if buf.Len() > 0 {
			out = append(out, run{buf.String(), kindPlain})
			buf.Reset()
		}
	}
	rs := []rune(s)
	find := func(from int, marker string) int {
		i := strings.Index(string(rs[from:]), marker)
		if i < 0 {
			return -1
		}
		return from + len([]rune(string(rs[from:])[:i]))
	}
	for i := 0; i < len(rs); {
		r := rs[i]
		rest := string(rs[i:])
		switch {
		case strings.HasPrefix(rest, "**") && i+2 < len(rs) && !unicode.IsSpace(rs[i+2]):
			if j := find(i+2, "**"); j > i+2 {
				flush()
				out = append(out, run{string(rs[i+2 : j]), kindBold})
				i = j + 2
				continue
			}
		case r == '`':
			if j := find(i+1, "`"); j > i+1 {
				flush()
				out = append(out, run{string(rs[i+1 : j]), kindCode})
				i = j + 1
				continue
			}
		case (r == '_' || r == '*') && i+1 < len(rs) && !unicode.IsSpace(rs[i+1]) && rs[i+1] != r &&
			(r == '*' || i == 0 || !isWordRune(rs[i-1])):
			if j := closeEm(rs, i+1, r); j > 0 {
				flush()
				out = append(out, run{string(rs[i+1 : j]), kindEm})
				i = j + 1
				continue
			}
		case r == '[':
			if text, n, ok := parseLink(rs[i:]); ok {
				buf.WriteString(text)
				i += n
				continue
			}
		}
		buf.WriteRune(r)
		i++
	}
	flush()
	return out
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// closeEm is the index of the marker that closes an emphasis opened before
// from, or -1.
func closeEm(rs []rune, from int, m rune) int {
	for j := from; j < len(rs); j++ {
		if rs[j] != m || unicode.IsSpace(rs[j-1]) {
			continue
		}
		if m == '_' && j+1 < len(rs) && isWordRune(rs[j+1]) {
			continue
		}
		if m == '*' && j+1 < len(rs) && rs[j+1] == '*' {
			j++
			continue
		}
		return j
	}
	return -1
}

// parseLink reads [text](url) at the start of rs and returns the text and the
// number of runes it took.
func parseLink(rs []rune) (string, int, bool) {
	end := -1
	for j := 1; j < len(rs); j++ {
		if rs[j] == ']' {
			end = j
			break
		}
	}
	if end < 2 || end+1 >= len(rs) || rs[end+1] != '(' {
		return "", 0, false
	}
	for j := end + 2; j < len(rs); j++ {
		if rs[j] == ')' {
			return string(rs[1:end]), j + 1, true
		}
		if unicode.IsSpace(rs[j]) {
			return "", 0, false
		}
	}
	return "", 0, false
}

// glyph is one grapheme of a text to lay out.
type glyph struct {
	s    string
	w    int
	kind kind
}

func glyphs(runs []run) []glyph {
	var out []glyph
	for _, r := range runs {
		for s := r.text; s != ""; {
			g, w := ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
			s = s[len(g):]
			out = append(out, glyph{g, w, r.kind})
		}
	}
	return out
}

// layout breaks cells into lines of at most w columns, at spaces where it can
// and inside a word that is longer than a line.
func layout(cs []glyph, w int) [][]glyph {
	w = max(w, 1)
	var lines [][]glyph
	var cur []glyph
	curW := 0
	newLine := func() {
		lines = append(lines, cur)
		cur, curW = nil, 0
	}
	for i := 0; i < len(cs); {
		if cs[i].s == " " {
			if len(cur) > 0 && curW < w {
				cur = append(cur, cs[i])
				curW++
			}
			i++
			continue
		}
		j, ww := i, 0
		for j < len(cs) && cs[j].s != " " {
			ww += cs[j].w
			j++
		}
		if curW+ww > w && len(cur) > 0 {
			// Drop the spaces that end the line.
			for len(cur) > 0 && cur[len(cur)-1].s == " " {
				cur = cur[:len(cur)-1]
			}
			newLine()
		}
		for _, c := range cs[i:j] {
			if curW+c.w > w && len(cur) > 0 {
				newLine()
			}
			cur = append(cur, c)
			curW += c.w
		}
		i = j
	}
	for len(cur) > 0 && cur[len(cur)-1].s == " " {
		cur = cur[:len(cur)-1]
	}
	if len(cur) > 0 || len(lines) == 0 {
		newLine()
	}
	return lines
}

func renderCells(cs []glyph) string {
	var b strings.Builder
	for i := 0; i < len(cs); {
		j := i
		var t strings.Builder
		for j < len(cs) && cs[j].kind == cs[i].kind {
			t.WriteString(cs[j].s)
			j++
		}
		if cs[i].kind == kindPlain {
			b.WriteString(t.String())
		} else {
			b.WriteString(cs[i].kind.style().Render(t.String()))
		}
		i = j
	}
	return b.String()
}

// block lays runs out after a lead (its width is leadW) and under a hanging
// indent of indent columns for the lines after the first.
func block(lead string, indent int, runs []run, w int) []string {
	indent = min(indent, max(w-1, 0))
	lines := layout(glyphs(runs), w-indent)
	out := make([]string, len(lines))
	for i, l := range lines {
		prefix := strings.Repeat(" ", indent)
		if i == 0 && lead != "" {
			prefix = lead
		}
		out[i] = ansi.Truncate(prefix+renderCells(l), max(w, 1), "")
	}
	return out
}

var (
	headingRe = regexp.MustCompile(`^(#{1,3}) +(.*)$`)
	orderedRe = regexp.MustCompile(`^( *)(\d{1,9})[.)] +(.*)$`)
	bulletRe  = regexp.MustCompile(`^( *)[-*] +(.*)$`)
)

// planMarkdown lays the Markdown of a plan out as lines of at most w columns:
// headings, numbered and bulleted lists, **bold**, `code`, _em_ and links. It
// handles only these; every other line is a paragraph.
func planMarkdown(text string, w int) []string {
	w = max(w, 1)
	text = strings.TrimSpace(textsafe.Multiline(text))
	var out []string
	hang := 0 // the indent of the continuation of the last list item
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(strings.ReplaceAll(line, "\t", "  "), " ")
		switch {
		case line == "":
			out = append(out, "")
		case headingRe.MatchString(line):
			hang = 0
			m := headingRe.FindStringSubmatch(line)
			out = append(out, heading(len(m[1]), m[2], w)...)
		case orderedRe.MatchString(line):
			m := orderedRe.FindStringSubmatch(line)
			n := len(m[1])
			badge := style(toneNeedsInput).Bold(true).Render(" " + m[2] + " ")
			lead := strings.Repeat(" ", n) + badge + " "
			hang = n + len(m[2]) + 3
			out = append(out, block(lead, hang, parseInline(m[3]), w)...)
		case bulletRe.MatchString(line):
			m := bulletRe.FindStringSubmatch(line)
			n := len(m[1])
			hang = n + 2
			out = append(out, block(strings.Repeat(" ", n)+"• ", hang, parseInline(m[2]), w)...)
		case hang > 0 && strings.HasPrefix(line, " "):
			out = append(out, block(strings.Repeat(" ", hang), hang, parseInline(strings.TrimLeft(line, " ")), w)...)
		default:
			hang = 0
			out = append(out, block("", 0, parseInline(line), w)...)
		}
	}
	return out
}

// heading is a heading of the given level (1 to 3). A level 2 heading is
// followed by a faint rule up to the width.
func heading(level int, text string, w int) []string {
	runs := parseInline(text)
	for i := range runs {
		if runs[i].kind != kindCode {
			runs[i].kind = kindBold
		}
	}
	lines := layout(glyphs(runs), w)
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = renderCells(l)
	}
	if level != 2 {
		return out
	}
	last := len(lines) - 1
	used := 0
	for _, c := range lines[last] {
		used += c.w
	}
	if free := w - used - 1; free >= 1 {
		out[last] += " " + paint(toneFaint, strings.Repeat("─", free))
	} else {
		out = append(out, paint(toneFaint, strings.Repeat("─", w)))
	}
	return out
}
