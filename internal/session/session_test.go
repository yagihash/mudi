package session

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/result"
)

func TestRoundTrip(t *testing.T) {
	wt := t.TempDir()
	out := OutputPath(wt)
	cases := []Record{
		{state: Running, pid: 42, outputFile: out},
		{state: Running, pid: 42, sessionID: "s1", outputFile: out},
		{state: Written, sessionID: "s1", outputFile: out, result: result.Question{Text: "which one?"}},
		{state: Written, sessionID: "s1", outputFile: out, result: result.Question{Text: "the plan", Plan: true}},
		{state: Finished, pid: 42, sessionID: "s1", outputFile: out, result: result.Question{Text: "which one?"}},
		{state: Finished, sessionID: "s1", outputFile: out, err: "write failed", result: result.Question{Text: "q"}},
		{state: Finished, sessionID: "s1", outputFile: out, result: result.SubIssues{Issues: []result.SubIssue{{Title: "a", Body: "b"}}}},
		{state: Written, sessionID: "s1", outputFile: out, result: result.Done{Outcome: result.PRsOpened, Labels: []string{"x"}, Comment: "hi", PRURLs: []string{"https://example.com/1"}}},
		{state: Failed, outputFile: out, err: "boom"},
		{state: Queued, outputFile: out, queued: &QueuedRun{At: time.Date(2026, 12, 10, 1, 2, 3, 4, time.UTC), Prompt: "go", SystemPrompt: "sp"}},
		{state: Queued, sessionID: "s1", outputFile: out, queued: &QueuedRun{At: time.Date(2026, 12, 10, 1, 2, 3, 4, time.UTC), Prompt: "the answer", SystemPrompt: "sp", Model: "opus", Resume: true}},
	}
	for _, want := range cases {
		if err := Save(wt, want); err != nil {
			t.Fatalf("%+v: Save: %v", want, err)
		}
		got, ok, err := Load(wt)
		if err != nil || !ok {
			t.Fatalf("%+v: Load = %v, %v", want, ok, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	}
}

func TestLoadMissing(t *testing.T) {
	_, ok, err := Load(t.TempDir())
	if ok || err != nil {
		t.Fatalf("Load = %v, %v; want no record", ok, err)
	}
}

func TestSaveRejectsImpossibleRecords(t *testing.T) {
	wt := t.TempDir()
	out := OutputPath(wt)
	for name, r := range map[string]Record{
		"running with result":         {state: Running, pid: 1, outputFile: out, result: result.Question{Text: "q"}},
		"finished no result":          {state: Finished, sessionID: "s", outputFile: out},
		"finished no id":              {state: Finished, outputFile: out, result: result.Question{Text: "q"}},
		"failed no error":             {state: Failed, outputFile: out},
		"failed with result":          {state: Failed, outputFile: out, err: "e", result: result.Question{Text: "q"}},
		"unknown state":               {state: "weird", outputFile: out},
		"no output file":              {state: Running, pid: 1},
		"running no pid":              {state: Running, outputFile: out},
		"finished with pid and error": {state: Finished, pid: 1, sessionID: "s", outputFile: out, err: "e", result: result.Question{Text: "q"}},
		"written with pid":            {state: Written, pid: 1, sessionID: "s", outputFile: out, result: result.Question{Text: "q"}},
		"written with error":          {state: Written, sessionID: "s", outputFile: out, err: "e", result: result.Question{Text: "q"}},
		"written sub_issues":          {state: Written, sessionID: "s", outputFile: out, result: result.SubIssues{Issues: []result.SubIssue{{Title: "a"}}}},
	} {
		if err := Save(wt, r); err == nil {
			t.Errorf("%s: Save succeeded", name)
		}
	}
	if _, err := os.Stat(Path(wt)); err == nil {
		t.Error("a rejected record left a file behind")
	}
}

func TestSaveLeavesNoTempFilesAndReplacesAtomically(t *testing.T) {
	wt := t.TempDir()
	for _, id := range []string{"a", "b"} {
		if err := Save(wt, Record{state: Running, pid: 42, sessionID: id, outputFile: OutputPath(wt)}); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(Dir(wt))
	if len(entries) != 1 || entries[0].Name() != "session.json" {
		t.Errorf("entries = %v, want only session.json", entries)
	}
	got, _, _ := Load(wt)
	if got.SessionID() != "b" {
		t.Errorf("SessionID = %q, want b", got.SessionID())
	}
}

func TestLoadRejectsCorruptRecords(t *testing.T) {
	wt := t.TempDir()
	if err := os.MkdirAll(Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		`{not json`,
		`{"state":"finished","session_id":"s","output_file":"o","result":{"status":"nope"}}`,
		`{"state":"finished","session_id":"s","output_file":"o"}`,
	} {
		if err := os.WriteFile(Path(wt), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Load(wt); err == nil || !strings.Contains(err.Error(), filepath.Base(Path(wt))) {
			t.Errorf("%s: err = %v", body, err)
		}
	}
}

func TestBusy(t *testing.T) {
	out := "o"
	q := result.Question{Text: "q"}
	for name, c := range map[string]struct {
		r    Record
		want bool
	}{
		"running, alive":         {Record{state: Running, pid: os.Getpid(), outputFile: out}, true},
		"finished and writing":   {Record{state: Finished, pid: os.Getpid(), sessionID: "s", outputFile: out, result: q}, true},
		"finished, write failed": {Record{state: Finished, sessionID: "s", outputFile: out, result: q, err: "e"}, false},
		"written":                {Record{state: Written, sessionID: "s", outputFile: out, result: q}, false},
		"failed":                 {Record{state: Failed, outputFile: out, err: "e"}, false},
	} {
		if got := c.r.Busy(); got != c.want {
			t.Errorf("%s: Busy = %v, want %v", name, got, c.want)
		}
	}
}

func TestQueuedRecordShapes(t *testing.T) {
	wt := t.TempDir()
	out := OutputPath(wt)
	q := &QueuedRun{At: time.Now(), Prompt: "go"}
	bad := []Record{
		{state: Queued, outputFile: out},                                                          // no queue data
		{state: Running, pid: 1, outputFile: out, queued: q},                                      // queue data on running
		{state: Queued, pid: 1, outputFile: out, queued: q},                                       // pid on queued
		{state: Queued, outputFile: out, queued: &QueuedRun{Prompt: "go"}},                        // no time
		{state: Queued, outputFile: out, queued: &QueuedRun{At: q.At}},                            // no prompt
		{state: Queued, outputFile: out, queued: &QueuedRun{At: q.At, Prompt: "x", Resume: true}}, // resume without session id
	}
	for i, r := range bad {
		if err := Save(wt, r); err == nil {
			t.Errorf("case %d: Save accepted %+v", i, r)
		}
	}
}

func TestPendingPlan(t *testing.T) {
	out := OutputPath(t.TempDir())
	must := func(r Record, err error) Record {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	written := func(res result.Result) Record { return must(NewWritten("s", out, res)) }
	queued := func(plan string) Record {
		return must(NewQueued("s", out, QueuedRun{At: time.Now(), Prompt: "a", Resume: true, AnswersPlan: plan}))
	}
	for name, tt := range map[string]struct {
		rec  Record
		want string
		ok   bool
	}{
		"written plan":     {written(result.Question{Text: "p", Plan: true}), "p", true},
		"written question": {written(result.Question{Text: "q"}), "", false},
		"written done":     {written(result.Done{Outcome: result.Unclear}), "", false},
		"queued answer":    {queued("p"), "p", true},
		"queued plain":     {queued(""), "", false},
	} {
		if got, ok := tt.rec.PendingPlan(); got != tt.want || ok != tt.ok {
			t.Errorf("%s: PendingPlan = %q, %v", name, got, ok)
		}
	}
	if _, err := NewQueued("s", out, QueuedRun{At: time.Now(), Prompt: "a", AnswersPlan: "p"}); err == nil {
		t.Error("a plan answered by a non-resume is valid")
	}
}
