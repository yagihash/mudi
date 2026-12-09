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
		{State: Running, PID: 42, OutputFile: out},
		{State: Running, PID: 42, SessionID: "s1", OutputFile: out},
		{State: Written, SessionID: "s1", OutputFile: out, Result: result.Question{Text: "which one?"}},
		{State: Written, SessionID: "s1", OutputFile: out, Result: result.Question{Text: "the plan", Plan: true}},
		{State: Finished, PID: 42, SessionID: "s1", OutputFile: out, Result: result.Question{Text: "which one?"}},
		{State: Finished, SessionID: "s1", OutputFile: out, Error: "write failed", Result: result.Question{Text: "q"}},
		{State: Finished, SessionID: "s1", OutputFile: out, Result: result.SubIssues{Issues: []result.SubIssue{{Title: "a", Body: "b"}}}},
		{State: Written, SessionID: "s1", OutputFile: out, Result: result.Done{Outcome: result.PRsOpened, Labels: []string{"x"}, Comment: "hi", PRURLs: []string{"https://example.com/1"}}},
		{State: Failed, OutputFile: out, Error: "boom"},
		{State: Queued, OutputFile: out, Queued: &QueuedRun{At: time.Date(2026, 12, 10, 1, 2, 3, 4, time.UTC), Prompt: "go", SystemPrompt: "sp"}},
		{State: Queued, SessionID: "s1", OutputFile: out, Queued: &QueuedRun{At: time.Date(2026, 12, 10, 1, 2, 3, 4, time.UTC), Prompt: "the answer", SystemPrompt: "sp", Model: "opus", Resume: true}},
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
		"running with result":         {State: Running, PID: 1, OutputFile: out, Result: result.Question{Text: "q"}},
		"finished no result":          {State: Finished, SessionID: "s", OutputFile: out},
		"finished no id":              {State: Finished, OutputFile: out, Result: result.Question{Text: "q"}},
		"failed no error":             {State: Failed, OutputFile: out},
		"failed with result":          {State: Failed, OutputFile: out, Error: "e", Result: result.Question{Text: "q"}},
		"unknown state":               {State: "weird", OutputFile: out},
		"no output file":              {State: Running, PID: 1},
		"running no pid":              {State: Running, OutputFile: out},
		"finished with pid and error": {State: Finished, PID: 1, SessionID: "s", OutputFile: out, Error: "e", Result: result.Question{Text: "q"}},
		"written with pid":            {State: Written, PID: 1, SessionID: "s", OutputFile: out, Result: result.Question{Text: "q"}},
		"written with error":          {State: Written, SessionID: "s", OutputFile: out, Error: "e", Result: result.Question{Text: "q"}},
		"written sub_issues":          {State: Written, SessionID: "s", OutputFile: out, Result: result.SubIssues{Issues: []result.SubIssue{{Title: "a"}}}},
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
		if err := Save(wt, Record{State: Running, PID: 42, SessionID: id, OutputFile: OutputPath(wt)}); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(Dir(wt))
	if len(entries) != 1 || entries[0].Name() != "session.json" {
		t.Errorf("entries = %v, want only session.json", entries)
	}
	got, _, _ := Load(wt)
	if got.SessionID != "b" {
		t.Errorf("SessionID = %q, want b", got.SessionID)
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
		"running, alive":         {Record{State: Running, PID: os.Getpid(), OutputFile: out}, true},
		"finished and writing":   {Record{State: Finished, PID: os.Getpid(), SessionID: "s", OutputFile: out, Result: q}, true},
		"finished, write failed": {Record{State: Finished, SessionID: "s", OutputFile: out, Result: q, Error: "e"}, false},
		"written":                {Record{State: Written, SessionID: "s", OutputFile: out, Result: q}, false},
		"failed":                 {Record{State: Failed, OutputFile: out, Error: "e"}, false},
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
		{State: Queued, OutputFile: out},                                                          // no queue data
		{State: Running, PID: 1, OutputFile: out, Queued: q},                                      // queue data on running
		{State: Queued, PID: 1, OutputFile: out, Queued: q},                                       // pid on queued
		{State: Queued, OutputFile: out, Queued: &QueuedRun{Prompt: "go"}},                        // no time
		{State: Queued, OutputFile: out, Queued: &QueuedRun{At: q.At}},                            // no prompt
		{State: Queued, OutputFile: out, Queued: &QueuedRun{At: q.At, Prompt: "x", Resume: true}}, // resume without session id
	}
	for i, r := range bad {
		if err := Save(wt, r); err == nil {
			t.Errorf("case %d: Save accepted %+v", i, r)
		}
	}
}

func TestPendingPlan(t *testing.T) {
	out := OutputPath(t.TempDir())
	queued := func(plan string, resume bool) Record {
		return Record{State: Queued, SessionID: "s", OutputFile: out, Queued: &QueuedRun{At: time.Now(), Prompt: "a", Resume: resume, AnswersPlan: plan}}
	}
	for name, tt := range map[string]struct {
		rec  Record
		want string
		ok   bool
	}{
		"written plan":     {Record{State: Written, SessionID: "s", OutputFile: out, Result: result.Question{Text: "p", Plan: true}}, "p", true},
		"written question": {Record{State: Written, SessionID: "s", OutputFile: out, Result: result.Question{Text: "q"}}, "", false},
		"written done":     {Record{State: Written, SessionID: "s", OutputFile: out, Result: result.Done{Outcome: result.Unclear}}, "", false},
		"queued answer":    {queued("p", true), "p", true},
		"queued plain":     {queued("", true), "", false},
	} {
		if got, ok := tt.rec.PendingPlan(); got != tt.want || ok != tt.ok {
			t.Errorf("%s: PendingPlan = %q, %v", name, got, ok)
		}
	}
	if err := queued("p", false).validate(); err == nil {
		t.Error("a plan answered by a non-resume is valid")
	}
}
