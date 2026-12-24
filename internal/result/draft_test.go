package result

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestParseDraft(t *testing.T) {
	cases := map[string]struct {
		in   string
		want Result // nil means an error
	}{
		"question":             {`{"status":"question","question":"A or B?"}`, Question{Text: "A or B?"}},
		"question, empty rest": {`{"status":"question","question":"q","title":"","body":"","assumptions":[]}`, Question{Text: "q"}},
		"draft":                {`{"status":"draft","title":"a\nb\u001b[31m","body":"x\u001b\ny","assumptions":["one"," "]}`, Draft{Title: "a b[31m", Body: "x\ny", Assumptions: []string{"one"}}},
		"no assumptions":       {`{"status":"draft","title":"t","body":"b"}`, Draft{Title: "t", Body: "b", Assumptions: []string{}}},
		"empty question":       {`{"status":"question","question":" "}`, nil},
		"no title":             {`{"status":"draft","body":"b"}`, nil},
		"no body":              {`{"status":"draft","title":"t","body":" "}`, nil},
		"mixed":                {`{"status":"question","question":"q","title":"t"}`, nil},
		"draft with question":  {`{"status":"draft","title":"t","body":"b","question":"q"}`, nil},
		"a session's status":   {`{"status":"done","outcome":"commented"}`, nil},
		"unknown field":        {`{"status":"question","question":"q","plan":true}`, nil},
	}
	for name, c := range cases {
		got, err := ParseDraft([]byte(c.in))
		if (err != nil) != (c.want == nil) || (c.want != nil && !reflect.DeepEqual(got, c.want)) {
			t.Errorf("%s: ParseDraft = %#v, %v; want %#v", name, got, err, c.want)
		}
	}
	if _, err := Parse([]byte(`{"status":"draft"}`)); err == nil {
		t.Error("a session that handles an issue may answer with a draft")
	}
}

// The issue's title and body have GitHub's limits, and mudi adds a mark to the
// body, so a draft that can not be created is refused when it is given.
func TestDraftLimits(t *testing.T) {
	line := func(title, body string) []byte {
		out, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "session_id": "s", "structured_output": map[string]any{
			"status": "draft", "title": title, "body": body, "assumptions": []string{}}})
		return out
	}
	for _, c := range []struct {
		title, body string
		ok          bool
	}{
		{strings.Repeat("あ", MaxSubIssueTitle), strings.Repeat("あ", MaxDraftBody), true},
		{strings.Repeat("a", MaxSubIssueTitle+1), "b", false},
		{"t", strings.Repeat("a", MaxDraftBody+1), false},
	} {
		if _, err := ParseDraftStreamLine(line(c.title, c.body)); (err == nil) != c.ok {
			t.Errorf("title of %d, body of %d: %v", len(c.title), len(c.body), err)
		}
	}
}
