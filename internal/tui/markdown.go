package tui

import (
	"image/color"
	"regexp"
	"slices"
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
	kindStrike
	kindLink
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
	case kindStrike:
		return s.Strikethrough(true)
	case kindLink:
		return s.Underline(true)
	}
	return s
}

type run struct {
	text string
	kind kind
	url  string // kindLink: where the OSC 8 link goes; "" is underlined only
}

// numberStyle is how the number of an ordered list item is shown.
type numberStyle int

const (
	numbersGray  numberStyle = iota // a gray "1."
	numbersBadge                    // a bold black number on a yellow ground
)

// parseInline turns the markers of a line (**bold**, `code`, _em_, *em*,
// [text](url)) into runs and drops them. A marker that is not closed stays as
// text.
func parseInline(s string) []run { return parseInlineSteps(s, nil) }

// parseInlineSteps is parseInline that adds the steps it takes to *steps (when
// not nil), so that a test can see how the work grows with the line.
func parseInlineSteps(s string, steps *int) []run {
	var out []run
	var buf strings.Builder
	flush := func() {
		if buf.Len() > 0 {
			out = append(out, run{text: buf.String()})
			buf.Reset()
		}
	}
	rs := []rune(s)
	// Where the next closing marker or code span run is, found once for the
	// whole line (and only when the line has the opener), so that a line full
	// of markers that never close is read in linear time.
	var nextBold, nextStrike, spanClose []int
	hasMarker := func(i int, marker string) bool {
		return i+1 < len(rs) && rs[i] == rune(marker[0]) && rs[i+1] == rune(marker[1])
	}
	for i := 0; i < len(rs); {
		step(steps)
		r := rs[i]
		switch {
		case hasMarker(i, "**") && i+2 < len(rs) && !unicode.IsSpace(rs[i+2]):
			if nextBold == nil {
				nextBold = nextPair(rs, '*', steps)
			}
			if j := nextBold[i+2]; j > i+2 {
				flush()
				out = append(out, run{text: string(rs[i+2 : j]), kind: kindBold})
				i = j + 2
				continue
			}
		case hasMarker(i, "~~") && i+2 < len(rs) && !unicode.IsSpace(rs[i+2]):
			if nextStrike == nil {
				nextStrike = nextPair(rs, '~', steps)
			}
			if j := nextStrike[i+2]; j > i+2 {
				flush()
				out = append(out, run{text: string(rs[i+2 : j]), kind: kindStrike})
				i = j + 2
				continue
			}
		case r == '`':
			if spanClose == nil {
				spanClose = codeSpanCloses(len(rs), func(i int) bool { return rs[i] == '`' }, steps)
			}
			n := backtickCount(rs, i)
			if c := spanClose[i]; c >= 0 {
				flush()
				out = append(out, run{text: codeSpanText(string(rs[i+n : c])), kind: kindCode})
				i = c + n
				continue
			}
			// No closing run: the backticks are text.
			buf.WriteString(string(rs[i : i+n]))
			i += n
			continue
		case (r == '_' || r == '*') && i+1 < len(rs) && !unicode.IsSpace(rs[i+1]) && rs[i+1] != r &&
			(r == '*' || i == 0 || !isWordRune(rs[i-1])):
			if j := closeEm(rs, i+1, r); j > 0 {
				flush()
				out = append(out, run{text: string(rs[i+1 : j]), kind: kindEm})
				i = j + 1
				continue
			}
		case r == '!' && i+1 < len(rs) && rs[i+1] == '[':
			if alt, _, n, ok := parseLink(rs[i+1:], true); ok {
				flush()
				out = append(out, run{text: "[image: " + alt + "]", kind: kindEm})
				i += 1 + n
				continue
			}
		case r == '[':
			if text, url, n, ok := parseLink(rs[i:], false); ok {
				flush()
				out = append(out, run{text: text, kind: kindLink, url: openableURL(url)})
				i += n
				continue
			}
		case (r == 'h') && (i == 0 || !isWordRune(rs[i-1])):
			if n := bareURLLen(rs[i:]); n > 0 {
				flush()
				u := string(rs[i : i+n])
				out = append(out, run{text: u, kind: kindLink, url: openableURL(u)})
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

// nextPair returns, for each index from, the first j >= from where rs[j] and
// rs[j+1] are both m, or -1 (len(rs)+1 entries).
func nextPair(rs []rune, m rune, steps *int) []int {
	next := make([]int, len(rs)+1)
	next[len(rs)] = -1
	for j := len(rs) - 1; j >= 0; j-- {
		step(steps)
		next[j] = next[j+1]
		if rs[j] == m && j+1 < len(rs) && rs[j+1] == m {
			next[j] = j
		}
	}
	return next
}

// backtickCount is the length of the run of backticks that starts at rs[i].
func backtickCount(rs []rune, i int) int {
	n := 0
	for i+n < len(rs) && rs[i+n] == '`' {
		n++
	}
	return n
}

// step counts one unit of work in *steps, when there is a counter.
func step(steps *int) {
	if steps != nil {
		*steps++
	}
}

// codeSpanCloses is the one place that decides where a code span ends, for
// parseInline (over runes) and proseLine (over bytes): isTick says whether
// index i of a text of n elements is a backtick. It returns, for each index i
// of a backtick, the start of the first run of exactly as many backticks as
// the run at i has, after that run, or -1 (as in CommonMark, a longer or
// shorter run is code). It reads the text once, from the end, so a line full
// of backticks that never close is read in linear time.
func codeSpanCloses(n int, isTick func(i int) bool, steps *int) []int {
	closes := make([]int, n)
	last := map[int]int{} // run length -> start of the nearest maximal run after
	count := 0            // length of the backtick run that starts at i
	for i := n - 1; i >= 0; i-- {
		step(steps)
		if !isTick(i) {
			count = 0
			closes[i] = -1
			continue
		}
		count++
		if c, ok := last[count]; ok {
			closes[i] = c
		} else {
			closes[i] = -1
		}
		if i == 0 || !isTick(i-1) {
			last[count] = i
		}
	}
	return closes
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

// parseLink reads [text](url) at the start of rs and returns the text, the url
// and the number of runes it took. The text of a link is not empty; the alt of
// an image may be.
func parseLink(rs []rune, image bool) (text, url string, n int, ok bool) {
	end := -1
	for j := 1; j < len(rs); j++ {
		if rs[j] == ']' {
			end = j
			break
		}
	}
	if end < 1 || (end < 2 && !image) || end+1 >= len(rs) || rs[end+1] != '(' {
		return "", "", 0, false
	}
	for j := end + 2; j < len(rs); j++ {
		if rs[j] == ')' {
			return string(rs[1:end]), string(rs[end+2 : j]), j + 1, true
		}
		if unicode.IsSpace(rs[j]) {
			return "", "", 0, false
		}
	}
	return "", "", 0, false
}

// openableURL is u when it may become an OSC 8 link, and "" otherwise: only
// http and https are opened, and nothing that holds a character a terminal
// would take for part of the sequence.
func openableURL(u string) string {
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return ""
	}
	for _, r := range u {
		if r <= ' ' || textsafe.IsUnsafe(r) {
			return ""
		}
	}
	return u
}

// bareURLLen is the number of runes of the http(s) URL that starts rs, or 0.
// Punctuation that ends a sentence is not part of it.
func bareURLLen(rs []rune) int {
	rest := string(rs)
	prefix := ""
	switch {
	case strings.HasPrefix(rest, "https://"):
		prefix = "https://"
	case strings.HasPrefix(rest, "http://"):
		prefix = "http://"
	default:
		return 0
	}
	n := 0
	for n < len(rs) && !unicode.IsSpace(rs[n]) {
		n++
	}
	for n > len(prefix) {
		last := rs[n-1]
		if strings.ContainsRune(".,;:!?'\"", last) ||
			(last == ')' && strings.Count(string(rs[:n]), "(") < strings.Count(string(rs[:n]), ")")) {
			n--
			continue
		}
		break
	}
	if n <= len(prefix) {
		return 0
	}
	return n
}

// glyph is one grapheme of a text to lay out.
type glyph struct {
	s    string
	w    int
	kind kind
	url  string
}

func glyphs(runs []run) []glyph {
	var out []glyph
	for _, r := range runs {
		for s := r.text; s != ""; {
			g, w := ansi.FirstGraphemeCluster(s, ansi.GraphemeWidth)
			s = s[len(g):]
			out = append(out, glyph{g, w, r.kind, r.url})
		}
	}
	return out
}

// layout breaks cells into lines of at most w columns, at spaces where it can
// and inside a word that is longer than a line. A grapheme wider than w (a
// full-width character at w=1) is shown as "…", so no line is wider than w.
func layout(cs []glyph, w int) [][]glyph {
	w = max(w, 1)
	cs = slices.Clone(cs)
	for i := range cs {
		if cs[i].w > w {
			cs[i].s, cs[i].w = "…", 1
		}
	}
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
		for j < len(cs) && cs[j].kind == cs[i].kind && cs[j].url == cs[i].url {
			t.WriteString(cs[j].s)
			j++
		}
		switch {
		case cs[i].kind == kindPlain:
			b.WriteString(t.String())
		case cs[i].url != "":
			b.WriteString(ansi.SetHyperlink(cs[i].url))
			b.WriteString(cs[i].kind.style().Render(t.String()))
			b.WriteString(ansi.ResetHyperlink())
		default:
			b.WriteString(cs[i].kind.style().Render(t.String()))
		}
		i = j
	}
	return b.String()
}

// block lays runs out after a lead (at most indent columns wide) and under a
// hanging indent of indent columns for the lines after the first.
func block(lead string, indent int, runs []run, w int) []string {
	return blockWith(lead, strings.Repeat(" ", indent), indent, runs, w)
}

// blockWith is block with the prefix of the lines after the first given (it
// must be indent columns wide).
func blockWith(lead, cont string, indent int, runs []run, w int) []string {
	indent = min(indent, max(w-1, 0))
	if indent < len(cont) && ansi.StringWidth(cont) > indent {
		cont = ansi.Truncate(cont, indent, "")
	}
	if ansi.StringWidth(lead) > indent {
		// A lead wider than the indent (a long number at a narrow width)
		// is cut so the text after it keeps its columns.
		lead = ansi.Truncate(lead, indent, "…")
	}
	lines := layout(glyphs(runs), w-indent)
	out := make([]string, len(lines))
	for i, l := range lines {
		prefix := cont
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
	taskRe    = regexp.MustCompile(`^\[([ xX])\](?: +(.*))?$`)
	quoteRe   = regexp.MustCompile(`^ {0,3}>+ ?(.*)$`)
)

// planMarkdown is the Markdown of a plan: numbers on the yellow badge.
func planMarkdown(text string, w int) []string {
	return renderMarkdown(text, w, numbersBadge)
}

// segment is a run of lines of a Markdown text: a fenced code block, or the
// text between two of them.
type segment struct {
	code  bool
	lang  string
	lines []string
}

// fenceOpen reports whether line opens a fenced code block, and its language.
func fenceOpen(line string) (lang string, ok bool) {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "```") {
		return "", false
	}
	t = strings.TrimLeft(t, "`")
	if strings.Contains(t, "`") {
		return "", false
	}
	f := strings.Fields(t)
	if len(f) > 0 {
		lang = f[0]
	}
	return lang, true
}

func fenceClose(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, "```") && strings.Trim(t, "`") == ""
}

// proseLine reads the prose line lines[i] without its HTML comments. This is
// the one place that decides where a comment goes: a comment is dropped
// unless it is inside an inline `code` span of its line, and a comment that
// is not closed anywhere stays as text. A comment may run over several lines
// (and hold fences); the line after its end goes on from there, so next is the
// index of the last line read. A line that held a comment and has nothing but
// blanks left is dropped (keep is false); a line without a comment is kept as
// it is. *noEnd is set once a comment is found that nothing closes; it is
// shared by the calls over one text.
func proseLine(lines []string, i int, noEnd *bool) (out string, next int, keep bool) {
	return proseLineSteps(lines, i, noEnd, nil)
}

// proseLineSteps is proseLine that adds the steps it takes to *steps (when not
// nil), so that a test can see how the work grows with the line.
func proseLineSteps(lines []string, i int, noEnd *bool, steps *int) (out string, next int, keep bool) {
	var b strings.Builder
	var spanClose []int // codeSpanCloses of line, found once when it has a backtick
	cut := false
	line := lines[i]
	for p := 0; p < len(line); {
		step(steps)
		switch {
		case !*noEnd && strings.HasPrefix(line[p:], "<!--"):
			if k, q, ok := commentEnd(lines, i, p+4); ok {
				i, line, p, cut = k, lines[k], q, true
				spanClose = nil
				continue
			}
			// No "-->" is left anywhere after this point, so no later
			// "<!--" (on this line or a later one) can be closed either:
			// remember it, so the text is read for "-->" only once.
			*noEnd = true
		case line[p] == '`':
			n := backtickRun(line[p:])
			if spanClose == nil {
				l := line
				spanClose = codeSpanCloses(len(l), func(i int) bool { return l[i] == '`' }, steps)
			}
			if c := spanClose[p]; c >= 0 {
				b.WriteString(line[p : c+n])
				p = c + n
				continue
			}
			// No closing run: the backticks are text.
			b.WriteString(line[p : p+n])
			p += n
			continue
		}
		b.WriteByte(line[p])
		p++
	}
	out = b.String()
	return out, i, !cut || strings.TrimSpace(out) != ""
}

// backtickRun is the length of the run of backticks at the start of s.
func backtickRun(s string) int {
	return len(s) - len(strings.TrimLeft(s, "`"))
}

// codeSpanText strips one space from each side of a code span's content when
// both sides have one and the content is not only spaces (as in CommonMark).
func codeSpanText(s string) string {
	if len(s) >= 2 && s[0] == ' ' && s[len(s)-1] == ' ' && strings.Trim(s, " ") != "" {
		return s[1 : len(s)-1]
	}
	return s
}

// commentEnd finds the "-->" that closes a comment whose text starts at lines[i][from:]:
// the line it is on and the offset just after it.
func commentEnd(lines []string, i, from int) (k, q int, ok bool) {
	for k = i; k < len(lines); k++ {
		start := 0
		if k == i {
			start = from
		}
		if j := strings.Index(lines[k][start:], "-->"); j >= 0 {
			return k, start + j + 3, true
		}
	}
	return 0, 0, false
}

// segments splits text at its fences. The HTML comments of the text between
// them are dropped (see proseLine); a code block keeps everything it holds. A
// fence that is not closed runs to the end.
func segments(text string) []segment {
	var segs []segment
	var prose []string
	flush := func() {
		if len(prose) == 0 {
			return
		}
		segs = append(segs, segment{lines: prose})
		prose = nil
	}
	lines := strings.Split(text, "\n")
	noEnd := false
	for i := 0; i < len(lines); i++ {
		if lang, ok := fenceOpen(lines[i]); ok {
			flush()
			seg := segment{code: true, lang: lang}
			for i++; i < len(lines) && !fenceClose(lines[i]); i++ {
				seg.lines = append(seg.lines, lines[i])
			}
			segs = append(segs, seg)
			continue
		}
		out, next, keep := proseLine(lines, i, &noEnd)
		if keep {
			prose = append(prose, out)
		}
		i = next
	}
	flush()
	return segs
}

// renderMarkdown lays Markdown out as lines of at most w columns: headings,
// numbered, bulleted and task lists, quotes, rules, fenced code blocks, tables,
// **bold**, `code`, _em_, ~~strike~~, links, bare URLs and images. HTML
// comments are dropped. numbers is how the number of an ordered list item is
// shown. Every other line is a paragraph.
func renderMarkdown(text string, w int, numbers numberStyle) []string {
	w = max(w, 1)
	text = textsafe.Multiline(text)
	var out []string
	hang := 0         // the indent of the continuation of the last list item
	var indents []int // the raw indents of the open list levels
	blank := func() {
		if len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, "")
		}
	}
	depthOf := func(n int) int {
		for len(indents) > 0 && indents[len(indents)-1] > n {
			indents = indents[:len(indents)-1]
		}
		if len(indents) == 0 || indents[len(indents)-1] < n {
			indents = append(indents, n)
		}
		return len(indents) - 1
	}
	reset := func() { hang, indents = 0, nil }
	for _, seg := range segments(text) {
		if seg.code {
			reset()
			out = append(out, codeBox(seg.lang, seg.lines, w)...)
			continue
		}
		for i := 0; i < len(seg.lines); i++ {
			line := strings.TrimRight(strings.ReplaceAll(seg.lines[i], "\t", "  "), " ")
			switch {
			case line == "":
				blank()
			case i+1 < len(seg.lines) && isTableStart(line, seg.lines[i+1]):
				reset()
				j := i + 2
				for j < len(seg.lines) && strings.Contains(seg.lines[j], "|") {
					j++
				}
				out = append(out, table(seg.lines[i], seg.lines[i+2:j], w)...)
				i = j - 1
			case headingRe.MatchString(line):
				reset()
				m := headingRe.FindStringSubmatch(line)
				blank()
				out = append(out, heading(len(m[1]), m[2], w)...)
			case isRule(line):
				reset()
				out = append(out, paint(toneMuted, strings.Repeat("─", w)))
			case hang > 0 && strings.HasPrefix(line, " ") && quoteRe.MatchString(strings.TrimLeft(line, " ")):
				// A quote under a list item stays in the item: its bar is at
				// the start of the item's text.
				m := quoteRe.FindStringSubmatch(strings.TrimLeft(line, " "))
				out = append(out, quote(strings.Repeat(" ", hang), m[1], w)...)
			case quoteRe.MatchString(line):
				reset()
				m := quoteRe.FindStringSubmatch(line)
				out = append(out, quote("", m[1], w)...)
			case orderedRe.MatchString(line):
				m := orderedRe.FindStringSubmatch(line)
				ind := 2 * depthOf(len(m[1]))
				var lead string
				if numbers == numbersBadge {
					lead = strings.Repeat(" ", ind) + style(toneNeedsInput).Bold(true).Render(" "+m[2]+" ") + " "
					hang = ind + len(m[2]) + 3
				} else {
					lead = strings.Repeat(" ", ind) + paint(toneMuted, m[2]+".") + " "
					hang = ind + len(m[2]) + 2
				}
				out = append(out, block(lead, hang, parseInline(m[3]), w)...)
			case bulletRe.MatchString(line):
				m := bulletRe.FindStringSubmatch(line)
				ind := 2 * depthOf(len(m[1]))
				hang = ind + 2
				mark, body := "•", m[2]
				if t := taskRe.FindStringSubmatch(body); t != nil {
					mark, body = "☐", t[2]
					if t[1] != " " {
						mark = paint(toneGood, "☑")
					}
				}
				out = append(out, block(strings.Repeat(" ", ind)+mark+" ", hang, parseInline(body), w)...)
			case hang > 0 && strings.HasPrefix(line, " "):
				out = append(out, block(strings.Repeat(" ", hang), hang, parseInline(strings.TrimLeft(line, " ")), w)...)
			default:
				reset()
				out = append(out, block("", 0, parseInline(line), w)...)
			}
		}
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// quote is a quoted line: gray italics after a bar, under a margin of spaces.
func quote(margin, text string, w int) []string {
	// The bar and one column of text must fit: a margin wider than that gives
	// way, so blockWith does not cut the bar off the lines after the first.
	margin = margin[:min(len(margin), max(w-3, 0))]
	bar := margin + paint(toneMuted, "▏") + " "
	runs := parseInline(text)
	for i := range runs {
		if runs[i].kind == kindPlain {
			runs[i].kind = kindEm
		}
	}
	return blockWith(bar, bar, len(margin)+2, runs, w)
}

// codeBox is a fenced code block: a box of the code ground as wide as w, the
// code two columns in. A line that does not fit is cut and ends in "…". The
// language is at the right end of the first line, in gray; when the first
// line has no room for it, it gets a line of its own.
func codeBox(lang string, lines []string, w int) []string {
	inner := max(w-2, 0)
	label := ansi.Truncate(lang, max(w-3, 0), "…")
	labelW := ansi.StringWidth(label)
	var rows [][2]string // the code, and what goes at the right end
	for _, l := range lines {
		l = strings.ReplaceAll(l, "\t", "    ")
		rows = append(rows, [2]string{ansi.Truncate(l, inner, "…"), ""})
	}
	if label != "" {
		if len(rows) == 0 || ansi.StringWidth(rows[0][0])+1+labelW > inner {
			rows = append([][2]string{{"", ""}}, rows...)
		}
		rows[0][1] = label
	}
	if len(rows) == 0 {
		rows = [][2]string{{"", ""}}
	}
	bg := lipgloss.NewStyle().Background(colorCode)
	out := make([]string, len(rows))
	for i, r := range rows {
		pad := max(w-2-ansi.StringWidth(r[0])-ansi.StringWidth(r[1]), 0)
		if w < 2 {
			out[i] = ansi.Truncate(bg.Render(r[0]), w, "")
			continue
		}
		cell := bg.Render("  " + r[0] + strings.Repeat(" ", pad))
		if r[1] != "" {
			cell = bg.Render("  "+r[0]+strings.Repeat(" ", pad)) + bg.Foreground(colorGray).Render(r[1])
		}
		out[i] = cell
	}
	return out
}

var tableSepCellRe = regexp.MustCompile(`^:?-+:?$`)

// tableCells splits a table row at its pipes (a pipe after a backslash stays).
func tableCells(line string) []string {
	t := strings.TrimSpace(line)
	t = strings.TrimPrefix(t, "|")
	var cells []string
	var cur strings.Builder
	rs := []rune(t)
	for i := 0; i < len(rs); i++ {
		switch {
		case rs[i] == '\\' && i+1 < len(rs) && rs[i+1] == '|':
			cur.WriteRune('|')
			i++
		case rs[i] == '|':
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteRune(rs[i])
		}
	}
	if rest := strings.TrimSpace(cur.String()); rest != "" || len(cells) == 0 {
		cells = append(cells, rest)
	}
	return cells
}

// isTableStart reports whether line is a header row and next its separator.
func isTableStart(line, next string) bool {
	if !strings.Contains(line, "|") || !strings.Contains(next, "|") {
		return false
	}
	sep := tableCells(next)
	if len(sep) != len(tableCells(line)) {
		return false
	}
	for _, c := range sep {
		if !tableSepCellRe.MatchString(c) {
			return false
		}
	}
	return true
}

// table draws a table with gray borders and a bold header. When it is too wide
// for w the widest columns are cut, and end in "…".
func table(header string, rows []string, w int) []string {
	head := tableCells(header)
	n := len(head)
	cells := make([][]string, 0, len(rows)+1) // rendered, one line each
	widths := make([]int, n)
	add := func(cs []string, bold bool) {
		row := make([]string, n)
		for i := range row {
			if i >= len(cs) {
				continue
			}
			runs := parseInline(cs[i])
			if bold {
				for k := range runs {
					if runs[k].kind == kindPlain || runs[k].kind == kindEm {
						runs[k].kind = kindBold
					}
				}
			}
			gs := glyphs(runs)
			for k := range gs {
				if gs[k].s == "\n" || gs[k].s == "\t" {
					gs[k].s, gs[k].w = " ", 1
				}
			}
			row[i] = renderCells(gs)
			widths[i] = max(widths[i], ansi.StringWidth(row[i]))
		}
		cells = append(cells, row)
	}
	add(head, true)
	for _, r := range rows {
		add(tableCells(r), false)
	}
	for i := range widths {
		widths[i] = max(widths[i], 1)
	}
	total := func() int {
		t := 3*n + 1
		for _, cw := range widths {
			t += cw
		}
		return t
	}
	for total() > w {
		widest := 0
		for i, cw := range widths {
			if cw > widths[widest] {
				widest = i
			}
		}
		if widths[widest] <= 1 {
			break
		}
		widths[widest]--
	}
	bar := paint(toneMuted, "│")
	line := func(l, m, r string) string {
		parts := make([]string, n)
		for i, cw := range widths {
			parts[i] = strings.Repeat("─", cw+2)
		}
		return paint(toneMuted, l+strings.Join(parts, m)+r)
	}
	var out []string
	out = append(out, line("┌", "┬", "┐"))
	for ri, row := range cells {
		var b strings.Builder
		b.WriteString(bar)
		for i, c := range row {
			c = ansi.Truncate(c, widths[i], "…")
			b.WriteString(" " + c + strings.Repeat(" ", widths[i]-ansi.StringWidth(c)) + " " + bar)
		}
		out = append(out, b.String())
		if ri == 0 {
			out = append(out, line("├", "┼", "┤"))
		}
	}
	out = append(out, line("└", "┴", "┘"))
	for i := range out {
		out[i] = ansi.Truncate(out[i], w, "")
	}
	return out
}

// isRule reports whether a line is a horizontal rule: three or more of one of
// - * _, with spaces allowed between them.
func isRule(line string) bool {
	t := strings.ReplaceAll(strings.TrimSpace(line), " ", "")
	if len(t) < 3 || (t[0] != '-' && t[0] != '*' && t[0] != '_') {
		return false
	}
	return strings.Trim(t, t[:1]) == ""
}

// heading is a heading of the given level (1 to 3). A level 1 or 2 heading is
// followed by a faint rule up to the width.
func heading(level int, text string, w int) []string {
	runs := parseInline(text)
	for i := range runs {
		if k := runs[i].kind; k == kindPlain || k == kindEm {
			runs[i].kind = kindBold
		}
	}
	lines := layout(glyphs(runs), w)
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = renderCells(l)
	}
	if level > 2 {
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
