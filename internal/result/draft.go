package result

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yagihash/mudi/internal/textsafe"
)

//go:embed draft-schema.json
var draftSchema string

// DraftSchema returns the JSON Schema of a session that writes an issue.
func DraftSchema() string { return draftSchema }

type rawDraft struct {
	Status      string   `json:"status"`
	Question    *string  `json:"question"`
	Title       *string  `json:"title"`
	Body        *string  `json:"body"`
	Assumptions []string `json:"assumptions"`
}

// ParseDraft validates the structured_output of a session that writes an issue:
// a Question (never a plan) or a Draft. A value that belongs to the other
// status is an error unless it is empty.
func ParseDraft(structuredOutput []byte) (Result, error) {
	var r rawDraft
	dec := json.NewDecoder(bytes.NewReader(structuredOutput))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("result: invalid structured output: %w", err)
	}
	if dec.More() {
		return nil, errors.New("result: invalid structured output: trailing data")
	}
	question := textsafe.Multiline(deref(r.Question))
	title := strings.TrimSpace(textsafe.DropHidden(textsafe.Line(deref(r.Title))))
	body := textsafe.DropHidden(textsafe.Multiline(deref(r.Body)))
	assumptions := cleanAll(r.Assumptions)
	hasQuestion, hasBody := strings.TrimSpace(question) != "", strings.TrimSpace(body) != ""
	switch r.Status {
	case "question":
		if title != "" || hasBody || len(assumptions) > 0 {
			return nil, errors.New("result: status question does not take a title, body or assumptions")
		}
		if !hasQuestion {
			return nil, errors.New("result: question is empty")
		}
		return Question{Text: question}, nil
	case "draft":
		if hasQuestion {
			return nil, errors.New("result: status draft does not take a question")
		}
		if title == "" || !hasBody {
			return nil, errors.New("result: status draft requires a title and a body")
		}
		return Draft{Title: title, Body: body, Assumptions: assumptions}, nil
	case "":
		return nil, errors.New("result: missing status")
	default:
		return nil, fmt.Errorf("result: unknown status %q", r.Status)
	}
}

// ParseDraftStreamLine is ParseStreamLine for a session that writes an issue.
func ParseDraftStreamLine(line []byte) (Result, error) {
	out, err := structuredOutput(line)
	if err != nil {
		return nil, err
	}
	res, err := ParseDraft(out)
	if err != nil {
		return nil, err
	}
	if err := fits(res); err != nil {
		return nil, err
	}
	return res, nil
}
