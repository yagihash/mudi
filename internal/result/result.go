// Package result turns the final structured output of a `claude -p` session
// into typed values. Validation happens once, here; callers trust the types.
package result

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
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
	Comment   string        `json:"comment"`
	PRURLs    []string      `json:"pr_urls"`
}

// Parse validates a structured_output object and converts it to a Result.
func Parse(structuredOutput []byte) (Result, error) {
	var r raw
	if err := json.Unmarshal(structuredOutput, &r); err != nil {
		return nil, fmt.Errorf("result: invalid structured output: %w", err)
	}
	if r.Plan != nil && r.Status != "question" {
		return nil, fmt.Errorf("result: plan is only valid with status question, not %q", r.Status)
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
			Comment: clean(r.Comment),
			PRURLs:  cleanAll(r.PRURLs),
		}, nil
	case "":
		return nil, errors.New("result: missing status")
	default:
		return nil, fmt.Errorf("result: unknown status %q", r.Status)
	}
}

// ParseStreamLine parses the final `{"type":"result",...}` line of
// `--output-format stream-json`.
func ParseStreamLine(line []byte) (Result, error) {
	var l struct {
		Type             string          `json:"type"`
		Subtype          string          `json:"subtype"`
		IsError          bool            `json:"is_error"`
		StructuredOutput json.RawMessage `json:"structured_output"`
	}
	if err := json.Unmarshal(line, &l); err != nil {
		return nil, fmt.Errorf("result: invalid result line: %w", err)
	}
	if l.Type != "result" {
		return nil, fmt.Errorf("result: line type is %q, not result", l.Type)
	}
	if l.IsError || l.Subtype != "success" {
		return nil, fmt.Errorf("result: session did not succeed (subtype %q, is_error %t)", l.Subtype, l.IsError)
	}
	if len(l.StructuredOutput) == 0 || string(l.StructuredOutput) == "null" {
		return nil, errors.New("result: result line has no structured_output")
	}
	return Parse(l.StructuredOutput)
}

// clean drops control characters other than newline and tab.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if unicode.IsControl(r) {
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
