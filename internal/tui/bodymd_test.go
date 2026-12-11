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

// gray is true when the numbers are the gray "1." and there is no yellow badge.
func gray(t *testing.T, where, text string) {
	t.Helper()
	if !strings.Contains(strip(text), "1. first step") || !strings.Contains(strip(text), "2. second step") {
		t.Errorf("%s: numbers are not 1. 2.:\n%s", where, strip(text))
	}
	if strings.Contains(text, "48;5;") && strings.Contains(text, " 1 ") {
		t.Errorf("%s: yellow badge", where)
	}
	if strings.Contains(strip(text), " 1  first") {
		t.Errorf("%s: badge number", where)
	}
}

func TestBodyTabIsMarkdown(t *testing.T) {
	is := state.Issue{Number: 5, Title: "t", Body: mdIssue}
	m := New(listOf([]state.Issue{is}, nil), Options{MaxSessions: 3})
	m = sized(settleModel(m, m.Init()), 120, 40)
	m.tab = TabBody
	text := strings.Join(m.rightLines(60, 40, true), "\n")
	noMarkup(t, "body tab", text)
	gray(t, "body tab", text)
}

func TestStartScreenIsMarkdown(t *testing.T) {
	m := startModel(t, mdIssue, 60, 60)
	text := m.render()
	noMarkup(t, "start screen", text)
	gray(t, "start screen", text)
}

func TestAnswerScreenIsMarkdown(t *testing.T) {
	m := answerModel(t, &fakeActions{}, mdIssue, 60, 60)
	text := m.render()
	noMarkup(t, "answer screen", text)
	gray(t, "answer screen", text)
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
