package tui

import (
	"fmt"
	"image/color"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yagihash/mudi/internal/textsafe"
)

// margin is how far in a paragraph, a list and a quote start: the column of
// the text of a heading. It gives way when w is too small.
func margin(w int) int {
	if w >= 8 {
		return 2
	}
	return 0
}

// kind is how a run of text inside a line is shown.
type kind int

const (
	kindPlain kind = iota // the lavender of the text
	kindBold
	kindCode
	kindEm
	kindStrike
	kindLink
	kindHeading // the pink bold of an h2
	kindH3      // the light pink bold of an h3
	kindH1      // the pale pink bold of an h1, on its band
	kindBadge   // a small tag: dark on pink
	kindRef     // an issue reference, and the alt of an image: violet
	kindDim     // small text (<sub>, <sup>, <small>): gray
)

func (k kind) style() lipgloss.Style {
	s := lipgloss.NewStyle()
	switch k {
	case kindPlain:
		return s.Foreground(inkBody)
	case kindBold:
		return s.Bold(true).Foreground(colorWhite)
	case kindCode:
		return s.Foreground(inkCodeFg).Background(inkCodeGround)
	case kindEm:
		return s.Italic(true).Foreground(colorGray)
	case kindStrike:
		return s.Strikethrough(true).Foreground(colorGray)
	case kindLink:
		return s.Underline(true).Foreground(inkLink)
	case kindHeading:
		return s.Bold(true).Foreground(inkPink)
	case kindH3:
		return s.Bold(true).Foreground(inkPinkLight)
	case kindH1:
		return s.Bold(true).Foreground(inkH1Text)
	case kindBadge:
		return s.Bold(true).Foreground(colorBlack).Background(inkPink)
	case kindRef:
		return s.Foreground(inkLink)
	case kindDim:
		return s.Foreground(colorGray)
	}
	return s
}

// styleOn is the style of the kind on a ground (nil for none); an inline code
// keeps its own ground.
func (k kind) styleOn(bg color.Color) lipgloss.Style {
	s := k.style()
	if bg != nil && k != kindCode {
		s = s.Background(bg)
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
	numbersInk   numberStyle = iota // a bold pink number, no dot after it
	numbersBadge                    // a bold pale violet number on a dark violet ground
)

// parseMarkup turns the markers of a line (**bold**, `code`, _em_, *em*,
// [text](url)) into runs and drops them. A marker that is not closed stays as
// text. The HTML tags of a line are read by parseInline, before this.
func parseMarkup(s string) []run {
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
	var emClose [2][]int // of "_" and of "*"
	var links *linkEnds
	hasMarker := func(i int, marker string) bool {
		return i+1 < len(rs) && rs[i] == rune(marker[0]) && rs[i+1] == rune(marker[1])
	}
	for i := 0; i < len(rs); {
		r := rs[i]
		switch {
		case hasMarker(i, "**") && i+2 < len(rs) && !unicode.IsSpace(rs[i+2]):
			if nextBold == nil {
				nextBold = nextPair(rs, '*')
			}
			if j := nextBold[i+2]; j > i+2 {
				flush()
				out = append(out, run{text: string(rs[i+2 : j]), kind: kindBold})
				i = j + 2
				continue
			}
		case hasMarker(i, "~~") && i+2 < len(rs) && !unicode.IsSpace(rs[i+2]):
			if nextStrike == nil {
				nextStrike = nextPair(rs, '~')
			}
			if j := nextStrike[i+2]; j > i+2 {
				flush()
				out = append(out, run{text: string(rs[i+2 : j]), kind: kindStrike})
				i = j + 2
				continue
			}
		case r == '`':
			if spanClose == nil {
				spanClose = codeSpanCloses(func() []bool {
					ticks := make([]bool, len(rs))
					for k, r := range rs {
						ticks[k] = r == '`'
					}
					return ticks
				}())
			}
			n := backtickCount(rs, i)
			if c := spanClose[i]; c >= 0 {
				flush()
				// A column of the shade on each side (not a break space).
				out = append(out, run{text: "\u00a0" + codeSpanText(string(rs[i+n:c])) + "\u00a0", kind: kindCode})
				i = c + n
				continue
			}
			// No closing run: the backticks are text.
			buf.WriteString(string(rs[i : i+n]))
			i += n
			continue
		case (r == '_' || r == '*') && i+1 < len(rs) && !unicode.IsSpace(rs[i+1]) && rs[i+1] != r &&
			(r == '*' || i == 0 || !isWordRune(rs[i-1])):
			k := 0
			if r == '*' {
				k = 1
			}
			if emClose[k] == nil {
				emClose[k] = emCloses(rs, r)
			}
			if j := emClose[k][i+1]; j > 0 {
				flush()
				out = append(out, run{text: string(rs[i+1 : j]), kind: kindEm})
				i = j + 1
				continue
			}
		case r == '!' && i+1 < len(rs) && rs[i+1] == '[':
			if links == nil {
				links = newLinkEnds(rs)
			}
			if alt, _, n, ok := links.parse(rs, i+1, true); ok {
				flush()
				text := "image"
				if alt != "" {
					text = "image: " + alt
				}
				out = append(out, run{text: text, kind: kindRef})
				i += 1 + n
				continue
			}
		case r == '[':
			if links == nil {
				links = newLinkEnds(rs)
			}
			if text, url, n, ok := links.parse(rs, i, false); ok {
				flush()
				out = append(out, run{text: text, kind: kindLink, url: openableURL(url)})
				i += n
				continue
			}
		case r == '#' && (i == 0 || !isWordRune(rs[i-1])) && i+1 < len(rs) && unicode.IsDigit(rs[i+1]):
			j := i + 1
			for j < len(rs) && unicode.IsDigit(rs[j]) {
				j++
			}
			if j == len(rs) || !isWordRune(rs[j]) {
				flush()
				out = append(out, run{text: string(rs[i:j]), kind: kindRef})
				i = j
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
func nextPair(rs []rune, m rune) []int {
	next := make([]int, len(rs)+1)
	next[len(rs)] = -1
	for j := len(rs) - 1; j >= 0; j-- {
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

// codeSpanCloses is the one place that decides where a code span ends, for
// parseInline (over runes) and proseLine (over bytes): ticks says whether
// each element of the text is a backtick. It returns, for each index i
// of a backtick, the start of the first run of exactly as many backticks as
// the run at i has, after that run, or -1 (as in CommonMark, a longer or
// shorter run is code). It reads the text once, from the end, so a line full
// of backticks that never close is read in linear time.
func codeSpanCloses(ticks []bool) []int {
	n := len(ticks)
	closes := make([]int, n)
	last := make([]int, n+1) // run length -> start of the nearest maximal run after, or -1
	for k := range last {
		last[k] = -1
	}
	count := 0 // length of the backtick run that starts at i
	for i := n - 1; i >= 0; i-- {
		if !ticks[i] {
			count = 0
			closes[i] = -1
			continue
		}
		count++
		closes[i] = last[count]
		if i == 0 || !ticks[i-1] {
			last[count] = i
		}
	}
	return closes
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// emCloses returns, for each index from >= 1, the index of the marker m that
// closes an emphasis whose text starts at from, or -1 (len(rs)+2 entries). A
// marker closes when it does not follow a space; "_" also not before a letter
// or digit, and "*" not as the first of "**", which is skipped whole. Where
// the search goes on from an index depends on that index alone, so the answer
// for every index is found in one pass from the end, and a line full of
// markers that never close is read in linear time.
func emCloses(rs []rune, m rune) []int {
	n := len(rs)
	closes := make([]int, n+2)
	closes[n], closes[n+1] = -1, -1
	for j := n - 1; j >= 1; j-- {
		switch {
		case rs[j] != m || unicode.IsSpace(rs[j-1]):
			closes[j] = closes[j+1]
		case m == '_' && j+1 < n && isWordRune(rs[j+1]):
			closes[j] = closes[j+1]
		case m == '*' && j+1 < n && rs[j+1] == '*':
			closes[j] = closes[j+2]
		default:
			closes[j] = j
		}
	}
	if n > 0 {
		closes[0] = -1 // an emphasis has an opener before its text
	}
	return closes
}

// linkEnds is where the parts of a [text](url) can end in a line, found once
// for the whole line: a line full of "[" that never become links is read in
// linear time.
type linkEnds struct {
	// bracket[j] is the first index >= j of a "]", and stop[j] the first
	// index >= j of a ")" or a space; -1 when there is none (len(rs)+1
	// entries).
	bracket, stop []int
}

func newLinkEnds(rs []rune) *linkEnds {
	n := len(rs)
	l := &linkEnds{bracket: make([]int, n+1), stop: make([]int, n+1)}
	l.bracket[n], l.stop[n] = -1, -1
	for j := n - 1; j >= 0; j-- {
		l.bracket[j], l.stop[j] = l.bracket[j+1], l.stop[j+1]
		if rs[j] == ']' {
			l.bracket[j] = j
		}
		if rs[j] == ')' || unicode.IsSpace(rs[j]) {
			l.stop[j] = j
		}
	}
	return l
}

// parse reads [text](url) at rs[at:] and returns the text, the url and the
// number of runes it took. The text of a link is not empty; the alt of an
// image may be. The url has no space in it.
func (l *linkEnds) parse(rs []rune, at int, image bool) (text, url string, n int, ok bool) {
	if at+1 >= len(rs) {
		return "", "", 0, false
	}
	end := l.bracket[at+1]
	if end < 0 || (end == at+1 && !image) || end+1 >= len(rs) || rs[end+1] != '(' {
		return "", "", 0, false
	}
	j := l.stop[end+2]
	if j < 0 || rs[j] != ')' {
		return "", "", 0, false
	}
	return string(rs[at+1 : end]), string(rs[end+2 : j]), j + 1 - at, true
}

// maxLinkLen is the longest URL, in bytes, that becomes an OSC 8 link; it is
// the limit VTE and iTerm2 put on the URL of a link. The URL is written again
// for every line its text covers, so without a limit one long URL would make
// the output grow with the square of its length.
const maxLinkLen = 2083

// openableURL is u when it may become an OSC 8 link, and "" otherwise: only
// http and https are opened, nothing longer than maxLinkLen, and nothing that
// holds a character a terminal would take for part of the sequence.
func openableURL(u string) string {
	if len(u) > maxLinkLen {
		return ""
	}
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
// Punctuation that ends a sentence is not part of it, nor is a ")" that
// closes a bracket opened before the URL. It reads no further than the URL: a
// line of words that only start like one is read in linear time.
func bareURLLen(rs []rune) int {
	prefix := 0
	for _, p := range []string{"https://", "http://"} {
		if hasRunePrefix(rs, p) {
			prefix = len(p)
			break
		}
	}
	if prefix == 0 {
		return 0
	}
	// The brackets are counted once, and the count follows the end as it
	// moves back, so a URL that ends in many ")" is not counted again for
	// each of them.
	n, open, closed := 0, 0, 0
	for n < len(rs) && !unicode.IsSpace(rs[n]) {
		switch rs[n] {
		case '(':
			open++
		case ')':
			closed++
		}
		n++
	}
	for n > prefix {
		last := rs[n-1]
		if last == ')' && open < closed {
			closed--
			n--
			continue
		}
		if strings.ContainsRune(".,;:!?'\"", last) {
			n--
			continue
		}
		break
	}
	if n <= prefix {
		return 0
	}
	return n
}

// hasRunePrefix reports whether rs starts with the ASCII text p.
func hasRunePrefix(rs []rune, p string) bool {
	if len(rs) < len(p) {
		return false
	}
	for i := 0; i < len(p); i++ {
		if rs[i] != rune(p[i]) {
			return false
		}
	}
	return true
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
		if cs[i].s == "\n" { // <br>: a line break
			for len(cur) > 0 && cur[len(cur)-1].s == " " {
				cur = cur[:len(cur)-1]
			}
			newLine()
			i++
			continue
		}
		if cs[i].s == " " {
			if len(cur) > 0 && curW < w {
				cur = append(cur, cs[i])
				curW++
			}
			i++
			continue
		}
		j, ww := i, 0
		for j < len(cs) && cs[j].s != " " && cs[j].s != "\n" {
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

func renderCells(cs []glyph) string { return renderCellsOn(cs, nil) }

// renderCellsOn is renderCells on a ground (nil for none).
func renderCellsOn(cs []glyph, bg color.Color) string {
	var b strings.Builder
	for i := 0; i < len(cs); {
		j := i
		var t strings.Builder
		for j < len(cs) && cs[j].kind == cs[i].kind && cs[j].url == cs[i].url {
			t.WriteString(cs[j].s)
			j++
		}
		switch {
		case cs[i].url != "":
			b.WriteString(ansi.SetHyperlink(cs[i].url))
			b.WriteString(cs[i].kind.styleOn(bg).Render(t.String()))
			b.WriteString(ansi.ResetHyperlink())
		default:
			b.WriteString(cs[i].kind.styleOn(bg).Render(t.String()))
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
	headingRe  = regexp.MustCompile(`^(#{1,6}) +(.*)$`)
	orderedRe  = regexp.MustCompile(`^( *)(\d{1,9})[.)] +(.*)$`)
	bulletRe   = regexp.MustCompile(`^( *)[-*] +(.*)$`)
	listItemRe = regexp.MustCompile(`^ *([-*]|\d{1,9}[.)]) +`)
	taskRe     = regexp.MustCompile(`^\[([ xX])\](?: +(.*))?$`)
	quoteRe    = regexp.MustCompile(`^ {0,3}>+ ?(.*)$`)
	// A line that is only an image is a block of its own.
	imageLineRe = regexp.MustCompile(`^!\[[^\]]*\]\([^)\s]*\)$`)
)

// blockKind is what kind of block the last lines of the text were; the blank
// lines between blocks follow from it (see layoutMarkdown).
type blockKind int

const (
	blkNone blockKind = iota
	blkPara
	blkOrdered
	blkBullet
	blkQuote
	blkCode
	blkTable
	blkImage
	blkRule
	blkHeading
)

// planMarkdown is the Markdown of a plan: numbers on the violet badge.
func planMarkdown(text string, w int) []string {
	return renderMarkdown(text, w, numbersBadge)
}

// segment is a run of lines of a Markdown text: a fenced code block, or the
// text between two of them.
type segment struct {
	code  bool
	lang  string
	info  string // what follows the language on the fence line (a file name)
	lines []string
}

// fenceOpen reports whether line opens a fenced code block, its language and
// what follows the language (```go path).
func fenceOpen(line string) (lang, info string, ok bool) {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "```") {
		return "", "", false
	}
	t = strings.TrimLeft(t, "`")
	if strings.Contains(t, "`") {
		return "", "", false
	}
	f := strings.Fields(t)
	if len(f) > 0 {
		lang = f[0]
		info = strings.Join(f[1:], " ")
	}
	return lang, info, true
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
	var b strings.Builder
	var spanClose []int // codeSpanCloses of line, found once when it has a backtick
	cut := false
	line := lines[i]
	for p := 0; p < len(line); {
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
				ticks := make([]bool, len(l))
				for k := 0; k < len(l); k++ {
					ticks[k] = l[k] == '`'
				}
				spanClose = codeSpanCloses(ticks)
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
		if lang, info, ok := fenceOpen(lines[i]); ok {
			flush()
			seg := segment{code: true, lang: lang, info: info}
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
// **bold**, `code`, _em_, ~~strike~~, links, bare URLs, issue references and
// images. HTML comments are dropped. numbers is how the number of an ordered
// list item is shown. Every other line is a paragraph.
func renderMarkdown(text string, w int, numbers numberStyle) []string {
	return slices.Clone(markdown(text, w, numbers).lines)
}

// laidOut is a Markdown text laid out: its lines, and the pieces of the text
// (a line of code, a row of a table) that did not fit and end in "…".
type laidOut struct{ lines, cut []string }

// markdown is renderMarkdown with what was cut. The caller does not change
// the slices.
func markdown(text string, w int, numbers numberStyle) laidOut {
	k := mdKey{text, max(w, 1), numbers}
	mdCache.Lock()
	out, ok := mdCache.m[k]
	mdCache.Unlock()
	if !ok {
		out = layoutMarkdown(text, k.w, numbers)
		mdCache.Lock()
		if len(mdCache.m) >= mdCacheSize {
			clear(mdCache.m)
		}
		mdCache.m[k] = out
		mdCache.Unlock()
	}
	return out
}

// The body is drawn again on every View; the same text at the same width and
// numbering gives the same lines, so they are kept instead of being laid out
// (and split into tokens) each time.
type mdKey struct {
	text    string
	w       int
	numbers numberStyle
}

const mdCacheSize = 16

var mdCache = struct {
	sync.Mutex
	m map[mdKey]laidOut
}{m: map[mdKey]laidOut{}}

func layoutMarkdown(text string, w int, numbers numberStyle) laidOut {
	text = textsafe.Multiline(text)
	m0 := margin(w)
	var out, cut []string
	hang := 0         // the indent of the continuation of the last list item
	var indents []int // the raw indents of the open list levels
	// The tasks of the list that is open: how many are done, of how many,
	// and how many lines of out the list has so far. A blank line does not
	// end the tally: the list goes on over it. begin ends it when another
	// block starts. "N of M done" goes at the right edge of the last line
	// of the list.
	var tasks struct{ done, total, at int }
	flushTasks := func() {
		if tasks.total > 0 {
			sum := fmt.Sprintf("%d of %d done", tasks.done, tasks.total)
			sw := len(sum)
			if last := out[tasks.at-1]; ansi.StringWidth(last)+1+sw <= w {
				out[tasks.at-1] = last + strings.Repeat(" ", w-ansi.StringWidth(last)-sw) + paint(toneMuted, sum)
			} else {
				line := strings.Repeat(" ", max(w-sw, 0)) + paint(toneMuted, sum)
				out = slices.Insert(out, tasks.at, ansi.Truncate(line, w, ""))
			}
		}
		tasks.done, tasks.total = 0, 0
	}
	// The blocks, and the blank lines between them: begin is the one place that
	// puts them. A block starts after need blank lines (none at the start of
	// the text); a paragraph, a list and a quote go on as the same block over
	// the lines that follow it (a paragraph and a quote not over a blank line),
	// so the items of a list have no blank line between them. Two gaps are
	// never put together: only the larger one is.
	last, afterBlank := blkNone, false
	begin := func(k blockKind, need int) {
		if len(out) > 0 {
			merge := k == last && (k == blkOrdered || k == blkBullet || ((k == blkPara || k == blkQuote) && !afterBlank))
			if !merge {
				flushTasks()
				out = append(out, make([]string, need)...)
			}
		}
		last, afterBlank = k, false
	}
	// An item of a list goes on the list before it when it is of the same
	// kind, or inside an item (a bullet list in a numbered one and the like).
	beginItem := func(k blockKind, depth int) {
		if depth > 0 && (last == blkOrdered || last == blkBullet) {
			afterBlank = false
			return
		}
		begin(k, 1)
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
	reset := func() { flushTasks(); hang, indents = 0, nil }
	for _, seg := range segments(text) {
		if seg.code {
			reset()
			begin(blkCode, 1)
			out = append(out, codeBox(seg.lang, seg.info, seg.lines, w, &cut)...)
			continue
		}
		seg.lines = expandHTMLBlocks(seg.lines)
		for i := 0; i < len(seg.lines); i++ {
			line := strings.TrimRight(strings.ReplaceAll(seg.lines[i], "\t", "  "), " ")
			switch {
			case line == "":
				// A blank line does not end a list: the items after it are
				// the same list when begin merges them.
				afterBlank = true
			case line == blockHR:
				reset()
				begin(blkRule, 1)
				out = append(out, horizontalRule(w))
			case strings.HasPrefix(line, detailsMark) || strings.HasPrefix(line, summaryMark):
				reset()
				begin(blkHeading, 1)
				title, folded := strings.CutPrefix(line, detailsMark)
				if !folded {
					title = strings.TrimPrefix(line, summaryMark)
				}
				out = append(out, detailsHeading(title, folded, w)...)
			case i+1 < len(seg.lines) && isTableStart(line, seg.lines[i+1]):
				reset()
				begin(blkTable, 1)
				j := i + 2
				for j < len(seg.lines) && strings.Contains(seg.lines[j], "|") {
					j++
				}
				out = append(out, table(seg.lines[i], seg.lines[i+2:j], w, &cut)...)
				i = j - 1
			case headingRe.MatchString(line):
				reset()
				m := headingRe.FindStringSubmatch(line)
				level := min(len(m[1]), 3)
				need := 2
				if level == 1 {
					need = 1
				}
				begin(blkHeading, need)
				out = append(out, heading(level, m[2], w)...)
			case isRule(line):
				reset()
				begin(blkRule, 1)
				out = append(out, horizontalRule(w))
			case hang > 0 && strings.HasPrefix(line, " ") && quoteRe.MatchString(strings.TrimLeft(line, " ")):
				// A quote under a list item stays in the item: its bar is at
				// the start of the item's text.
				m := quoteRe.FindStringSubmatch(strings.TrimLeft(line, " "))
				out = append(out, quote(strings.Repeat(" ", hang), m[1], w)...)
			case quoteRe.MatchString(line):
				reset()
				begin(blkQuote, 1)
				m := quoteRe.FindStringSubmatch(line)
				out = append(out, quote(strings.Repeat(" ", m0), m[1], w)...)
			case orderedRe.MatchString(line):
				m := orderedRe.FindStringSubmatch(line)
				depth := depthOf(len(m[1]))
				beginItem(blkOrdered, depth)
				ind := m0 + 4*depth
				var lead string
				if numbers == numbersBadge {
					lead = strings.Repeat(" ", ind) + numberBadgeStyle.Render(" "+m[2]+" ") + " "
					hang = ind + len(m[2]) + 3
				} else {
					lead = strings.Repeat(" ", ind) + styleInk(inkPink).Bold(true).Render(m[2]) + "  "
					hang = ind + len(m[2]) + 2
				}
				out = append(out, block(lead, hang, parseInline(m[3]), w)...)
			case bulletRe.MatchString(line):
				m := bulletRe.FindStringSubmatch(line)
				depth := depthOf(len(m[1]))
				beginItem(blkBullet, depth)
				ind := m0 + 4*depth
				hang = ind + 2
				gap := " "
				mark, body := styleInk(inkPink).Render("•"), m[2]
				if depth > 0 {
					mark = styleInk(inkPinkDim).Render("◦")
				}
				runs := []run(nil)
				if t := taskRe.FindStringSubmatch(body); t != nil {
					mark, body = paint(toneMuted, "○"), t[2]
					gap, hang = "  ", ind+3
					tasks.total++
					runs = parseInline(body)
					if t[1] != " " {
						mark = paint(toneGood, "✓")
						tasks.done++
						// A done task has its text struck out, in gray.
						for k := range runs {
							if kd := runs[k].kind; kd == kindPlain || kd == kindBold || kd == kindEm {
								runs[k].kind = kindStrike
							}
						}
					}
				} else {
					runs = parseInline(body)
				}
				out = append(out, block(strings.Repeat(" ", ind)+mark+gap, hang, runs, w)...)
			case hang > 0 && strings.HasPrefix(line, " "):
				out = append(out, block(strings.Repeat(" ", hang), hang, parseInline(strings.TrimLeft(line, " ")), w)...)
			case isImageLine(line):
				reset()
				begin(blkImage, 1)
				out = append(out, block(strings.Repeat(" ", m0), m0, parseInline(strings.TrimSpace(line)), w)...)
			default:
				reset()
				begin(blkPara, 1)
				out = append(out, block(strings.Repeat(" ", m0), m0, parseInline(line), w)...)
			}
			if line != "" && tasks.total > 0 {
				tasks.at = len(out)
			}
		}
	}
	reset()
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return laidOut{out, cut}
}

// numberBadgeStyle is the number of an ordered list item in a plan: a badge
// of the Markdown ink, not a tone, since a number is no state.
var numberBadgeStyle = lipgloss.NewStyle().Bold(true).Foreground(inkNumberText).Background(inkNumberGround)

// styleInk is a style in a pink (or red) of the Markdown ink.
func styleInk(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

// horizontalRule is a line of dim pink ━ as wide as w.
func horizontalRule(w int) string {
	return styleInk(inkPinkDim).Render(strings.Repeat("━", w))
}

// quote is a quoted line: italic text after a pink bar, under a margin of
// spaces.
func quote(margin, text string, w int) []string {
	// The bar and one column of text must fit: a margin wider than that gives
	// way, so blockWith does not cut the bar off the lines after the first.
	margin = margin[:min(len(margin), max(w-3, 0))]
	bar := margin + styleInk(inkPink).Render("┃") + " "
	runs := parseInline(text)
	for i := range runs {
		if runs[i].kind == kindPlain {
			runs[i].kind = kindEm
		}
	}
	return blockWith(bar, bar, len(margin)+2, runs, w)
}

// codeBox is a fenced code block: a box of the code ground as wide as w, a
// number for each line, then the code. The language is a pink tag on a line of
// its own above the code, and what follows it on the fence line (a file name)
// is in gray after the tag; a block without a language has no such line. A
// block without lines has one empty line of the ground. A line that does not
// fit is cut and ends in "…". When w has no room for the numbers, the code
// starts two columns in. A block with a language that chroma knows is colored
// (highlight.go); any other is plain. What does not fit is added to cutOff.
func codeBox(lang, info string, lines []string, w int, cutOff *[]string) []string {
	numW := len(strconv.Itoa(len(lines)))
	numbers := w >= numW+3+4
	lead := 2
	if numbers {
		lead = numW + 3
	}
	inner := max(w-lead, 0)
	bg := lipgloss.NewStyle().Background(inkCodeBlock)
	var out []string
	if labels := strings.TrimSpace(lang + " " + info); ansi.StringWidth(labels)+4 > w {
		*cutOff = append(*cutOff, labels)
	}
	if label := ansi.Truncate(lang, max(w-3, 0), "…"); label != "" {
		row := bg.Render(" ") + kindBadge.style().Render(" "+label+" ")
		if room := w - ansi.StringWidth(label) - 4; info != "" && room >= 2 {
			row += bg.Foreground(colorGray).Render(" " + ansi.Truncate(info, room-1, "…"))
		}
		row += bg.Render(strings.Repeat(" ", max(w-ansi.StringWidth(row), 0)))
		out = append(out, ansi.Truncate(row, w, ""))
	}
	colored := highlight(lang, lines)
	for i, l := range lines {
		var spans []span
		if colored != nil {
			spans = colored[i]
		} else if l != "" {
			spans = []span{{l, inkNone}}
		}
		spans, cut := cutSpans(spans, inner)
		width := 0
		var code strings.Builder
		for _, s := range spans {
			code.WriteString(codeInkStyle(s.ink).Background(inkCodeBlock).Render(s.text))
			width += ansi.StringWidth(s.text)
		}
		if cut || (inner == 0 && l != "") {
			*cutOff = append(*cutOff, l)
		}
		if cut {
			code.WriteString(bg.Render("…"))
			width++
		}
		pad := strings.Repeat(" ", max(inner-width, 0))
		gutter := "  "
		if numbers {
			gutter = fmt.Sprintf(" %*d  ", numW, i+1)
		}
		row := bg.Foreground(colorGray).Render(gutter) + code.String() + bg.Render(pad)
		out = append(out, ansi.Truncate(row, w, ""))
	}
	if len(lines) == 0 {
		out = append(out, ansi.Truncate(bg.Render(strings.Repeat(" ", w)), w, ""))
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

// table draws a table without lines: a header on a band of the table head
// ground, then the rows, every second one on a lighter ground, two columns
// apart. When it is too wide for w the widest columns are cut, and end in "…";
// their rows, and those with more cells than the header, are added to cutOff.
func table(header string, rows []string, w int, cutOff *[]string) []string {
	head := tableCells(header)
	n := len(head)
	// The ground of each line: the header's, none, the lighter one, none, ...
	grounds := []color.Color{inkTableHead}
	for i := range rows {
		if i%2 == 1 {
			grounds = append(grounds, inkTableRow)
		} else {
			grounds = append(grounds, nil)
		}
	}
	cells := make([][]string, 0, len(rows)+1) // rendered, one line each
	widths := make([]int, n)
	add := func(cs []string, isHead bool) {
		bg := grounds[len(cells)]
		row := make([]string, n)
		for i := range row {
			if i >= len(cs) {
				continue
			}
			runs := parseInline(cs[i])
			if isHead {
				// The header is bold pink text only, so the band is one style.
				runs = []run{{text: runsText(runs), kind: kindHeading}}
			}
			gs := glyphs(runs)
			for k := range gs {
				if gs[k].s == "\n" || gs[k].s == "\t" {
					gs[k].s, gs[k].w = " ", 1
				}
			}
			row[i] = renderCellsOn(gs, bg)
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
		t := 2 * n // a margin of one column on each side, and a gap of two between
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
	headStyle := lipgloss.NewStyle().Background(inkTableHead)
	var out []string
	for ri, row := range cells {
		st := lipgloss.NewStyle()
		if grounds[ri] != nil {
			st = st.Background(grounds[ri])
		}
		if ri == 0 {
			st = headStyle
		}
		var line strings.Builder
		line.WriteString(st.Render(" "))
		fits := total() <= w
		for i, c := range row {
			fits = fits && ansi.StringWidth(c) <= widths[i]
			c = ansi.Truncate(c, widths[i], "…")
			if i > 0 {
				line.WriteString(st.Render("  "))
			}
			line.WriteString(c)
			if gap := widths[i] - ansi.StringWidth(c); gap > 0 {
				line.WriteString(st.Render(strings.Repeat(" ", gap)))
			}
		}
		line.WriteString(st.Render(" "))
		out = append(out, ansi.Truncate(line.String(), w, ""))
		source := header
		if ri > 0 {
			source = rows[ri-1]
			fits = fits && len(tableCells(source)) <= n
		}
		if !fits {
			*cutOff = append(*cutOff, source)
		}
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

// runsText is the text of runs without their styles.
func runsText(runs []run) string {
	var t strings.Builder
	for _, r := range runs {
		t.WriteString(r.text)
	}
	return t.String()
}

// heading is a heading of the given level (1 to 3). A level 1 heading is a
// band as wide as w, on its own ground; a level 2 heading is bold pink text,
// with a line of dim pink ─ as wide as its text under it; a level 3 heading is
// bold light pink text. The text starts two columns in (none when w is too
// small). The marks of inline text (`code`, links, ~~strike~~) are kept in
// every level. The blank lines around a heading are put by layoutMarkdown.
func heading(level int, text string, w int) []string {
	runs := parseInline(text)
	markW := 2
	if w < 4 {
		markW = 0
	}
	pad := strings.Repeat(" ", markW)
	k := kindHeading
	switch level {
	case 1:
		k = kindH1
	case 3:
		k = kindH3
	}
	for i := range runs {
		if kd := runs[i].kind; kd == kindPlain || (kd == kindEm && level > 1) {
			runs[i].kind = k
		}
	}
	lines := layout(glyphs(runs), max(w-markW, 1))
	out := make([]string, len(lines))
	widest := 0
	for i, l := range lines {
		used := 0
		for _, c := range l {
			used += c.w
		}
		widest = max(widest, used)
		if level == 1 {
			ground := lipgloss.NewStyle().Background(inkH1Ground)
			lead := ""
			if markW > 0 {
				lead = ground.Render(pad)
			}
			fill := ground.Render(strings.Repeat(" ", max(w-markW-used, 0)))
			out[i] = ansi.Truncate(lead+renderCellsOn(l, inkH1Ground)+fill, w, "")
			continue
		}
		out[i] = ansi.Truncate(pad+renderCells(l), w, "")
	}
	if level == 2 && widest > 0 {
		out = append(out, ansi.Truncate(pad+styleInk(inkPinkDim).Render(strings.Repeat("─", widest)), w, ""))
	}
	return out
}
