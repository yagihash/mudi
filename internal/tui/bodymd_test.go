package tui

import (
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/yagihash/mudi/internal/state"
)

const mdIssue = "# Heading\n\nSome **bold** text and `code` with [a link](https://example.com/x).\n\n" +
	"1. first step\n2. second step\n\n- [ ] todo\n- [x] done\n\n" +
	"```go\nfmt.Println(\"hi\")\n```\n\n" +
	"| a | b |\n|---|---|\n| 1 | 2 |\n\n> quoted words\n\n<!-- hidden note -->\n\nend\x1b[31m\x07"

// noMarkup fails when text still has the symbols of Markdown or a control character.
func noMarkup(t *testing.T, where, text string) {
	t.Helper()
	plain := strip(text)
	for _, bad := range []string{"# ", "**", "`", "](", "|---", "| a", "> ", "- [", "<!--", "hidden note", "```", "\x1b[31m", "\x07"} {
		if strings.Contains(plain, bad) {
			t.Errorf("%s shows %q:\n%s", where, bad, plain)
		}
	}
	for _, want := range []string{"Heading", "bold", "first step", "todo", "quoted words"} {
		if !strings.Contains(plain, want) {
			t.Errorf("%s lacks %q:\n%s", where, want, plain)
		}
	}
	if !strings.Contains(text, "\x1b[") {
		t.Errorf("%s has no color", where)
	}
}

// pink fails unless the numbers are the pink "1." (and not the yellow badge),
// and every element of the Markdown ink is there.
func pink(t *testing.T, where, text string) {
	t.Helper()
	if !strings.Contains(strip(text), "1  first step") || !strings.Contains(strip(text), "2  second step") {
		t.Errorf("%s: numbers are not 1 2:\n%s", where, strip(text))
	}
	if strings.Contains(text, "48;5;220") {
		t.Errorf("%s: yellow badge", where)
	}
	plain := strip(text)
	for _, want := range []string{"  Heading", "✓  done", "○  todo", "1 of 2 done", "┃ quoted words", " go ", " 1  fmt.Println"} {
		if !strings.Contains(plain, want) {
			t.Errorf("%s lacks %q:\n%s", where, want, plain)
		}
	}
	for name, sgr := range map[string]string{
		"pink number": "1;38;5;212",
		"h1 band":     "48;2;58;31;56",
		"inline code": "48;2;46;36;48",
		"done tick":   "38;5;42",
		"table band":  "48;2;74;42;64",
		"code tag":    "48;5;212",
		"code box":    "48;2;35;39;49",
	} {
		if !strings.Contains(text, sgr) {
			t.Errorf("%s lacks the %s (%s)", where, name, sgr)
		}
	}
}

func TestBodyTabIsMarkdown(t *testing.T) {
	is := state.Issue{Number: 5, Title: "t", Body: mdIssue}
	m := New(listOf([]state.Issue{is}, nil), Options{MaxSessions: 3})
	m = sized(settleModel(m, m.Init()), 120, 40)
	m.tab = TabBody
	text := strings.Join(m.rightLines(60, 40, true), "\n")
	noMarkup(t, "body tab", text)
	pink(t, "body tab", text)
}

func TestStartScreenIsMarkdown(t *testing.T) {
	m := startModel(t, mdIssue, 60, 60)
	text := m.render()
	// Above the body are the lines its view does not show whole, as they
	// are written (TestStartScreenShowsWhatTheMarkdownViewHides).
	at := strings.Index(text, "Body")
	if at < 0 || !strings.Contains(strip(text[:at]), "<!-- hidden note -->") {
		t.Fatalf("no hidden lines above the body:\n%s", strip(text))
	}
	text = text[at:]
	noMarkup(t, "start screen", text)
	pink(t, "start screen", text)
}

func TestAnswerScreenIsMarkdown(t *testing.T) {
	m := answerModel(t, &fakeActions{}, mdIssue, 60, 60)
	text := m.render()
	noMarkup(t, "answer screen", text)
	pink(t, "answer screen", text)
}

func TestMarkdownBodyFitsNarrowScreenAndScrollsToTheEnd(t *testing.T) {
	long := strings.Repeat(mdIssue+"\n\n", 4)
	for name, m := range map[string]Model{
		"start":  startModel(t, long, 40, 12),
		"answer": answerModel(t, &fakeActions{}, long, 40, 12),
	} {
		m := m
		first := strip(m.render())
		for i := 0; i < 80; i++ {
			m, _ = special(m, tea.KeyPgDown)
		}
		got := m.render()
		for _, l := range strings.Split(got, "\n") {
			if lipgloss.Width(l) > 40 {
				t.Errorf("%s: %q is wider than 40", name, l)
			}
		}
		last := strip(got)
		if last == first {
			t.Errorf("%s: pgdn did not scroll", name)
		}
		lines := strings.Split(last, "\n")
		rng := strings.TrimSpace(lines[len(lines)-2])
		body := len(m.composeBody())
		if !strings.HasSuffix(rng, " of "+strconv.Itoa(body)) || !strings.Contains(last, "end") {
			t.Errorf("%s: range %q (body %d lines), end not shown:\n%s", name, rng, body, last)
		}
	}
}
