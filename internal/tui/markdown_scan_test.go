package tui

import (
	"math/rand"
	"strings"
	"testing"
	"time"
	"unicode"
)

// parseMarkup finds where an emphasis closes and where a link ends in tables
// made once for a line (emCloses, linkEnds), and bareURLLen counts the
// brackets of a URL once. They stand for the plain scans below, which are kept
// here as what they mean: each is easy to read, and reads on to the end of the
// line for every marker that never closes.

// scanEmClose is the index of the marker m that closes an emphasis whose text
// starts at from, or -1.
func scanEmClose(rs []rune, from int, m rune) int {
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

// scanLink reads [text](url) at the start of rs and returns the text, the url
// and the number of runes it took.
func scanLink(rs []rune, image bool) (text, url string, n int, ok bool) {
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

// scanBareURLLen is the number of runes of the http(s) URL that starts rs, or
// 0, counting the brackets again for each ")" at its end.
func scanBareURLLen(rs []rune) int {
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

// checkInlineScans compares the tables with the plain scans at every index of
// line.
func checkInlineScans(t *testing.T, line string) {
	t.Helper()
	rs := []rune(line)
	for _, m := range []rune{'_', '*'} {
		closes := emCloses(rs, m)
		for from := 1; from < len(rs); from++ {
			if got, want := closes[from], scanEmClose(rs, from, m); got != want {
				t.Fatalf("%q: an emphasis of %q from %d closes at %d, the scan says %d", line, m, from, got, want)
			}
		}
	}
	links := newLinkEnds(rs)
	for at := range rs {
		for _, image := range []bool{false, true} {
			text, url, n, ok := links.parse(rs, at, image)
			wantText, wantURL, wantN, wantOK := scanLink(rs[at:], image)
			if text != wantText || url != wantURL || n != wantN || ok != wantOK {
				t.Fatalf("%q: the link at %d (image %v) is %q %q %d %v, the scan says %q %q %d %v",
					line, at, image, text, url, n, ok, wantText, wantURL, wantN, wantOK)
			}
		}
		if got, want := bareURLLen(rs[at:]), scanBareURLLen(rs[at:]); got != want {
			t.Fatalf("%q: the URL at %d is %d runes long, the scan says %d", line, at, got, want)
		}
	}
}

func TestInlineScansMatchThePlainScans(t *testing.T) {
	pieces := []string{
		"*", "*", "_", "_", "**", " ", " ", "a", "b", "1", "あ", "[", "]", "(", ")", "!",
		"h", "https://", "http://", ".", ",", "'", "\t",
	}
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 20000; i++ {
		var sb strings.Builder
		for n := r.Intn(24); n > 0; n-- {
			sb.WriteString(pieces[r.Intn(len(pieces))])
		}
		checkInlineScans(t, sb.String())
	}
}

func FuzzInlineScans(f *testing.F) {
	for _, s := range []string{
		"", "*a*", "_a_ b_", "a_b_c", "**a** *b*", "*a **b** c*", "* a*", "***",
		"[t](u) ![a](b)", "[](u) ![](u)", "[t](u v)", "[t] (u)", "[a[b](c)",
		"(see https://x.example/a(b)).", "https://x.example/a))).", "https://", "http://a,", "h",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, line string) {
		// The plain scans are run from every index, so a long line takes
		// long, and proves no more than a short one.
		if len(line) > 2000 {
			t.Skip()
		}
		checkInlineScans(t, line)
	})
}

// A line full of markers that never close, or of words that only start like a
// URL, is read in linear time. Like TestMarkdownLinearOnUnclosed this takes no
// clock: each line is a megabyte, which parseInline reads in about 0.03s (0.3s
// with -race) when it is linear. With the plain scans above the same lines
// took from 1 to 27 seconds at 64 KiB, the longest body GitHub takes, which
// makes minutes to hours for a megabyte. The deadline is far from both.
func TestParseInlineLinearOnLongLines(t *testing.T) {
	const size = 1 << 20
	lines := []struct{ name, start, unit string }{
		{"emphasis of * that never closes", "", "*a "},
		{"emphasis of _ that never closes", "", "_a "},
		{"words that start like a URL", "", " h"},
		{"brackets that never close", "", "["},
		{"links whose URL never closes", "", "[a](b"},
		{"images whose URL never closes", "", "![a](b"},
		{"a URL that ends in brackets", "https://a", ")"},
	}
	for _, l := range lines {
		line := l.start + strings.Repeat(l.unit, size/len(l.unit))
		done := make(chan []run, 1)
		go func() { done <- parseInline(line) }()
		select {
		case runs := <-done:
			if len(runs) == 0 {
				t.Errorf("%s: no text", l.name)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: not read in 10s (about 0.03s when linear, 0.3s with -race)", l.name)
		}
	}
}

// A "<" that does not start a whole tag is read without allocating, whatever
// follows it: a text can be full of them, and each is read up to maxTagLen
// runes.
func TestParseTagThatIsNoTagDoesNotAllocate(t *testing.T) {
	for _, s := range []string{
		"<a " + strings.Repeat(`href="x" `, 300),
		"<a " + strings.Repeat("b=c ", 600),
		"<a " + strings.Repeat("<a ", 600),
		`<a href="` + strings.Repeat("x", 2*maxTagLen),
	} {
		rs := []rune(s)
		if _, _, ok := parseTag(rs); ok {
			t.Fatalf("%.24q...: read as a tag", s)
		}
		if n := testing.AllocsPerRun(10, func() { parseTag(rs) }); n != 0 {
			t.Errorf("%.24q...: %v allocations", s, n)
		}
	}
}

// A URL longer than maxLinkLen is shown as a link is, but is not one: the URL
// of a link is written on every line its text covers.
func TestRenderMarkdownLongURLIsNotALink(t *testing.T) {
	const w = 80
	short := "https://x.example/" + strings.Repeat("a", maxLinkLen-len("https://x.example/"))
	long := short + "a"
	for _, tc := range []struct {
		name, in string
		linked   bool
	}{
		{"bare, at the limit", short, true},
		{"bare, over it", long, false},
		{"in a link, at the limit", "[t](" + short + ")", true},
		{"in a link, over it", "[t](" + long + ")", false},
		{"in a tag, at the limit", `<a href="` + short[:maxTagLen-32] + `">t</a>`, true},
	} {
		got := strings.Join(renderMarkdown(tc.in, w, numbersInk), "\n")
		if linked := strings.Contains(got, "\x1b]8;;https://"); linked != tc.linked {
			t.Errorf("%s: linked = %v, want %v", tc.name, linked, tc.linked)
		}
		if !strings.Contains(got, "\x1b[4;") {
			t.Errorf("%s: not shown as a link", tc.name)
		}
	}
	// The whole URL is still shown, and the output grows with its length,
	// not with the square of it: twice the URL is about twice the output.
	size := func(n int) int {
		url := "https://x.example/" + strings.Repeat("a", n)
		lines := renderMarkdown(url, w, numbersInk)
		if got := strings.ReplaceAll(bareText(lines), "\n", ""); got != url {
			t.Fatalf("a URL of %d bytes is shown as %d bytes", len(url), len(got))
		}
		total := 0
		for _, l := range lines {
			total += len(l)
		}
		return total
	}
	if one, two := size(40000), size(80000); two > 2*one+one/2 {
		t.Errorf("the output is %d bytes for a URL of 40000 bytes and %d for one of 80000", one, two)
	}
}
