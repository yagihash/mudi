// Package sessionlog turns a session's recorded output into the lines of the
// Session log: one line is a time, a kind and one line of text. It knows
// nothing about the screen; whoever draws it calls Read again whenever it
// wants fresh lines.
package sessionlog

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/textsafe"
)

// Kind says what a log line is about. There are exactly the kinds below.
type Kind int

const (
	Read  Kind = iota + 1 // claude looked at files
	Think                 // claude's thinking
	Run                   // a command that is not gh
	Edit                  // claude changed a file
	GH                    // a gh command, or mudi writing to GitHub
	Ask                   // the session stopped with a question
	Wait                  // the session waits for a free slot
	End                   // the session failed
	Done                  // the session finished
	You                   // the user's answer
)

var kindNames = [...]string{Read: "read", Think: "think", Run: "run", Edit: "edit", GH: "gh", Ask: "ask", Wait: "wait", End: "end", Done: "done", You: "you"}

func (k Kind) String() string {
	if k >= Read && k <= You {
		return kindNames[k]
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// Entry is one line of the Session log. Text is one line, without control
// characters. At is the zero time when the time is not known.
type Entry struct {
	At   time.Time
	Kind Kind
	Text string
}

// LineTimes maps the byte offset at which a line starts in the output file to
// the time the line was received. It may be empty or partial; a line without a
// time gets the time of the line before it.
type LineTimes map[int64]time.Time

// maxText bounds one line's text, so a long command or thought does not make
// a line of megabytes.
const maxText = 400

// oneLine makes outside text safe and one line: control characters are
// dropped (textsafe.Line), newlines and tabs become spaces, runs of spaces
// collapse, and the result is cut to maxText characters.
func oneLine(s string) string {
	s = strings.Join(strings.Fields(textsafe.Line(s)), " ")
	if utf8.RuneCountInString(s) > maxText {
		s = string([]rune(s)[:maxText]) + "…"
	}
	return s
}

type content struct {
	Type     string          `json:"type"`
	Thinking string          `json:"thinking"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
}

type line struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// FromStream reads claude's stream-json output and returns its log lines in
// the order of the output. A line that is not JSON, or has a type or a tool
// this does not know, is skipped; nothing fails the whole.
//
// How a line becomes an entry:
//   - an assistant thinking block is think;
//   - a tool_use of Read, Glob or Grep is read; Edit, Write or NotebookEdit is
//     edit; Bash is gh when the command starts with gh and run otherwise. Other
//     tools (todo lists, sub-agents, web access) are skipped: the log is for
//     what happens in the repositories, and no kind fits them;
//   - the final result of a successful turn is ask for a question and done for
//     done. sub_issues is gh: mudi, not claude, creates the sub-issues on
//     GitHub and then resumes the session, and gh is the kind for writes to
//     GitHub. It is not done because the session goes on afterwards;
//   - assistant text is skipped. It repeats what the final result says, and
//     there is no kind for it, so showing it would only add noise;
//   - a failed result is not shown here: the failure ends the session record,
//     which Read turns into end.
func FromStream(r io.Reader, times LineTimes) []Entry {
	var out []Entry
	br := bufio.NewReader(r)
	var offset int64
	var last time.Time
	for {
		raw, err := br.ReadBytes('\n')
		start := offset
		offset += int64(len(raw))
		if at, ok := times[start]; ok {
			last = at
		}
		for _, e := range entriesOf(bytes.TrimSpace(raw)) {
			e.At = last
			out = append(out, e)
		}
		if err != nil {
			return out
		}
	}
}

func entriesOf(raw []byte) []Entry {
	if len(raw) == 0 {
		return nil
	}
	var l line
	if json.Unmarshal(raw, &l) != nil {
		return nil
	}
	switch l.Type {
	case "assistant":
		var blocks []content
		if json.Unmarshal(l.Message.Content, &blocks) != nil {
			return nil
		}
		var out []Entry
		for _, b := range blocks {
			if e, ok := blockEntry(b); ok {
				out = append(out, e)
			}
		}
		return out
	case "mudi_notice":
		// Written by the runner when it stopped a claude that did not exit.
		if t := oneLine(l.Text); t != "" {
			return []Entry{{Kind: Run, Text: t}}
		}
		return nil
	case "result":
		res, err := result.ParseStreamLine(raw)
		if err != nil {
			return nil
		}
		return []Entry{resultEntry(res)}
	}
	return nil
}

func blockEntry(b content) (Entry, bool) {
	switch b.Type {
	case "thinking":
		if t := oneLine(b.Thinking); t != "" {
			return Entry{Kind: Think, Text: t}, true
		}
	case "tool_use":
		var in struct {
			FilePath     string `json:"file_path"`
			NotebookPath string `json:"notebook_path"`
			Path         string `json:"path"`
			Pattern      string `json:"pattern"`
			Command      string `json:"command"`
		}
		if json.Unmarshal(b.Input, &in) != nil {
			return Entry{}, false
		}
		var kind Kind
		var text string
		switch b.Name {
		case "Read":
			kind, text = Read, in.FilePath
		case "Glob", "Grep":
			kind, text = Read, strings.TrimSpace(in.Pattern+" "+in.Path)
		case "Edit", "Write":
			kind, text = Edit, in.FilePath
		case "NotebookEdit":
			kind, text = Edit, in.NotebookPath
		case "Bash":
			kind, text = Run, in.Command
			if f := strings.Fields(in.Command); len(f) > 0 && f[0] == "gh" {
				kind = GH
			}
		default:
			return Entry{}, false
		}
		// A tool_use with no path or command has nothing to show.
		if text = oneLine(text); text == "" {
			return Entry{}, false
		}
		return Entry{Kind: kind, Text: text}, true
	}
	return Entry{}, false
}

func resultEntry(res result.Result) Entry {
	switch r := res.(type) {
	case result.Question:
		return Entry{Kind: Ask, Text: oneLine(r.Text)}
	case result.SubIssues:
		titles := make([]string, 0, len(r.Issues))
		for _, s := range r.Issues {
			titles = append(titles, s.Title)
		}
		return Entry{Kind: GH, Text: oneLine(fmt.Sprintf("Creating %d sub-issue(s): %s", len(r.Issues), strings.Join(titles, "; ")))}
	case result.Done:
		text := string(r.Outcome)
		if c := oneLine(r.Comment); c != "" {
			text += ": " + c
		}
		return Entry{Kind: Done, Text: oneLine(text)}
	default:
		// result.Result is sealed, and ParseStreamLine returns only the types
		// above. A new type must get its line here; a test that parses it
		// fails on this panic.
		panic(fmt.Sprintf("sessionlog: no log line for result type %T", res))
	}
}
