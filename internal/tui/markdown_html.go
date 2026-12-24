package tui

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// The HTML of a Markdown text is read in two places. parseInline reads the
// tags inside a line (<sub>, <kbd>, <a>, <img>, <br>, ...) and shows their
// content in the look of the tag, without the tag. expandHTMLBlocks reads the
// tags that make blocks (<details>, <summary>, <hr>, <p>, <div>) and turns
// them into lines of the text before layoutMarkdown reads it: a blank line, or
// a line that starts with a NUL (which a text cannot hold: textsafe drops it).
const (
	blockHR     = "\x00hr"
	detailsMark = "\x00details\x00" // + the title of the summary ("" when there is none)
	summaryMark = "\x00summary\x00" // + the title: a <summary> outside <details>
)

// maxTagLen is the longest tag read: what is longer is text. It keeps a line
// of unclosed quotes linear.
const maxTagLen = 1024

// htmlTag is a tag read from a line.
type htmlTag struct {
	name    string // in lower case
	closing bool
	attrs   map[string]string // names in lower case
}

func isASCIILetter(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }

func isTagSpace(r rune) bool { return r == ' ' || r == '\t' }

// parseTag reads a tag at the start of rs and returns it and the number of
// runes it took. Anything that is not a whole tag (a "<" before a space or a
// digit, "<-", a tag that is not closed by ">", <https://...>) is not.
//
// The tag is read twice: scanTag first finds its ">", and only a tag that
// has one is read again for its attributes. Most "<" of a text that is full
// of them are not tags, and each is read up to maxTagLen runes, so reading
// one that is not a tag allocates nothing.
func parseTag(rs []rune) (t htmlTag, n int, ok bool) {
	if len(rs) > maxTagLen {
		rs = rs[:maxTagLen]
	}
	name, n, closing, ok := scanTag(rs, nil)
	if !ok {
		return t, 0, false
	}
	t.name, t.closing = strings.ToLower(string(name)), closing
	if !closing {
		scanTag(rs, func(name, val []rune) {
			k := strings.ToLower(string(name))
			if t.attrs == nil {
				t.attrs = map[string]string{}
			}
			if _, dup := t.attrs[k]; !dup {
				t.attrs[k] = string(val)
			}
		})
	}
	return t, n, true
}

// scanTag reads a tag at the start of rs: its name as written, the number of
// runes up to and with its ">", and whether it is a closing tag. attr, when
// it is not nil, is called for each attribute that has a name and a value, in
// the order they are written.
func scanTag(rs []rune, attr func(name, val []rune)) (name []rune, n int, closing, ok bool) {
	if len(rs) < 2 || rs[0] != '<' {
		return nil, 0, false, false
	}
	i := 1
	if rs[i] == '/' {
		closing = true
		i++
	}
	start := i
	for i < len(rs) && (isASCIILetter(rs[i]) || (i > start && rs[i] >= '0' && rs[i] <= '9')) {
		i++
	}
	if i == start || i >= len(rs) {
		return nil, 0, false, false
	}
	switch rs[i] {
	case ' ', '\t', '/', '>':
	default:
		return nil, 0, false, false
	}
	name = rs[start:i]
	for i < len(rs) {
		for i < len(rs) && isTagSpace(rs[i]) {
			i++
		}
		if i >= len(rs) {
			break
		}
		switch rs[i] {
		case '>':
			return name, i + 1, closing, true
		case '/':
			i++
			continue
		}
		ns := i
		for i < len(rs) && !isTagSpace(rs[i]) && rs[i] != '=' && rs[i] != '>' && rs[i] != '/' {
			i++
		}
		ne := i
		for i < len(rs) && isTagSpace(rs[i]) {
			i++
		}
		if i >= len(rs) || rs[i] != '=' {
			if i == ns {
				i++ // a stray "=": skip it
			}
			continue
		}
		i++
		for i < len(rs) && isTagSpace(rs[i]) {
			i++
		}
		if i >= len(rs) {
			break
		}
		var val []rune
		if q := rs[i]; q == '"' || q == '\'' {
			end := i + 1
			for end < len(rs) && rs[end] != q {
				end++
			}
			if end >= len(rs) {
				return nil, 0, false, false
			}
			val = rs[i+1 : end]
			i = end + 1
		} else {
			vs := i
			for i < len(rs) && !isTagSpace(rs[i]) && rs[i] != '>' {
				i++
			}
			val = rs[vs:i]
		}
		if ne > ns && attr != nil {
			attr(rs[ns:ne], val)
		}
	}
	return nil, 0, false, false
}

// htmlState is the tags that are open at a point of a line.
type htmlState struct {
	bold, em, strike, dim int
	link                  bool
	url                   string // "" for a link that cannot be opened
}

func dec(n *int) { *n = max(*n-1, 0) }

// apply gives the plain runs the look of the open tags.
func (st *htmlState) apply(runs []run) []run {
	for i := range runs {
		r := &runs[i]
		if r.kind == kindCode {
			continue
		}
		if st.link && r.url == "" {
			r.url = st.url
		}
		if r.kind != kindPlain {
			continue
		}
		switch {
		case st.link:
			r.kind = kindLink
		case st.bold > 0:
			r.kind = kindBold
		case st.strike > 0:
			r.kind = kindStrike
		case st.em > 0:
			r.kind = kindEm
		case st.dim > 0:
			r.kind = kindDim
		}
	}
	return runs
}

// parseInline reads a line: its HTML tags, then the Markdown marks between
// them (parseMarkup). The tags are not shown: their content is, in the look of
// the tag; a tag that is not closed holds to the end of the line, a closing
// tag with no opener is dropped, and an unknown tag is dropped with its
// content kept. A tag inside an inline `code` span is text.
func parseInline(s string) []run {
	if !strings.Contains(s, "<") {
		return parseMarkup(s)
	}
	rs := []rune(s)
	ticks := make([]bool, len(rs))
	for k, r := range rs {
		ticks[k] = r == '`'
	}
	spanClose := codeSpanCloses(ticks)
	var (
		out   []run
		st    htmlState
		chunk int // where the text that is not yet read starts
	)
	flush := func(end int) {
		if end > chunk {
			out = append(out, st.apply(parseMarkup(string(rs[chunk:end])))...)
		}
	}
	for i := 0; i < len(rs); {
		switch rs[i] {
		case '`':
			n := backtickCount(rs, i)
			if c := spanClose[i]; c >= 0 {
				i = c
			}
			i += n
			continue
		case '<':
			t, n, ok := parseTag(rs[i:])
			if !ok {
				break
			}
			flush(i)
			i += n
			switch {
			case !t.closing && (t.name == "code" || t.name == "kbd"):
				_, cs, ce := htmlCodeRegion(rs, i-n, t)
				i = max(ce+closeLen(rs, ce), i)
				if text := string(rs[cs:ce]); text != "" {
					out = append(out, run{text: "\u00a0" + text + "\u00a0", kind: kindCode, url: st.codeURL()})
				}
			case !t.closing && t.name == "img":
				text := "image"
				if alt := strings.TrimSpace(t.attrs["alt"]); alt != "" {
					text = "image: " + alt
				}
				out = append(out, st.apply([]run{{text: text, kind: kindRef}})...)
			case !t.closing && t.name == "br":
				out = append(out, run{text: "\n"})
			case t.name == "a":
				st.link = false
				if href, has := t.attrs["href"]; has && !t.closing {
					st.link, st.url = true, openableURL(href)
				}
			default:
				st.toggle(t)
			}
			chunk = i
			continue
		}
		i++
	}
	flush(len(rs))
	return out
}

// htmlCodeRegion is the one place that decides where an HTML <code> or <kbd>
// that opens at rs[at:] (t is its tag) holds: its content is rs[cs:ce], up to
// the closing tag of the same name or the end of the line. What is inside is
// text: a tag in it is not read.
func htmlCodeRegion(rs []rune, at int, t htmlTag) (end, cs, ce int) {
	_, n, _ := parseTag(rs[at:])
	cs = at + n
	for j := cs; j < len(rs); j++ {
		if rs[j] != '<' {
			continue
		}
		if t2, n2, ok := parseTag(rs[j:]); ok && t2.closing && t2.name == t.name {
			return j + n2, cs, j
		}
	}
	return len(rs), cs, len(rs)
}

// closeLen is the length of the closing tag that follows a code content that
// ends at ce (0 at the end of the line).
func closeLen(rs []rune, ce int) int {
	if ce >= len(rs) {
		return 0
	}
	_, n, _ := parseTag(rs[ce:])
	return n
}

// codeURL is the link a code run sits in.
func (st *htmlState) codeURL() string {
	if st.link {
		return st.url
	}
	return ""
}

// toggle opens or closes the look of a tag; any other tag does nothing.
func (st *htmlState) toggle(t htmlTag) {
	var n *int
	switch t.name {
	case "sub", "sup", "small":
		n = &st.dim
	case "b", "strong":
		n = &st.bold
	case "i", "em":
		n = &st.em
	case "s", "del", "strike":
		n = &st.strike
	default:
		return
	}
	if t.closing {
		dec(n)
	} else {
		*n++
	}
}

// isImageLine reports whether line is only an image, in Markdown or HTML.
func isImageLine(line string) bool {
	t := strings.TrimSpace(line)
	if imageLineRe.MatchString(t) {
		return true
	}
	rs := []rune(t)
	tag, n, ok := parseTag(rs)
	return ok && n == len(rs) && tag.name == "img" && !tag.closing
}

// blockTagPiece is a part of a line cut at the tags that make blocks.
type blockTagPiece struct {
	text  string // a piece of text, or the mark of a block tag
	tag   string // "", or the name of the tag
	close bool
}

// splitBlockTags cuts a line at <details>, <summary>, <hr>, <p> and <div>
// (outside inline code). A line without such a tag, and a line of a table, is
// returned as it is. The title of a summary is its content up to </summary> (or
// the end of the line).
func splitBlockTags(line string, inItem bool) []blockTagPiece {
	if !strings.Contains(line, "<") || strings.HasPrefix(strings.TrimSpace(line), "|") {
		return []blockTagPiece{{text: line}}
	}
	rs := []rune(line)
	ticks := make([]bool, len(rs))
	for k, r := range rs {
		ticks[k] = r == '`'
	}
	spanClose := codeSpanCloses(ticks)
	var (
		pieces []blockTagPiece
		cur    int // where the text that is not yet cut starts
		cut    bool
		drops  [][2]int // tags dropped inside a list item (start, end in rs)
	)
	// withDrops is rs[from:end] with each dropped tag as one space (not after
	// a space).
	withDrops := func(from, end int) string {
		var b strings.Builder
		at := from
		sp := func() {
			if s := b.String(); s == "" || !strings.HasSuffix(s, " ") {
				b.WriteByte(' ')
			}
		}
		for _, d := range drops {
			if d[0] < from || d[1] > end {
				continue
			}
			b.WriteString(string(rs[at:d[0]]))
			sp()
			at = d[1]
			for at < end && rs[at] == ' ' {
				at++
			}
		}
		b.WriteString(string(rs[at:end]))
		return b.String()
	}
	text := func(end int) {
		s := withDrops(cur, end)
		if cut {
			s = strings.TrimSpace(s)
		}
		if strings.TrimSpace(s) != "" {
			pieces = append(pieces, blockTagPiece{text: s})
		}
	}
	for i := 0; i < len(rs); {
		switch rs[i] {
		case '`':
			n := backtickCount(rs, i)
			if c := spanClose[i]; c >= 0 {
				i = c
			}
			i += n
			continue
		case '<':
			t, n, ok := parseTag(rs[i:])
			if !ok {
				break
			}
			switch t.name {
			case "code", "kbd":
				if !t.closing {
					end, _, _ := htmlCodeRegion(rs, i, t)
					i = end
					continue
				}
				i += n
				continue
			case "hr":
			case "details", "p", "div", "summary":
				if inItem { // inside a list item the tag is dropped, the item goes on
					drops = append(drops, [2]int{i, i + n})
					i += n
					continue
				}
			default:
				i += n
				continue
			}
			text(i)
			cut = true
			i += n
			p := blockTagPiece{tag: t.name, close: t.closing}
			if t.name == "summary" && !t.closing {
				end := len(rs)
				for j := i; j < len(rs); j++ {
					if rs[j] != '<' {
						continue
					}
					if t2, _, ok := parseTag(rs[j:]); ok && t2.closing && t2.name == "summary" {
						end = j
						break
					}
				}
				p.text = strings.TrimSpace(string(rs[i:end]))
				i = end
			}
			if !(t.name == "summary" && t.closing) {
				pieces = append(pieces, p)
			}
			cur = i
			continue
		}
		i++
	}
	if !cut {
		if len(drops) > 0 {
			line = strings.TrimRight(withDrops(0, len(rs)), " ")
		}
		return []blockTagPiece{{text: line}}
	}
	text(len(rs))
	return pieces
}

var quotePrefixRe = regexp.MustCompile(`^ {0,3}(?:> ?)+`)

// listItemLines says, for each line, whether it is inside a list item: a line
// of a mark (also in a quote) and the indented lines that follow it. This is
// the one place that decides it.
func listItemLines(lines []string) []bool {
	in := make([]bool, len(lines))
	for k, line := range lines {
		rest := quotePrefixRe.ReplaceAllString(line, "")
		switch {
		case listItemRe.MatchString(rest):
			in[k] = true
		case k > 0 && in[k-1] && strings.TrimSpace(rest) != "" && strings.HasPrefix(rest, " "):
			in[k] = true
		}
	}
	return in
}

// expandHTMLBlocks turns the block tags of the lines of a text into the lines
// layoutMarkdown reads: a blank line (around <p> and <div>, and for a line
// that has only tags that show nothing), blockHR, and the marks of a details
// heading. A <details> is a heading line "Details" unless a <summary> follows
// it.
func expandHTMLBlocks(lines []string) []string {
	out := make([]string, 0, len(lines))
	waiting := false // a <details> has not got its heading yet
	heading := func(title string) {
		out = append(out, detailsMark+title)
		waiting = false
	}
	items := listItemLines(lines)
	for k, line := range lines {
		for _, p := range splitBlockTags(line, items[k]) {
			if strings.TrimSpace(p.text) == "" && p.tag == "" {
				out = append(out, p.text)
				continue
			}
			switch {
			case p.tag == "summary":
				if waiting {
					heading(p.text)
				} else {
					out = append(out, summaryMark+p.text)
				}
			case p.tag == "details" && !p.close:
				if waiting {
					heading("")
				}
				waiting = true
			case p.tag == "hr":
				if waiting {
					heading("")
				}
				out = append(out, blockHR)
			case p.tag != "": // </details>, <p>, </p>, <div>, </div>
				if waiting {
					heading("")
				}
				out = append(out, "")
			case strings.Contains(p.text, "<") && strings.TrimSpace(runsText(parseInline(p.text))) == "":
				out = append(out, "") // tags that show nothing
			default:
				if waiting {
					heading("")
				}
				out = append(out, p.text)
			}
		}
	}
	if waiting {
		heading("")
	}
	return out
}

// detailsHeading is the line of a <details>: a pink ▸ and the title in bold
// white ("Details" when it has none), and, for a <details>, "(folded on
// GitHub)" in gray at the right edge of its last line (under it when it does
// not fit).
func detailsHeading(title string, folded bool, w int) []string {
	runs := parseInline(title)
	if strings.TrimSpace(runsText(runs)) == "" {
		runs = []run{{text: "Details"}}
	}
	for i := range runs {
		if runs[i].kind == kindPlain {
			runs[i].kind = kindBold
		}
	}
	m0 := margin(w)
	hang := m0 + 2
	lead := strings.Repeat(" ", m0) + styleInk(inkPink).Render("▸") + " "
	lines := blockWith(lead, strings.Repeat(" ", hang), hang, runs, w)
	if folded {
		const note = "(folded on GitHub)"
		last := len(lines) - 1
		if lw := ansi.StringWidth(lines[last]); lw+1+len(note) <= w {
			lines[last] += strings.Repeat(" ", w-lw-len(note)) + paint(toneMuted, note)
		} else {
			line := strings.Repeat(" ", max(w-len(note), 0)) + paint(toneMuted, note)
			lines = append(lines, ansi.Truncate(line, w, ""))
		}
	}
	return lines
}
