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

	"github.com/yagihash/mudi/internal/textsafe"
)

//go:embed schema.json
var schema string

// Schema returns the JSON Schema to pass to `claude --json-schema`.
func Schema() string { return schema }

// Result is the sealed sum of the possible final answers.
type Result interface{ isResult() }

// Question asks the user something. When Plan is set it is the plan of a fix
// that spans several repositories (the investigation and what to change),
// which mudi shows on its plan screen for the user to approve, have changed
// or reject; any other question is answered with text. Neither is written to
// GitHub. Plan is the one place that tells the two apart.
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

// Draft is an issue Claude wrote from the user's request, for the user to read
// before mudi creates it. Assumptions is what Claude decided without the user
// having said so.
type Draft struct {
	Title       string
	Body        string
	Assumptions []string
}

// Done reports that the session finished. WaitingFor is what the session
// waits for before the work can go on (another piece of work, an outside
// event, a date); empty when it waits for nothing.
type Done struct {
	Outcome    Outcome
	Labels     []string
	Comment    string
	PRURLs     []string
	WaitingFor string
}

func (Question) isResult()  {}
func (SubIssues) isResult() {}
func (Done) isResult()      {}
func (Draft) isResult()     {}

type rawSubIssue struct {
	Title *string `json:"title"`
	Body  *string `json:"body"`
}

type raw struct {
	Status     string        `json:"status"`
	Question   *string       `json:"question"`
	Plan       *bool         `json:"plan"`
	SubIssues  []rawSubIssue `json:"sub_issues"`
	Outcome    *string       `json:"outcome"`
	Labels     []string      `json:"labels"`
	Comment    *string       `json:"comment"`
	PRURLs     []string      `json:"pr_urls"`
	WaitingFor *string       `json:"waiting_for"`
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
		q := textsafe.Multiline(*r.Question)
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
			t := strings.TrimSpace(textsafe.DropHidden(textsafe.Multiline(*s.Title)))
			if t == "" {
				return nil, fmt.Errorf("result: sub_issues[%d] has an empty title", i)
			}
			out = append(out, SubIssue{Title: t, Body: textsafe.DropHidden(textsafe.Multiline(*s.Body))})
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
			Outcome:    o,
			Labels:     cleanAll(r.Labels),
			Comment:    textsafe.DropHidden(textsafe.Multiline(deref(r.Comment))),
			PRURLs:     cleanAll(r.PRURLs),
			WaitingFor: strings.TrimSpace(textsafe.Multiline(deref(r.WaitingFor))),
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
		"done":       {"outcome", "labels", "comment", "pr_urls", "waiting_for"},
	}
	owned, known := own[r.Status]
	if !known {
		return nil
	}
	present := map[string]bool{
		"question":    r.Question != nil,
		"plan":        r.Plan != nil,
		"sub_issues":  r.SubIssues != nil,
		"outcome":     r.Outcome != nil,
		"labels":      r.Labels != nil,
		"comment":     r.Comment != nil,
		"pr_urls":     r.PRURLs != nil,
		"waiting_for": r.WaitingFor != nil && strings.TrimSpace(*r.WaitingFor) != "",
	}
	for field, has := range present {
		// "plan": false only says this is not a plan; it is harmless anywhere.
		// So is an empty "waiting_for", which present does not count.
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
// `--output-format stream-json` of a session that handles an issue.
//
// It also refuses a result with a text longer than GitHub takes (fits). It is
// refused here, where Claude's answer is read, so that the run fails and the
// session can be resumed. A result that is recorded is written again as it is
// on every retry, without running claude, and GitHub would refuse this one
// every time. Parse does not check the sizes: it also reads the records saved
// before, which must go on loading.
func ParseStreamLine(line []byte) (Result, error) {
	out, err := structuredOutput(line)
	if err != nil {
		return nil, err
	}
	res, err := Parse(out)
	if err != nil {
		return nil, err
	}
	if err := fits(res); err != nil {
		return nil, err
	}
	return res, nil
}

// structuredOutput is the structured_output of a final result line, or why
// there is none.
func structuredOutput(line []byte) ([]byte, error) {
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
	return l.StructuredOutput, nil
}

// maxDetail bounds how much of claude's own failure text goes in an error.
const maxDetail = 500

// failureDetail joins claude's failure text, cleaned and cut to a bound.
func failureDetail(res string, errs []string) string {
	parts := make([]string, 0, 1+len(errs))
	for _, p := range append([]string{res}, errs...) {
		if p = strings.TrimSpace(textsafe.Multiline(p)); p != "" {
			parts = append(parts, p)
		}
	}
	d := strings.Join(parts, "; ")
	if r := []rune(d); len(r) > maxDetail {
		d = string(r[:maxDetail]) + "..."
	}
	return d
}

func quoteClean(s string) string { return strconv.Quote(textsafe.Multiline(s)) }

func cleanAll(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = strings.TrimSpace(textsafe.Multiline(s)); s != "" {
			out = append(out, s)
		}
	}
	return out
}
