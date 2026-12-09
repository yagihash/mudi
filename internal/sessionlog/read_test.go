package sessionlog_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/sessionlog"
)

const (
	initLine = `{"type":"system","subtype":"init","session_id":"sess-1"}`
	readLine = `{"type":"assistant","session_id":"sess-1","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/x/README.md"}}]}}`
	editLine = `{"type":"assistant","session_id":"sess-1","message":{"content":[{"type":"tool_use","name":"Edit","input":{"file_path":"/x/main.go"}}]}}`
	askLine  = `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"question","question":"which repo?"}}`
	doneLine = `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"done","outcome":"commented","comment":"ok"}}`
)

// fakeClaude puts a `claude` on PATH that prints lines and exits with code.
func fakeClaude(t *testing.T, code int, lines ...string) {
	t.Helper()
	dir := t.TempDir()
	var sb strings.Builder
	sb.WriteString("#!/bin/sh\n")
	for _, l := range lines {
		sb.WriteString("printf '%s\\n' '" + l + "'\n")
	}
	sb.WriteString("exit " + string(rune('0'+code)) + "\n")
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(sb.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// gitDir is a real git repository in a temporary directory.
func gitDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", d, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	return d
}

func kinds(es []sessionlog.Entry) string {
	var ks []string
	for _, e := range es {
		ks = append(ks, e.Kind.String())
	}
	return strings.Join(ks, " ")
}

func TestRunnerLogShowsAskYouDoneOnceEach(t *testing.T) {
	wt := gitDir(t)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	gh, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	o := runner.Options{Repo: config.Repo{Owner: "o", Name: "r"}, Issue: 7, GitHub: gh, Worktree: wt, Prompt: "start", SystemPrompt: "s"}

	// Start: claude reads a file and stops with a question.
	fakeClaude(t, 0, initLine, readLine, askLine)
	if _, err := runner.Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	got, err := sessionlog.Load(wt)
	if err != nil {
		t.Fatal(err)
	}
	if kinds(got) != "read ask" {
		t.Fatalf("after start: %s", kinds(got))
	}

	// The answer's run fails, then is tried again with the same answer.
	o.Resume, o.Answer, o.Prompt = true, true, "the\nmudi repo\x1b"
	fakeClaude(t, 1, initLine)
	if rec, err := runner.Run(context.Background(), o); err != nil || rec.State() != session.Failed {
		t.Fatalf("want a failed record: %v %v", rec.State(), err)
	}
	if got, _ := sessionlog.Load(wt); kinds(got) != "read ask you end" {
		t.Fatalf("after failed answer: %s", kinds(got))
	}
	fakeClaude(t, 0, initLine, editLine, doneLine)
	if _, err := runner.Run(context.Background(), o); err != nil { // the retry, with the same answer
		t.Fatal(err)
	}
	got, err = sessionlog.Load(wt)
	if err != nil {
		t.Fatal(err)
	}
	// The failure of the first attempt is gone from the record once the retry
	// succeeds, so the log is the story: ask, you, edit, done.
	if kinds(got) != "read ask you edit done" {
		t.Fatalf("final: %s", kinds(got))
	}
	if got[2].Text != "the mudi repo" {
		t.Errorf("you text = %q", got[2].Text)
	}
	for i := 1; i < len(got); i++ {
		if got[i].At.Before(got[i-1].At) {
			t.Errorf("entry %d is before entry %d: %v", i, i-1, got)
		}
		if got[i].At.IsZero() {
			t.Errorf("entry %d has no time", i)
		}
	}
	// A fresh start drops the old answers.
	o.Resume, o.Answer, o.Prompt = false, false, "again"
	fakeClaude(t, 0, initLine, askLine)
	if _, err := runner.Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if got, _ := sessionlog.Load(wt); kinds(got) != "ask" {
		t.Errorf("after restart: %s", kinds(got))
	}
}

func TestSubIssueContinuationIsNotYou(t *testing.T) {
	wt := gitDir(t)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	gh, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	sub := `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"sub_issues","sub_issues":[{"title":"A","body":"b"}]}}`
	dir := t.TempDir()
	counter := filepath.Join(dir, "n")
	script := "#!/bin/sh\nif [ -e '" + counter + "' ]; then printf '%s\\n' '" + doneLine + "'; else touch '" + counter + "'; printf '%s\\n' '" + sub + "'; fi\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	o := runner.Options{Repo: config.Repo{Owner: "o", Name: "r"}, Issue: 7, GitHub: gh, Worktree: wt, Prompt: "start", SystemPrompt: "s"}
	if _, err := runner.Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	got, err := sessionlog.Load(wt)
	if err != nil {
		t.Fatal(err)
	}
	if kinds(got) != "gh done" {
		t.Errorf("log = %s, want gh done (no you)", kinds(got))
	}
}

func TestQueuedIsWait(t *testing.T) {
	wt := gitDir(t)
	rec, err := session.NewQueued("", session.OutputPath(wt), session.QueuedRun{At: refTime(), Prompt: "p", SystemPrompt: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Save(wt, rec); err != nil {
		t.Fatal(err)
	}
	got, err := sessionlog.Load(wt)
	if err != nil {
		t.Fatal(err)
	}
	want := []sessionlog.Entry{{At: refTime(), Kind: sessionlog.Wait, Text: "Waiting for a free slot."}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

func refTime() time.Time { return time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC) }

func TestEndIsAtTheTimeTheFailureWasRecorded(t *testing.T) {
	wt := gitDir(t)
	rec, err := session.NewFailed("", session.OutputPath(wt), "boom")
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Save(wt, rec); err != nil {
		t.Fatal(err)
	}
	// Touching the file later (a copy, a backup) does not move the time.
	later := time.Now().Add(48 * time.Hour)
	if err := os.Chtimes(session.Path(wt), later, later); err != nil {
		t.Fatal(err)
	}
	got, err := sessionlog.Load(wt)
	if err != nil || len(got) != 1 || got[0].Kind != sessionlog.End {
		t.Fatalf("log = %v, %v", got, err)
	}
	if !got[0].At.Equal(rec.EndedAt()) {
		t.Errorf("end at %v, want %v", got[0].At, rec.EndedAt())
	}
}
