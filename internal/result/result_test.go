package result

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want Result
	}{
		{"question", `{"status":"question","question":"Which repo?"}`, Question{Text: "Which repo?"}},
		{"plan question", `{"status":"question","question":"Plan: ...","plan":true}`, Question{Text: "Plan: ...", Plan: true}},
		{"plan false", `{"status":"question","question":"q","plan":false}`, Question{Text: "q"}},
		{"plan false on done", `{"status":"done","outcome":"unclear","plan":false}`, Done{Outcome: Unclear, Labels: []string{}, PRURLs: []string{}}},
		{"plan false on sub_issues", `{"status":"sub_issues","sub_issues":[{"title":"A","body":"a"}],"plan":false}`, SubIssues{Issues: []SubIssue{{"A", "a"}}}},
		{"question strips control chars", "{\"status\":\"question\",\"question\":\"a\\u001b[31mb\\nc\\td\\u0000\"}", Question{Text: "a[31mb\nc\td"}},
		{"sub_issues", `{"status":"sub_issues","sub_issues":[{"title":"A","body":"a"},{"title":"B","body":""}]}`,
			SubIssues{Issues: []SubIssue{{"A", "a"}, {"B", ""}}}},
		{"done", `{"status":"done","outcome":"prs_opened","labels":["x","y"],"comment":"hi","pr_urls":["https://github.com/o/r/pull/1"]}`,
			Done{Outcome: PRsOpened, Labels: []string{"x", "y"}, Comment: "hi", PRURLs: []string{"https://github.com/o/r/pull/1"}}},
		{"done waiting", `{"status":"done","outcome":"prs_opened","pr_urls":[],"waiting_for":"  #12 \u001b[31mmerge\n "}`,
			Done{Outcome: PRsOpened, Labels: []string{}, PRURLs: []string{}, WaitingFor: "#12 [31mmerge"}},
		{"done waiting empty", `{"status":"done","outcome":"commented","waiting_for":""}`,
			Done{Outcome: Commented, Labels: []string{}, PRURLs: []string{}}},
		{"empty waiting_for on question", `{"status":"question","question":"q","waiting_for":" "}`, Question{Text: "q"}},
		{"done minimal", `{"status":"done","outcome":"unclear"}`,
			Done{Outcome: Unclear, Labels: []string{}, PRURLs: []string{}}},
		{"done strips control chars", "{\"status\":\"done\",\"outcome\":\"commented\",\"comment\":\"a\\u0007b\\n\",\"labels\":[\"l\\u0000\"]}",
			Done{Outcome: Commented, Labels: []string{"l"}, Comment: "ab\n", PRURLs: []string{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse([]byte(tt.in))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	for name, in := range map[string]string{
		"not json":                  `nope`,
		"missing status":            `{}`,
		"unknown status":            `{"status":"maybe"}`,
		"question missing":          `{"status":"question"}`,
		"question blank":            `{"status":"question","question":"  \u0000 "}`,
		"sub_issues absent":         `{"status":"sub_issues"}`,
		"sub_issues empty":          `{"status":"sub_issues","sub_issues":[]}`,
		"sub_issue no body":         `{"status":"sub_issues","sub_issues":[{"title":"A"}]}`,
		"sub_issue blank title":     `{"status":"sub_issues","sub_issues":[{"title":" ","body":"b"}]}`,
		"plan on done":              `{"status":"done","outcome":"unclear","plan":true}`,
		"plan on sub_issues":        `{"status":"sub_issues","sub_issues":[{"title":"A","body":"a"}],"plan":true}`,
		"plan not a bool":           `{"status":"question","question":"q","plan":"yes"}`,
		"done no outcome":           `{"status":"done"}`,
		"waiting_for on question":   `{"status":"question","question":"q","waiting_for":"x"}`,
		"waiting_for on sub_issues": `{"status":"sub_issues","sub_issues":[{"title":"A","body":"a"}],"waiting_for":"x"}`,
		"waiting_for not a string":  `{"status":"done","outcome":"unclear","waiting_for":1}`,
		"done bad outcome":          `{"status":"done","outcome":"finished"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := Parse([]byte(in)); err == nil {
				t.Fatalf("want error, got %#v", got)
			}
		})
	}
}

func TestParseStreamLine(t *testing.T) {
	got, err := ParseStreamLine([]byte(`{"type":"result","subtype":"success","is_error":false,"session_id":"s","structured_output":{"status":"question","question":"q"}}`))
	if err != nil || !reflect.DeepEqual(got, Question{Text: "q"}) {
		t.Fatalf("got %#v, %v", got, err)
	}
	for name, in := range map[string]string{
		"not result":    `{"type":"assistant"}`,
		"is_error":      `{"type":"result","subtype":"success","is_error":true,"structured_output":{"status":"question","question":"q"}}`,
		"error subtype": `{"type":"result","subtype":"error_max_turns","is_error":false}`,
		"no output":     `{"type":"result","subtype":"success","is_error":false}`,
		"null output":   `{"type":"result","subtype":"success","is_error":false,"structured_output":null}`,
		"bad output":    `{"type":"result","subtype":"success","is_error":false,"structured_output":{"status":"x"}}`,
		"not json":      `{`,
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := ParseStreamLine([]byte(in)); err == nil {
				t.Fatalf("want error, got %#v", got)
			}
		})
	}
}

func TestSchema(t *testing.T) {
	var s struct {
		Type       string                    `json:"type"`
		Required   []string                  `json:"required"`
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal([]byte(Schema()), &s); err != nil {
		t.Fatal(err)
	}
	if s.Type != "object" || !reflect.DeepEqual(s.Required, []string{"status"}) {
		t.Fatalf("unexpected top level: %+v", s)
	}
	enum := func(p string) []any { return s.Properties[p]["enum"].([]any) }
	if got := enum("status"); !reflect.DeepEqual(got, []any{"question", "sub_issues", "done"}) {
		t.Fatalf("status enum: %v", got)
	}
	if got := enum("outcome"); !reflect.DeepEqual(got, []any{"prs_opened", "commented", "needs_human", "unclear"}) {
		t.Fatalf("outcome enum: %v", got)
	}
	// Every property the parser reads exists in the schema.
	for _, p := range []string{"status", "question", "plan", "sub_issues", "outcome", "labels", "comment", "pr_urls"} {
		if _, ok := s.Properties[p]; !ok {
			t.Errorf("schema lacks %s", p)
		}
	}
}

// Every example the schema describes must be accepted by Parse.
func TestSchemaEnumsParse(t *testing.T) {
	for _, o := range []string{"prs_opened", "commented", "needs_human", "unclear"} {
		if _, err := Parse([]byte(`{"status":"done","outcome":"` + o + `"}`)); err != nil {
			t.Errorf("outcome %s: %v", o, err)
		}
	}
}
