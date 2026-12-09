// Package result turns the final structured output of a `claude -p` session
// into typed values. Validation happens once, here; callers trust the types.
package result

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

//go:embed schema.json
var schema string

// Schema returns the JSON Schema to pass to `claude --json-schema`.
func Schema() string { return schema }

// Result is the sealed sum of the possible final answers.
type Result interface{ isResult() }

// Question asks the user something. When Plan is set it is the plan of a fix
// that spans several repositories (the investigation and what to change),
// which mudi also records on the management issue; any other question stays
// inside mudi. Plan is the one place that tells the two apart.
type Question struct {
	Text string
	Plan bool
}

// SubIssue is a proposed sub-issue.
type SubIssue struct{ Title, Body string }

// SubIssues proposes sub-issues to create. It always holds at least one.
type SubIssues struct{ Issues []SubIssue }

// Outcome is how a finished session ended.
type Outcome string

const (
	PRsOpened  Outcome = "prs_opened"
	Commented  Outcome = "commented"
	NeedsHuman Outcome = "needs_human"
	Unclear    Outcome = "unclear"
)

// Done reports that the session finished.
type Done struct {
	Outcome Outcome
	Labels  []string
	Comment string
	PRURLs  []string
}

func (Question) isResult()  {}
func (SubIssues) isResult() {}
func (Done) isResult()      {}

type rawSubIssue struct {
	Title *string `json:"title"`
	Body  *string `json:"body"`
}

type raw struct {
	Status    string        `json:"status"`
	Question  *string       `json:"question"`
	Plan      *bool         `json:"plan"`
	SubIssues []rawSubIssue `json:"sub_issues"`
	Outcome   *string       `json:"outcome"`
	Labels    []string      `json:"labels"`
	Comment   *string       `json:"comment"`
	PRURLs    []string      `json:"pr_urls"`
}

// Parse validates a structured_output object and converts it to a Result.
func Parse(structuredOutput []byte) (Result, error) {
	var r raw
	dec := json.NewDecoder(bytes.NewReader(structuredOutput))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("result: invalid structured output: %w", err)
	}
	if dec.More() {
		return nil, errors.New("result: invalid structured output: trailing data")
	}
	if err := r.rejectForeign(); err != nil {
		return nil, err
	}
	switch r.Status {
	case "question":
		if r.Question == nil {
			return nil, errors.New("result: status question requires question")
		}
		q := clean(*r.Question)
		if strings.TrimSpace(q) == "" {
			return nil, errors.New("result: question is empty")
		}
		return Question{Text: q, Plan: r.Plan != nil && *r.Plan}, nil
	case "sub_issues":
		if len(r.SubIssues) == 0 {
			return nil, errors.New("result: status sub_issues requires at least one sub-issue")
		}
		out := make([]SubIssue, 0, len(r.SubIssues))
		for i, s := range r.SubIssues {
			if s.Title == nil || s.Body == nil {
				return nil, fmt.Errorf("result: sub_issues[%d] requires title and body", i)
			}
			t := strings.TrimSpace(clean(*s.Title))
			if t == "" {
				return nil, fmt.Errorf("result: sub_issues[%d] has an empty title", i)
			}
			out = append(out, SubIssue{Title: t, Body: clean(*s.Body)})
		}
		return SubIssues{Issues: out}, nil
	case "done":
		if r.Outcome == nil {
			return nil, errors.New("result: status done requires outcome")
		}
		o := Outcome(*r.Outcome)
		switch o {
		case PRsOpened, Commented, NeedsHuman, Unclear:
		default:
			return nil, fmt.Errorf("result: unknown outcome %q", *r.Outcome)
		}
		return Done{
			Outcome: o,
			Labels:  cleanAll(r.Labels),
			Comment: clean(deref(r.Comment)),
			PRURLs:  cleanAll(r.PRURLs),
		}, nil
	case "":
		return nil, errors.New("result: missing status")
	default:
		return nil, fmt.Errorf("result: unknown status %q", r.Status)
	}
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// rejectForeign returns an error when a value that belongs to another status
// is present (for example an outcome beside status question). Such a value
// would be dropped silently otherwise, and the answer is not what the schema
// asks for. An unknown or missing status is left to Parse.
func (r raw) rejectForeign() error {
	own := map[string][]string{
		"question":   {"question", "plan"},
		"sub_issues": {"sub_issues"},
		"done":       {"outcome", "labels", "comment", "pr_urls"},
	}
	owned, known := own[r.Status]
	if !known {
		return nil
	}
	present := map[string]bool{
		"question":   r.Question != nil,
		"plan":       r.Plan != nil,
		"sub_issues": r.SubIssues != nil,
		"outcome":    r.Outcome != nil,
		"labels":     r.Labels != nil,
		"comment":    r.Comment != nil,
		"pr_urls":    r.PRURLs != nil,
	}
	for field, has := range present {
		// "plan": false only says this is not a plan; it is harmless anywhere.
		if field == "plan" && r.Plan != nil && !*r.Plan {
			continue
		}
		if has && !slices.Contains(owned, field) {
			return fmt.Errorf("result: status %s does not take %s", r.Status, field)
		}
	}
	return nil
}

// ParseStreamLine parses the final `{"type":"result",...}` line of
// `--output-format stream-json`.
func ParseStreamLine(line []byte) (Result, error) {
	var l struct {
		Type             string          `json:"type"`
		Subtype          string          `json:"subtype"`
		IsError          bool            `json:"is_error"`
		Result           string          `json:"result"`
		Errors           []string        `json:"errors"`
		StructuredOutput json.RawMessage `json:"structured_output"`
	}
	if err := json.Unmarshal(line, &l); err != nil {
		return nil, fmt.Errorf("result: invalid result line: %w", err)
	}
	if l.Type != "result" {
		return nil, fmt.Errorf("result: line type is %q, not result", l.Type)
	}
	if l.IsError || l.Subtype != "success" {
		msg := fmt.Sprintf("result: session did not succeed (subtype %s, is_error %t)", quoteClean(l.Subtype), l.IsError)
		if detail := failureDetail(l.Result, l.Errors); detail != "" {
			msg += ": " + detail
		}
		return nil, errors.New(msg)
	}
	if len(l.StructuredOutput) == 0 || string(l.StructuredOutput) == "null" {
		return nil, errors.New("result: result line has no structured_output")
	}
	return Parse(l.StructuredOutput)
}

// maxDetail bounds how much of claude's own failure text goes in an error.
const maxDetail = 500

// failureDetail joins claude's failure text, cleaned and cut to a bound.
func failureDetail(res string, errs []string) string {
	parts := make([]string, 0, 1+len(errs))
	for _, p := range append([]string{res}, errs...) {
		if p = strings.TrimSpace(clean(p)); p != "" {
			parts = append(parts, p)
		}
	}
	d := strings.Join(parts, "; ")
	if r := []rune(d); len(r) > maxDetail {
		d = string(r[:maxDetail]) + "..."
	}
	return d
}

func quoteClean(s string) string { return strconv.Quote(clean(s)) }

// Sanitize drops what must not reach a terminal, a log or a prompt from text
// that came from outside: control characters other than newline and tab, and
// the formatting characters that change the direction of text.
func Sanitize(s string) string { return clean(s) }

// IsUnsafeRune reports whether r is dropped by Sanitize, newline and tab
// included (callers that take a single-line value reject those too).
func IsUnsafeRune(r rune) bool { return unicode.IsControl(r) || isBidi(r) }

func isBidi(r rune) bool {
	switch {
	case r == 0x061C, r == 0x200E, r == 0x200F:
		return true
	case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

// clean drops control characters other than newline and tab, and bidi
// formatting characters.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if IsUnsafeRune(r) {
			return -1
		}
		return r
	}, s)
}

func cleanAll(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = strings.TrimSpace(clean(s)); s != "" {
			out = append(out, s)
		}
	}
	return out
}
