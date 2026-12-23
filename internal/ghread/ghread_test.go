package ghread

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type fakeReader struct {
	paths []string
	text  string
	err   error
}

func (f *fakeReader) Read(_ context.Context, path string) (string, error) {
	f.paths = append(f.paths, path)
	return f.text, f.err
}

// talk sends the lines and returns the answers, decoded.
func talk(t *testing.T, gh Reader, lines ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")), &out, gh, "v1"); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("answer %q: %v", l, err)
		}
		got = append(got, m)
	}
	return got
}

func text(t *testing.T, m map[string]any) (string, bool) {
	t.Helper()
	res := m["result"].(map[string]any)
	return res["content"].([]any)[0].(map[string]any)["text"].(string), res["isError"].(bool)
}

func TestServeOffersOneReadOnlyTool(t *testing.T) {
	got := talk(t, &fakeReader{},
		`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"a","method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":2,"method":"resources/list"}`,
		`not json`)
	if len(got) != 4 {
		t.Fatalf("%d answers, want 4 (none for the notification): %v", len(got), got)
	}
	tools := got[1]["result"].(map[string]any)["tools"].([]any)
	if got[1]["id"] != "a" || len(tools) != 1 || tools[0].(map[string]any)["name"] != toolName {
		t.Errorf("tools/list = %v", got[1])
	}
	if got[2]["error"] == nil || got[3]["error"] == nil {
		t.Errorf("unknown method = %v, broken line = %v; want errors", got[2], got[3])
	}
}

func TestCallReadsThePathAndCutsLongAnswers(t *testing.T) {
	gh := &fakeReader{text: strings.Repeat("あ", maxChars) + "end"}
	got := talk(t, gh,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"github_get","arguments":{"path":"repos/o/r"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"github_get","arguments":{"path":"repos/o/r","offset":20000}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"github_get","arguments":{"path":"repos/o/r","offset":-1}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"other","arguments":{}}}`)
	if s, bad := text(t, got[0]); bad || !strings.Contains(s, "call again with offset 20000") {
		t.Errorf("first part: error %v, ends %q", bad, s[len(s)-80:])
	}
	if s, bad := text(t, got[1]); bad || s != "end" {
		t.Errorf("second part = %q, %v", s, bad)
	}
	if _, bad := text(t, got[2]); !bad {
		t.Error("a negative offset is not an error")
	}
	if got[3]["error"] == nil {
		t.Errorf("another tool = %v", got[3])
	}
	gh.err = errors.New("HTTP 404")
	got = talk(t, gh, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"github_get","arguments":{"path":"repos/o/x"}}}`)
	if s, bad := text(t, got[0]); !bad || s != "HTTP 404" {
		t.Errorf("failed read = %q, %v", s, bad)
	}
}
