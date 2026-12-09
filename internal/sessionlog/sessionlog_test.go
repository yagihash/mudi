package sessionlog

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/state"
)

func asst(blocks ...string) string {
	return `{"type":"assistant","message":{"content":[` + strings.Join(blocks, ",") + `]}}`
}

func tool(name, input string) string {
	return `{"type":"tool_use","name":"` + name + `","input":` + input + `}`
}

func res(so string) string {
	return `{"type":"result","subtype":"success","is_error":false,"session_id":"s","structured_output":` + so + `}`
}

func TestFromStream(t *testing.T) {
	lines := []string{
		`{"type":"system","subtype":"init","session_id":"s"}`,
		asst(`{"type":"thinking","thinking":"let me\nlook\tat it\u0007"}`),
		asst(tool("Read", `{"file_path":"/a/b.go"}`), tool("Grep", `{"pattern":"foo","path":"/a"}`), tool("Glob", `{"pattern":"**/*.go"}`)),
		asst(tool("Edit", `{"file_path":"/a/b.go"}`), tool("Write", `{"file_path":"/a/c.go"}`), tool("NotebookEdit", `{"notebook_path":"/a/n.ipynb"}`)),
		asst(tool("Bash", `{"command":"go test ./..."}`), tool("Bash", `{"command":"gh pr list"}`), tool("Bash", `{"command":"ghost --x"}`)),
		asst(`{"type":"text","text":"hello"}`, tool("TodoWrite", `{}`)),
		asst(tool("Read", `{}`), tool("Bash", `{"command":"  "}`), tool("Grep", `{"pattern":" "}`), tool("Edit", `{"file_path":""}`)),
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"x"}]}}`,
		`not json at all`,
		`{"type":"mystery"}`,
		res(`{"status":"sub_issues","sub_issues":[{"title":"A","body":"b"},{"title":"B","body":"b"}]}`),
		res(`{"status":"question","question":"which\nrepo?\u001b[31m"}`),
		res(`{"status":"done","outcome":"commented","comment":"all\ndone"}`),
		`{"type":"result","subtype":"error_max_turns","is_error":false}`,
		asst(tool("Bash", `{"command":"echo "}`)) + "\n" + `{"truncated`,
	}
	got := FromStream(strings.NewReader(strings.Join(lines, "\n")), nil)
	want := []Entry{
		{Kind: Think, Text: "let me look at it"},
		{Kind: Read, Text: "/a/b.go"},
		{Kind: Read, Text: "foo /a"},
		{Kind: Read, Text: "**/*.go"},
		{Kind: Edit, Text: "/a/b.go"},
		{Kind: Edit, Text: "/a/c.go"},
		{Kind: Edit, Text: "/a/n.ipynb"},
		{Kind: Run, Text: "go test ./..."},
		{Kind: GH, Text: "gh pr list"},
		{Kind: Run, Text: "ghost --x"},
		{Kind: GH, Text: "Creating 2 sub-issue(s): A; B"},
		{Kind: Ask, Text: "which repo?[31m"},
		{Kind: Done, Text: "commented: all done"},
		{Kind: Run, Text: "echo"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%v\nwant\n%v", got, want)
	}
}

func TestFromStreamTimes(t *testing.T) {
	l1 := asst(tool("Read", `{"file_path":"a"}`))
	l2 := asst(tool("Read", `{"file_path":"b"}`))
	l3 := asst(tool("Read", `{"file_path":"c"}`))
	t1 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	t3 := t1.Add(time.Minute)
	times := LineTimes{0: t1, int64(len(l1) + 1 + len(l2) + 1): t3}
	got := FromStream(strings.NewReader(l1+"\n"+l2+"\n"+l3+"\n"), times)
	var ats []time.Time
	for _, e := range got {
		ats = append(ats, e.At)
	}
	if want := []time.Time{t1, t1, t3}; !reflect.DeepEqual(ats, want) {
		t.Errorf("times = %v, want %v", ats, want)
	}
}

func TestLongTextIsCut(t *testing.T) {
	got := FromStream(strings.NewReader(asst(tool("Bash", `{"command":"`+strings.Repeat("x", 5000)+`"}`))), nil)
	if len(got) != 1 || len([]rune(got[0].Text)) != maxText+1 {
		t.Errorf("got %d entries, text length %d", len(got), len([]rune(got[0].Text)))
	}
}

func TestKindString(t *testing.T) {
	var names []string
	for k := Read; k <= You; k++ {
		names = append(names, k.String())
	}
	if got := strings.Join(names, " "); got != "read think run edit gh ask wait end done you" {
		t.Errorf("kinds = %s", got)
	}
}

func TestStatus(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	ni, _ := state.NeedsInput("q")
	en, _ := state.Ended(state.PRsOpened)
	cases := []struct {
		s       state.Session
		started time.Time
		want    string
	}{
		{state.Running(), now.Add(-18 * time.Minute), "Session running for 18 min."},
		{state.Running(), now.Add(-10 * time.Second), "Session running for less than a minute."},
		{state.Running(), now.Add(-135 * time.Minute), "Session running for 2 h 15 min."},
		{state.Queued(), now, "Session queued, waiting for a free slot."},
		{ni, now, "Session needs your input."},
		{en, now, "Session ended: PRs opened."},
		{state.NotStarted(), now, "No session yet."},
	}
	for _, c := range cases {
		if got := Status(c.s, c.started, now); got != c.want {
			t.Errorf("Status = %q, want %q", got, c.want)
		}
	}
}
