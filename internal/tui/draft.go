package tui

import (
	"context"
	"fmt"
	"image/color"
	"reflect"
	"slices"
	"strings"
	"sync"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
)

// Drafts is the draft of a new issue: at most one, which Claude writes from
// what the user wants done. launch.Drafts is the real one. Each operation but
// Load may take a while and is run in the background.
type Drafts interface {
	// Load reads the draft; it is cheap.
	Load() state.Draft
	// Begin starts a draft from the user's words.
	Begin(text string) error
	// Answer answers Claude's question, Revise asks for changes to the draft.
	Answer(text string) error
	Revise(text string) error
	// Retry runs a failed run again.
	Retry() error
	// Restore goes back from a failed run to the question or draft before it.
	Restore() error
	// Discard stops Claude when it works and removes the draft.
	Discard() error
	// Create creates the issue and removes the draft. title and body are what
	// the user was shown.
	Create(ctx context.Context, title, body string) (number int, err error)
}

// draftView is the full-screen screen of the draft. What it shows and which
// keys it takes follow draft.Kind: an input for the request or for the answer
// to a question, or a text to read. A read that finds the draft changed
// replaces it (withDraft).
type draftView struct {
	draft  state.Draft
	scroll int
	// input is always open for DraftNone and DraftQuestion, and for DraftReady
	// while the user types the changes to ask for.
	input *input
	// confirm says the question whether to discard the draft is open.
	confirm bool
	// err is why the last operation failed, when no input is there to show it.
	err string
}

func (v *draftView) withPaste(text string) screen {
	if v.input == nil || v.confirm {
		return v
	}
	next := *v
	next.input = v.input.pasted(text)
	return &next
}

// draftScreen is the draft screen, nil when it is not open.
func (m Model) draftScreen() *draftView {
	v, _ := m.screen.(*draftView)
	return v
}

// types says the screen is one for typing, with the input above the text.
func (v *draftView) types() bool {
	return !v.confirm && (v.draft.Kind == state.DraftNone || v.draft.Kind == state.DraftQuestion)
}

// revision is the input on the message line, nil when it is not shown.
func (v *draftView) revision() *input {
	if v.types() || v.confirm {
		return nil
	}
	return v.input
}

// failed is the screen after an operation asked for on it failed with err.
func (v *draftView) failed(err string) *draftView {
	next := *v
	if v.input != nil {
		in := *v.input
		in.err = err
		next.input = &in
	} else {
		next.err = err
	}
	return &next
}

func newDraftView(d state.Draft) *draftView {
	v := &draftView{draft: d}
	if v.types() {
		v.input = &input{text: []rune(d.Sent)}
	}
	return v
}

// openDraft opens the screen of the draft as it is now.
func (m Model) openDraft() Model {
	if m.busy || m.opts.Drafts == nil {
		return m
	}
	m.draft = m.opts.Drafts.Load()
	m.screen = newDraftView(m.draft)
	return m
}

// withDraft takes the draft a read found. While an operation runs it is left
// alone: the read may be from the middle of it, and one follows it. An open
// screen stays as it is unless the draft changed.
func (m Model) withDraft(d state.Draft) Model {
	if m.busy || m.opts.Drafts == nil {
		return m
	}
	m.draft = d
	if v := m.draftScreen(); v != nil && !reflect.DeepEqual(v.draft, d) {
		m.screen = newDraftView(d)
	}
	return m
}

// hiddenLines is the lines of a Markdown text that hold something its view
// leaves out: an HTML comment, the target of a link, an attribute. The issue
// is created from the text, not from the view, and another Claude acts on it,
// so the user must see what is in it. It compares how often each word is in
// the text and in the view, so it does not depend on what the view leaves out;
// a line that is shown whole may be listed too when it shares such a word. The
// words are compared with a wide view, where none is broken; what a view of w
// columns cuts off is known from its layout. A line with characters that no
// screen shows is listed too, and they are written out (textsafe.Reveal).
func hiddenLines(body string, w int) []string {
	body = strings.TrimSpace(textsafe.Multiline(body))
	k := hiddenKey{body, w}
	hiddenCache.Lock()
	defer hiddenCache.Unlock()
	out, ok := hiddenCache.m[k]
	if !ok {
		out = findHidden(body, w)
		if len(hiddenCache.m) >= hiddenCacheSize {
			clear(hiddenCache.m)
		}
		hiddenCache.m[k] = out
	}
	return out
}

type hiddenKey struct {
	body string
	w    int
}

const hiddenCacheSize = 64

// The draft screen asks for the hidden lines of its body, and of each
// assumption, on every View.
var hiddenCache = struct {
	sync.Mutex
	m map[hiddenKey][]string
}{m: map[hiddenKey][]string{}}

func findHidden(body string, w int) []string {
	seen := map[string]int{}
	for _, l := range renderMarkdown(body, 1000, numbersInk) {
		for _, w := range words(ansi.Strip(l)) {
			seen[w]++
		}
	}
	lines := strings.Split(body, "\n")
	for _, l := range lines {
		for _, w := range words(l) {
			seen[w]--
		}
	}
	cut := map[string]bool{}
	for _, c := range markdown(body, w, numbersInk).cut {
		cut[strings.TrimSpace(c)] = true
	}
	var out []string
	for _, l := range lines {
		shown := textsafe.Reveal(l)
		t := strings.TrimSpace(l)
		// What was cut is the line without the mark of the block it is in.
		isCut := cut[t] || cut[strings.TrimSpace(strings.TrimLeft(t, "`~"))]
		if isCut {
			delete(cut, t)
			delete(cut, strings.TrimSpace(strings.TrimLeft(t, "`~")))
		}
		if isCut || shown != l || slices.ContainsFunc(words(l), func(w string) bool { return seen[w] < 0 }) {
			out = append(out, shown)
		}
	}
	// A piece that is not a line of the text as it is (a table in HTML).
	for _, c := range markdown(body, w, numbersInk).cut {
		if t := strings.TrimSpace(c); cut[t] {
			delete(cut, t)
			out = append(out, textsafe.Reveal(t))
		}
	}
	return out
}

// words is the runs of ASCII letters and digits in s, and each other letter,
// digit or symbol outside ASCII on its own (such text is wrapped anywhere). The
// start of an HTML comment is one too: a comment may have no letters.
func words(s string) []string {
	var out []string
	for range strings.Count(s, "<!--") {
		out = append(out, "<!--")
	}
	from := -1
	for i, r := range s + " " {
		if r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			if from < 0 {
				from = i
			}
			continue
		}
		if from >= 0 {
			out = append(out, s[from:i])
			from = -1
		}
		if r >= 0x80 && !unicode.IsSpace(r) {
			out = append(out, string(r))
		}
	}
	return out
}

// draftStatus is the state of the draft on the top line; empty without one.
func (m Model) draftStatus() string {
	attention := lipgloss.NewStyle().Bold(true).Foreground(colorYellow)
	switch m.draft.Kind {
	case state.DraftWriting:
		return paint(toneBusy, "draft: writing")
	case state.DraftQuestion:
		return attention.Render("draft: question")
	case state.DraftReady:
		return attention.Render("draft: ready")
	case state.DraftFailed:
		return attention.Render("draft: failed")
	}
	return ""
}

// draftKey is the text of n on the key line, the same width with and without
// a draft.
func (m Model) draftKey() string {
	if m.draft.Kind == state.DraftNone {
		return key("n") + " new issue"
	}
	return key("n") + " draft    "
}

// draftIntro is what the screen says under the input of a new request.
const draftIntro = "Claude reads the repositories it needs on GitHub, then asks you a question or shows you a draft. It keeps working when you go back to the list.\n\nNo issue is created until you press `a` on the draft."

func (m Model) renderDraft() (string, *caretPos) {
	if v := m.draftScreen(); v.types() {
		return m.renderTyping(m.draftTyping())
	}
	return m.renderReading(m.draftReading())
}

func (m Model) draftTop(label string, c color.Color) string {
	return m.labelLine("New issue", label, c)
}

// draftTyping is the screen while the user types the request or an answer.
func (m Model) draftTyping() typing {
	v := m.draftScreen()
	t := typing{in: v.input, body: m.draftBody(), scroll: v.scroll}
	if v.draft.Kind == state.DraftQuestion {
		t.top, t.guide, t.rule = m.draftTop("Answer", colorYellow), "Type your answer.", "Claude asks"
		t.keys = m.typingKeys("send", key("ctrl+x")+" discard")
		return t
	}
	t.top, t.guide, t.rule = m.draftTop("Request", colorBlue), "What do you want done? One rough line is enough.", "How it works"
	t.keys = m.typingKeys("send")
	return t
}

// draftReading is the screen while there is something to read or decide.
func (m Model) draftReading() reading {
	v := m.draftScreen()
	r := reading{in: v.revision(), msg: m.messageText(), body: m.draftBody(), scroll: v.scroll}
	discard, scroll, back := key("x")+" discard", key("pgup/pgdn")+" scroll", key("esc")+" back"
	var keys []string
	switch v.draft.Kind {
	case state.DraftWriting:
		r.top, r.about = m.draftTop("Writing", colorBlue), "Claude is working on the draft. It goes on when you go back to the list."
		keys = []string{discard, scroll, back}
	case state.DraftFailed:
		r.top, r.about = m.draftTop("Failed", colorYellow), "Claude did not finish. A retry sends the same words again."
		keys = []string{key("enter") + " retry", discard, scroll, back}
		if v.draft.Title != "" || v.draft.Question != "" {
			r.about = "Claude did not finish. A retry sends the same words again; b goes back to what they were about."
			keys = []string{key("enter") + " retry", key("b") + " go back", discard, scroll, back}
		}
	case state.DraftQuestion:
		r.top, r.about = m.draftTop("Answer", colorYellow), "Claude asks:"
	case state.DraftReady:
		r.top, r.about = m.draftTop("Draft", colorYellow), "This issue is not created yet."
		keys = []string{
			key("a") + " " + lipgloss.NewStyle().Foreground(colorGreen).Render("create"),
			discard, key("enter") + " request changes", scroll, back,
		}
	}
	switch {
	case v.confirm:
		r.msg = paint(toneAttention, "Discard this draft? (y/n)")
		keys = []string{key("y") + " discard", key("any other key") + " cancel"}
	case r.in != nil:
		keys = []string{key("enter") + " send", key("esc") + " cancel"}
	}
	r.keys = lipgloss.NewStyle().MaxWidth(m.rowWidth()).Render(strings.Join(keys, "  "))
	return r
}

// draftBody is the text of the screen, laid out for its width.
func (m Model) draftBody() []string {
	v, w := m.draftScreen(), m.rowWidth()
	d := v.draft
	var out []string
	part := func(name string, lines []string) {
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(append(out, composeRule(w, name)), lines...)
	}
	attention := func(text string) []string { return attentionLines(text, w) }
	if v.err != "" {
		out = append(out, attention(v.err)...)
	}
	switch d.Kind {
	case state.DraftNone:
		return renderMarkdown(draftIntro, w, numbersInk)
	case state.DraftQuestion:
		return append(out, questionView(d.Question, w)...)
	case state.DraftFailed:
		part("Why it failed", attention(d.Reason))
	}
	if d.Kind != state.DraftReady {
		if d.Sent != "" {
			part("You sent", plainText(d.Sent, w))
		}
		if d.Question != "" {
			part("Claude asked", questionView(d.Question, w))
		}
	}
	if d.Title != "" {
		if d.Kind != state.DraftReady {
			part("The draft before", nil)
		} else if len(out) > 0 {
			out = append(out, "")
		}
		for _, l := range wrap(textsafe.Line(d.Title), w) {
			out = append(out, lipgloss.NewStyle().Bold(true).Render(l))
		}
		assumed := []string{paint(toneMuted, "None.")}
		if len(d.Assumptions) > 0 {
			assumed = nil
			for _, a := range d.Assumptions {
				if len(hiddenLines("- "+a, w)) > 0 {
					assumed = append(assumed, plainText("- "+textsafe.Reveal(a), w)...)
					continue
				}
				assumed = append(assumed, renderMarkdown("- "+textsafe.Line(a), w, numbersInk)...)
			}
		}
		part("Claude assumed", assumed)
		if hidden := hiddenLines(d.Body, w); len(hidden) > 0 {
			part(hiddenHeading, attention(strings.Join(hidden, "\n")))
		}
		part("Body", bodyView(d.Body, w, 1<<20))
	}
	if d.Request != "" && d.Kind != state.DraftReady {
		part("Your request", plainText(d.Request, w))
	}
	return out
}

// attentionLines is text as it is, not as Markdown, wrapped to w and in the
// colour of what the user must look at.
func attentionLines(text string, w int) (lines []string) {
	for _, p := range strings.Split(strings.TrimSpace(textsafe.Multiline(text)), "\n") {
		for _, l := range wrap(p, w) {
			lines = append(lines, paint(toneAttention, l))
		}
	}
	return lines
}

// plainText is the user's own words as they were typed, wrapped to w.
func plainText(s string, w int) []string {
	var out []string
	for _, l := range strings.Split(textsafe.Multiline(s), "\n") {
		out = append(out, hardWrap(strings.ReplaceAll(l, "\t", "    "), w)...)
	}
	return out
}

// updateDraft handles a key on the draft screen.
func (m Model) updateDraft(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	v := m.draftScreen()
	next := *v
	k := msg.String()
	switch {
	case k == "ctrl+c":
		return m, tea.Quit
	case v.confirm:
		if k == "y" {
			return m.draftOperation("discarding…", "Discarded the draft.", "Could not discard the draft: ", Drafts.Discard)
		}
		next.confirm = false
		m.screen = &next
		return m, nil
	case v.types():
		if to, ok := m.typingScroll(m.draftTyping(), k); ok {
			next.scroll = to
			m.screen = &next
			return m, nil
		}
		if k == "ctrl+x" && v.draft.Kind == state.DraftQuestion {
			next.confirm = true
			m.screen = &next
			return m, nil
		}
		return m.updateDraftInput(msg)
	case v.input != nil:
		return m.updateDraftInput(msg)
	}
	if to, ok := m.readingScroll(m.draftReading(), k); ok {
		next.scroll = to
		m.screen = &next
		return m, nil
	}
	switch k {
	case "esc":
		m.screen = nil
	case "x":
		next.confirm = true
		m.screen = &next
	case "a":
		if v.draft.Kind == state.DraftReady {
			return m.createDraft()
		}
	case "b":
		if d := v.draft; d.Kind == state.DraftFailed && (d.Title != "" || d.Question != "") {
			return m.runDraft("going back…", func(d Drafts) actedMsg {
				return actedMsg{text: "Went back to before the failed run.", err: d.Restore(), failed: "Could not go back: ", openDraft: true}
			})
		}
	case "enter":
		switch v.draft.Kind {
		case state.DraftReady:
			next.input, next.err = &input{label: "Request changes to the draft: ", text: []rune(v.draft.Sent)}, ""
			m.screen = &next
		case state.DraftFailed:
			return m.draftOperation("retrying…", "Claude is working on the draft again.", "Could not retry the draft: ", Drafts.Retry)
		}
	}
	return m, nil
}

// updateDraftInput handles a key that goes to the open input: enter sends the
// text as what the draft waits for, and esc closes the input, which for a
// screen that is only for typing is the screen.
func (m Model) updateDraftInput(msg tea.KeyPressMsg) (Model, tea.Cmd) {
	v := m.draftScreen()
	next := *v
	in, k := v.input.press(msg)
	switch k {
	case keyQuit:
		return m, tea.Quit
	case keyCancel:
		if v.types() {
			m.screen = nil
			return m, nil
		}
		next.input = nil
	case keySubmit:
		text := strings.TrimSpace(string(in.text))
		if text == "" {
			return m, nil
		}
		done, failed, op := "Claude is working on the draft.", "Could not start the draft: ", Drafts.Begin
		switch v.draft.Kind {
		case state.DraftQuestion:
			done, failed, op = "Sent the answer.", "Could not send the answer: ", Drafts.Answer
		case state.DraftReady:
			done, failed, op = "Asked for changes to the draft.", "Could not ask for the changes: ", Drafts.Revise
		}
		return m.draftOperation("sending…", done, failed, func(d Drafts) error { return op(d, text) })
	default:
		next.input = in
	}
	m.screen = &next
	return m, nil
}

// draftOperation runs op and goes back to the list, where done is shown. When
// it fails, the screen is opened again with the reason and what was typed.
func (m Model) draftOperation(working, done, failed string, op func(Drafts) error) (Model, tea.Cmd) {
	return m.runDraft(working, func(d Drafts) actedMsg {
		return actedMsg{text: done, err: op(d), failed: failed}
	})
}

// createDraft creates the issue of the draft on the screen.
func (m Model) createDraft() (Model, tea.Cmd) {
	shown := m.draftScreen().draft
	return m.runDraft("creating the issue…", func(d Drafts) actedMsg {
		n, err := d.Create(context.Background(), shown.Title, shown.Body)
		return actedMsg{text: fmt.Sprintf("Created issue #%d.", n), err: err, failed: "Could not create the issue: ", refresh: err == nil}
	})
}

func (m Model) runDraft(working string, op func(Drafts) actedMsg) (Model, tea.Cmd) {
	view := *m.draftScreen()
	view.confirm, view.err = false, ""
	drafts := m.opts.Drafts
	next, cmd := m.run(working, func() actedMsg {
		msg := op(drafts)
		msg.reopenDraft = &view
		return msg
	})
	if cmd != nil {
		next.screen = nil
	}
	return next, cmd
}
