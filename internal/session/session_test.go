package session

import (
	"os"
	"os/exec"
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
		{state: Written, sessionID: "s1", outputFile: out, result: result.Done{Outcome: result.PRsOpened, Labels: []string{}, PRURLs: []string{}, WaitingFor: "the release on 2027-01-10"}},
		{state: Failed, outputFile: out, err: "boom"},
		{state: Rejected, sessionID: "s1", outputFile: out},
		{state: Stopped, sessionID: "s1", outputFile: out},
		{state: Stopped, outputFile: out},
		{state: Queued, outputFile: out, queued: &QueuedRun{At: time.Date(2026, 12, 10, 1, 2, 3, 4, time.UTC), Prompt: "go", SystemPrompt: "sp"}},
		{state: Queued, sessionID: "s1", outputFile: out, queued: &QueuedRun{At: time.Date(2026, 12, 10, 1, 2, 3, 4, time.UTC), Prompt: "the answer", SystemPrompt: "sp", Model: "opus", Mode: ModeResume}},
		{state: Queued, outputFile: out, queued: &QueuedRun{At: time.Date(2026, 12, 10, 1, 2, 3, 4, time.UTC), Prompt: "go", SystemPrompt: "sp", SubIssueLabels: []string{"a", "b"}, SubIssueAssignees: []string{"@me"}}},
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
		"rejected with pid":           {state: Rejected, sessionID: "s", outputFile: out, pid: 1},
		"rejected with result":        {state: Rejected, sessionID: "s", outputFile: out, result: result.Question{Text: "q", Plan: true}},
		"rejected with error":         {state: Rejected, sessionID: "s", outputFile: out, err: "e"},
		"rejected no session id":      {state: Rejected, outputFile: out},
		"stopped with pid":            {state: Stopped, sessionID: "s", outputFile: out, pid: 1},
		"stopped with result":         {state: Stopped, sessionID: "s", outputFile: out, result: result.Question{Text: "q"}},
		"stopped with error":          {state: Stopped, sessionID: "s", outputFile: out, err: "e"},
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
		{state: Queued, outputFile: out},                                                              // no queue data
		{state: Running, pid: 1, outputFile: out, queued: q},                                          // queue data on running
		{state: Queued, pid: 1, outputFile: out, queued: q},                                           // pid on queued
		{state: Queued, outputFile: out, queued: &QueuedRun{Prompt: "go"}},                            // no time
		{state: Queued, outputFile: out, queued: &QueuedRun{At: q.At}},                                // no prompt
		{state: Queued, outputFile: out, queued: &QueuedRun{At: q.At, Prompt: "x", Mode: ModeResume}}, // resume without session id
	}
	for i, r := range bad {
		if err := Save(wt, r); err == nil {
			t.Errorf("case %d: Save accepted %+v", i, r)
		}
	}
}

func TestFailureCarriesItsEndTimeAndAnswerNumber(t *testing.T) {
	wt := t.TempDir()
	before := time.Now().Add(-time.Second)
	f, err := NewFailed("s", OutputPath(wt), "boom")
	if err != nil {
		t.Fatal(err)
	}
	if f.EndedAt().Before(before) || f.EndedAt().After(time.Now().Add(time.Second)) {
		t.Fatalf("EndedAt = %v", f.EndedAt())
	}
	f, err = NewFailedForAnswer("s", OutputPath(wt), "boom", mustAnswer(t, 3, "x"))
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(wt, f); err != nil {
		t.Fatal(err)
	}
	got, _, err := Load(wt)
	if err != nil || !got.EndedAt().Equal(f.EndedAt()) || got.Answer().Seq() != 3 {
		t.Fatalf("loaded %+v, %v", got, err)
	}
	w, err := NewWritten("s", OutputPath(wt), result.Done{Outcome: result.Commented})
	if err != nil {
		t.Fatal(err)
	}
	if !w.EndedAt().IsZero() {
		t.Error("a written record has an end time")
	}
	if _, err := NewRunningForAnswer(0, "s", OutputPath(wt), AnswerRun{}); err == nil {
		t.Error("a running record without a pid was made")
	}
}

func TestAppendAnswerIsIdempotentByNumber(t *testing.T) {
	wt := t.TempDir()
	at := time.Now()
	for _, a := range []Answer{{Seq: 1, At: at, Text: "a"}, {Seq: 1, At: at, Text: "a"}, {Seq: 2, At: at, Text: "a"}} {
		if err := AppendAnswer(wt, a); err != nil {
			t.Fatal(err)
		}
	}
	got, err := LoadAnswers(wt)
	if err != nil || len(got) != 2 || got[0].Seq != 1 || got[1].Seq != 2 {
		t.Errorf("answers = %+v, %v", got, err)
	}
	if err := AppendAnswer(wt, Answer{At: at, Text: "x"}); err == nil {
		t.Error("an answer without a number was recorded")
	}
}

func mustAnswer(t *testing.T, seq int, text string) AnswerRun {
	t.Helper()
	a, err := NewAnswerRun(seq, text)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestNewAnswerRunNeedsNumberAndWords(t *testing.T) {
	for _, c := range []struct {
		seq  int
		text string
	}{{0, "x"}, {-1, "x"}, {1, ""}} {
		if _, err := NewAnswerRun(c.seq, c.text); err == nil {
			t.Errorf("NewAnswerRun(%d, %q) succeeded", c.seq, c.text)
		}
	}
}

func TestRetryMode(t *testing.T) {
	withID, err := NewFailed("s", "out", "boom")
	if err != nil {
		t.Fatal(err)
	}
	noID, err := NewFailed("", "out", "boom")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		rec  Record
		ok   bool
		in   Mode
		want Mode
		err  bool
	}{
		{"session id resumes", withID, true, ModeFresh, ModeResume, false},
		{"session id keeps an answer", withID, true, ModeAnswer, ModeAnswer, false},
		{"no session id starts over", noID, true, ModeResume, ModeFresh, false},
		{"no record starts over", Record{}, false, ModeFresh, ModeFresh, false},
		{"an answer without a session id", noID, true, ModeAnswer, Mode{}, true},
		{"an answer without a record", Record{}, false, ModeAnswer, Mode{}, true},
	} {
		got, err := RetryMode(c.rec, c.ok, c.in)
		if (err != nil) != c.err || got != c.want {
			t.Errorf("%s: got %v, %v", c.name, got, err)
		}
	}
}

func TestQueuedRunKeepsTheAnswerItWasRetriedFor(t *testing.T) {
	wt := t.TempDir()
	run := QueuedRun{At: time.Now(), Prompt: "yes", Mode: ModeAnswer, Answer: mustAnswer(t, 2, "yes")}
	rec, err := NewQueued("s", OutputPath(wt), run)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(wt, rec); err != nil {
		t.Fatal(err)
	}
	got, ok, err := Load(wt)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if a := got.Answer(); a.Seq() != 2 || a.Text() != "yes" {
		t.Errorf("answer = %+v", a)
	}
	run.Mode = ModeResume
	if _, err := NewQueued("s", OutputPath(wt), run); err == nil {
		t.Error("a queued run that does not answer was given an answer")
	}
}

func TestStopRequest(t *testing.T) {
	wt := filepath.Join(t.TempDir(), "wt") // no .mudi yet
	if StopRequested(wt) {
		t.Fatal("a stop is asked for before anyone asked")
	}
	if err := ClearStop(wt); err != nil {
		t.Fatalf("ClearStop without a request: %v", err)
	}
	if err := RequestStop(wt); err != nil {
		t.Fatal(err)
	}
	if !StopRequested(wt) {
		t.Fatal("the request is not seen")
	}
	if err := RequestStop(wt); err != nil {
		t.Fatalf("asking again: %v", err)
	}
	if err := ClearStop(wt); err != nil {
		t.Fatal(err)
	}
	if StopRequested(wt) {
		t.Fatal("the request is still seen after ClearStop")
	}
}

// A follow-up is recorded with its heading (a retry sends what was sent), and
// Words gives the user's words alone; an answer has no heading to take off.
func TestFollowUpWordsTakeOffOnlyTheHeading(t *testing.T) {
	for _, c := range []struct{ text, want string }{
		{FollowUp("also rename x"), "also rename x"},
		{FollowUp("line 1\nline 2"), "line 1\nline 2"},
		{"use option B", "use option B"},
		{"say " + FollowUpHeading, "say " + FollowUpHeading},
	} {
		if got := (Answer{Text: c.text}).Words(); got != c.want {
			t.Errorf("Words of %q = %q, want %q", c.text, got, c.want)
		}
	}
	if !strings.HasPrefix(FollowUp("x"), FollowUpHeading+"\n") {
		t.Errorf("FollowUp = %q, want the heading on its own line first", FollowUp("x"))
	}
}

// TestBusyAsksTheRunnersLock: once a runner has taken the lock of a worktree,
// the lock tells whether a runner lives, whatever process has the pid of the
// record now. Without a lock file (a runner of a mudi from before the lock)
// the pid still decides.
func TestBusyAsksTheRunnersLock(t *testing.T) {
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	dead := gone.Process.Pid
	const none, free, held = "no lock file", "lock free", "lock held"
	for _, c := range []struct {
		lock string
		pid  int
		want bool
	}{
		{none, os.Getpid(), true},
		{none, dead, false},
		{free, os.Getpid(), false}, // another process got the pid of a dead runner
		{free, dead, false},
		{held, os.Getpid(), true},
		{held, dead, true},
	} {
		wt := t.TempDir()
		if c.lock != none {
			unlock, err := LockRun(wt)
			if err != nil {
				t.Fatal(err)
			}
			if c.lock == held {
				defer unlock()
			} else {
				unlock()
			}
		}
		q := result.Question{Text: "q"}
		for _, r := range []Record{
			{state: Running, pid: c.pid, outputFile: OutputPath(wt)},
			{state: Finished, pid: c.pid, sessionID: "s", outputFile: OutputPath(wt), result: q},
		} {
			if err := Save(wt, r); err != nil {
				t.Fatal(err)
			}
			got, ok, err := Load(wt)
			if err != nil || !ok {
				t.Fatalf("Load = %v, %v", ok, err)
			}
			if got.Busy() != c.want {
				t.Errorf("%s, %s, pid alive=%v: Busy = %v, want %v", r.state, c.lock, c.pid != dead, got.Busy(), c.want)
			}
		}
		// A held lock does not make a session that ended busy.
		if err := Save(wt, Record{state: Failed, outputFile: OutputPath(wt), err: "e", endedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
		if got, _, _ := Load(wt); got.Busy() {
			t.Errorf("%s: a failed session is busy", c.lock)
		}
	}
}
