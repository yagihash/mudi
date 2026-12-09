package result

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode"

	"github.com/yagihash/mudi/internal/textsafe"
)

func noUnsafe(t *testing.T, where, s string) {
	t.Helper()
	for _, r := range s {
		if r != '\n' && r != '\t' && textsafe.IsUnsafe(r) {
			t.Fatalf("%s keeps %U in %q", where, r, s)
		}
		if r == '\n' || r == '\t' {
			continue
		}
		if unicode.IsControl(r) {
			t.Fatalf("%s keeps control %U", where, r)
		}
	}
}

var parseSeeds = []string{
	`{"status":"question","question":"q"}`,
	`{"status":"question","question":"q","outcome":"unclear"}`,
	`{"status":"question","question":"q","comment":""}`,
	`{"status":"sub_issues","sub_issues":[{"title":"t","body":"b"}],"labels":[]}`,
	`{"status":"done","outcome":"commented","question":"q"}`,
	`{"status":"done","outcome":"commented","sub_issues":[]}`,
	"{\"status\":\"done\",\"outcome\":\"commented\",\"comment\":\"a\\u001b\\u202eb\",\"labels\":[\"\\u2066x\"]}",
	"{\"status\":\"question\",\"question\":\"\\u0000\\u061c\"}",
	`{"status":"done","outcome":"commented"} {}`,
}

func FuzzParse(f *testing.F) {
	for _, s := range parseSeeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		res, err := Parse(in)
		if err != nil {
			return
		}
		// Every value that got through is clean, and holds only what its status takes.
		var m map[string]json.RawMessage
		if json.Unmarshal(in, &m) != nil {
			t.Fatalf("accepted non-object %q", in)
		}
		foreign := map[string][]string{
			"question":   {"sub_issues", "outcome", "labels", "comment", "pr_urls"},
			"sub_issues": {"question", "plan", "outcome", "labels", "comment", "pr_urls"},
			"done":       {"question", "plan", "sub_issues"},
		}
		switch v := res.(type) {
		case Question:
			noUnsafe(t, "question", v.Text)
			checkForeign(t, m, foreign["question"])
		case SubIssues:
			if len(v.Issues) == 0 {
				t.Fatal("empty sub_issues")
			}
			for _, s := range v.Issues {
				noUnsafe(t, "title", s.Title)
				noUnsafe(t, "body", s.Body)
			}
			checkForeign(t, m, foreign["sub_issues"])
		case Done:
			noUnsafe(t, "comment", v.Comment)
			for _, s := range append(append([]string{}, v.Labels...), v.PRURLs...) {
				noUnsafe(t, "list", s)
			}
			checkForeign(t, m, foreign["done"])
		default:
			t.Fatalf("unexpected %#v", res)
		}
	})
}

func checkForeign(t *testing.T, m map[string]json.RawMessage, keys []string) {
	t.Helper()
	for _, k := range keys {
		if v, ok := m[k]; ok && string(v) != "null" {
			t.Fatalf("accepted foreign key %s", k)
		}
	}
}

func FuzzParseStreamLine(f *testing.F) {
	for _, s := range []string{
		`{"type":"result","subtype":"success","structured_output":{"status":"question","question":"q"}}`,
		"{\"type\":\"result\",\"subtype\":\"error_during_execution\",\"is_error\":true,\"result\":\"boom\\u001b[2J\\u202e\",\"errors\":[\"e\\u0000\"]}",
		"{\"type\":\"result\",\"subtype\":\"x\\u001b\"}",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		res, err := ParseStreamLine(in)
		if err != nil {
			noUnsafe(t, "error", err.Error())
			return
		}
		if res == nil {
			t.Fatal("nil result without error")
		}
	})
}

func TestParseRejectsForeignValues(t *testing.T) {
	for name, in := range map[string]string{
		"question with outcome":    `{"status":"question","question":"q","outcome":"unclear"}`,
		"question with labels":     `{"status":"question","question":"q","labels":[]}`,
		"question with comment":    `{"status":"question","question":"q","comment":""}`,
		"question with sub_issues": `{"status":"question","question":"q","sub_issues":[{"title":"t","body":"b"}]}`,
		"sub_issues with question": `{"status":"sub_issues","sub_issues":[{"title":"t","body":"b"}],"question":"q"}`,
		"sub_issues with pr_urls":  `{"status":"sub_issues","sub_issues":[{"title":"t","body":"b"}],"pr_urls":[]}`,
		"done with question":       `{"status":"done","outcome":"unclear","question":"q"}`,
		"done with plan":           `{"status":"done","outcome":"unclear","plan":true}`,
		"sub_issues with plan":     `{"status":"sub_issues","sub_issues":[{"title":"t","body":"b"}],"plan":true}`,
		"done with sub_issues":     `{"status":"done","outcome":"unclear","sub_issues":[]}`,
		"unknown field":            `{"status":"question","question":"q","extra":1}`,
		"trailing data":            `{"status":"question","question":"q"} {}`,
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := Parse([]byte(in)); err == nil {
				t.Fatalf("want error, got %#v", got)
			}
		})
	}
}

func TestParseStreamLineFailureText(t *testing.T) {
	line := "{\"type\":\"result\",\"subtype\":\"error_during_execution\",\"is_error\":true,\"result\":\"out of budget\\u001b[2J\\u202e\",\"errors\":[\"tool\\u0000 failed\"]}"
	_, err := ParseStreamLine([]byte(line))
	if err == nil {
		t.Fatal("want error")
	}
	for _, want := range []string{"out of budget[2J", "tool failed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	noUnsafe(t, "error", err.Error())
}

// The API behind `claude -p --json-schema` rejects a schema with oneOf, allOf
// or anyOf at the top level ("input_schema does not support oneOf, allOf, or
// anyOf at the top level", HTTP 400), which fails every session at start. The
// per-status requirements are therefore in the descriptions, and Parse
// enforces them.
func TestSchemaHasNoTopLevelCombinators(t *testing.T) {
	var s map[string]json.RawMessage
	if err := json.Unmarshal([]byte(Schema()), &s); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"oneOf", "allOf", "anyOf"} {
		if _, ok := s[k]; ok {
			t.Errorf("schema has %s at the top level, which the API rejects", k)
		}
	}
}
