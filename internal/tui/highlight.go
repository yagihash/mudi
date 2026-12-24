package tui

import (
	"strings"
	"sync"
	"time"

	"github.com/alecthomas/chroma/v3"
	"github.com/alecthomas/chroma/v3/lexers"
	"github.com/charmbracelet/x/ansi"
)

// span is a piece of one line of code and the ink it is shown in.
type span struct {
	text string
	ink  codeInk
}

// codeInk is the meaning of a color inside a code block. The palette gives
// each one its color (palette.go); chroma's own styles are not used.
type codeInk int

const (
	inkNone codeInk = iota
	inkKeywordTok
	inkStringTok
	inkNumberTok
	inkCommentTok
	inkFuncTok
)

// inkOf maps a chroma token to the ink it is shown in.
func inkOf(t chroma.TokenType) codeInk {
	switch {
	case t.InCategory(chroma.Keyword):
		return inkKeywordTok
	case t.InSubCategory(chroma.LiteralString):
		return inkStringTok
	case t.InSubCategory(chroma.LiteralNumber):
		return inkNumberTok
	case t.InCategory(chroma.Comment):
		return inkCommentTok
	case t == chroma.NameFunction || t == chroma.NameFunctionMagic:
		return inkFuncTok
	}
	return inkNone
}

// Blocks larger than these are not colored: chroma's lexers backtrack, and a
// crafted block takes time that grows quickly with its size. The only place
// the limit is set.
const (
	maxHighlightBytes = 4 << 10
	maxHighlightLines = 400
)

// highlightMatchTimeout bounds each attempt of a lexer rule to match, as
// chroma v2 did. chroma v3's default is 2s and its rules have no backtracking
// stack limit, so a crafted block would hold the screen that long.
const highlightMatchTimeout = 250 * time.Millisecond

// highlightBudget bounds the coloring of one block: a crafted one can come near
// the limit of a match many times. A variable for tests.
var highlightBudget = 500 * time.Millisecond

// slowLexers has the lexers a block went over the budget with. They color
// nothing more until mudi ends, so that many such blocks cost no more than one.
var slowLexers sync.Map

// chroma reads MatchTimeout when a lexer is first compiled, on its first
// Tokenise, so it is set before any block is colored.
func init() {
	chroma.MatchTimeout = highlightMatchTimeout
}

// highlight splits the lines of a code block into spans, one list for each
// line. It returns nil when the block is not to be colored: no language, a
// language chroma does not know, or a text it cannot split, or a block over the size limit. The text of the
// spans of a line joins to that line, whatever the lexer did.
func highlight(lang string, lines []string) [][]span {
	if lang == "" || len(lines) == 0 {
		return nil
	}
	if len(lines) > maxHighlightLines {
		return nil
	}
	size := len(lines)
	for _, l := range lines {
		size += len(l)
	}
	if size > maxHighlightBytes {
		return nil
	}
	lex := lexers.Get(lang)
	if lex == nil {
		return nil
	}
	out := splitInTime(lex, strings.Join(lines, "\n"), len(lines))
	if out == nil {
		return nil
	}
	// The lexer may add a newline at the end; the lines are the ones given.
	if len(out) < len(lines) {
		return nil
	}
	out = out[:len(lines)]
	for i, l := range lines {
		var b strings.Builder
		for _, s := range out[i] {
			b.WriteString(s.text)
		}
		if b.String() != l {
			return nil
		}
	}
	return out
}

// splitInTime is splitTokens within highlightBudget, and nil when that is not
// enough. chroma can not be interrupted inside a match, so it runs apart: it is
// left at the budget and ends by itself at the next token.
func splitInTime(lex chroma.Lexer, src string, lines int) [][]span {
	name := lex.Config().Name
	if _, slow := slowLexers.Load(name); slow {
		return nil
	}
	end := time.Now().Add(highlightBudget)
	done := make(chan [][]span, 1)
	go func() { done <- splitTokens(lex, src, lines, end) }()
	select {
	case out := <-done:
		return out
	case <-time.After(highlightBudget):
		slowLexers.Store(name, true)
		return nil
	}
}

// splitTokens runs lex over src and splits the tokens into spans, one list for
// each line. It returns nil when the lexer cannot split the text: chroma's
// token iterator panics when lexing fails partway, and that is caught here. It
// gives up, with nil, at the first token after end.
func splitTokens(lex chroma.Lexer, src string, lines int, end time.Time) (out [][]span) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	it, err := lex.Tokenise(src, chroma.WithState("root"), chroma.WithEnsureLF(true))
	if err != nil {
		return nil
	}
	out = make([][]span, 1, lines)
	for tok := range it {
		if time.Now().After(end) {
			return nil
		}
		ink := inkOf(tok.Type)
		parts := strings.Split(tok.Value, "\n")
		for i, p := range parts {
			if i > 0 {
				out = append(out, nil)
			}
			if p == "" {
				continue
			}
			if l := out[len(out)-1]; len(l) > 0 && l[len(l)-1].ink == ink {
				l[len(l)-1].text += p
			} else {
				out[len(out)-1] = append(out[len(out)-1], span{p, ink})
			}
		}
	}
	return out
}

// cutSpans keeps the first w columns of spans (tabs are four spaces). When
// something is cut it keeps w-1 columns and reports it, so the caller can end
// the line in "…". The text is cut before it is colored, so no color is left
// open at the cut.
func cutSpans(spans []span, w int) (kept []span, cut bool) {
	total := 0
	for i := range spans {
		spans[i].text = strings.ReplaceAll(spans[i].text, "\t", "    ")
		total += ansi.StringWidth(spans[i].text)
	}
	if total <= w {
		return spans, false
	}
	room := max(w-1, 0)
	for _, s := range spans {
		if room == 0 {
			break
		}
		t := ansi.Truncate(s.text, room, "")
		if t != "" {
			kept = append(kept, span{t, s.ink})
			room -= ansi.StringWidth(t)
		}
	}
	return kept, w > 0
}
