package runner

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/session"
)

// fastStopPoll makes the runner look for a request to stop often.
func fastStopPoll(t *testing.T) {
	t.Helper()
	old := stopPoll
	stopPoll = 10 * time.Millisecond
	t.Cleanup(func() { stopPoll = old })
}

// readyPipe makes a named pipe a fake claude writes a line to when it is
// ready (the write blocks until the test reads it), and the shell for that.
func readyPipe(t *testing.T) (path, shell string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "ready")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, "echo ready > '" + path + "'\n"
}

// waitReady blocks until the fake claude wrote to the pipe at path.
func waitReady(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path) // blocks until the writer opens it
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	buf := make([]byte, 16)
	if _, err := f.Read(buf); err != nil {
		t.Fatal(err)
	}
}

// startRun runs the runner on wt in the background with script as claude.
func startRun(t *testing.T, wt, script string, o Options) <-chan struct {
	rec session.Record
	err error
} {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	done := make(chan struct {
		rec session.Record
		err error
	}, 1)
	o.Worktree = wt
	go func() {
		rec, err := Run(context.Background(), o)
		done <- struct {
			rec session.Record
			err error
		}{rec, err}
	}()
	return done
}

func runOpts(t *testing.T) (Options, *githubtest.Server) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	return Options{Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)}, fake
}

// A request to stop stops claude and everything in its group, even a child
// that ignores SIGTERM, and the record is Stopped with the session id kept.
// Nothing is written to GitHub.
func TestStopRequestStopsClaudeAndItsGroup(t *testing.T) {
	fastStopPoll(t)
	oldK := killGrace
	killGrace = 300 * time.Millisecond
	t.Cleanup(func() { killGrace = oldK })

	ready, signal := readyPipe(t)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	script := "#!/bin/sh\n(trap '' TERM; exec tail -f /dev/null) &\necho $! > '" + pidFile + "'\n" +
		"printf '%s\\n' '" + initLine + "'\n" + signal + "tail -f /dev/null\n"
	wt := worktree(t)
	o, fake := runOpts(t)
	done := startRun(t, wt, script, o)
	waitReady(t, ready)
	if err := session.RequestStop(wt); err != nil {
		t.Fatal(err)
	}
	var r struct {
		rec session.Record
		err error
	}
	select {
	case r = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the runner did not stop")
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.rec.State() != session.Stopped || r.rec.SessionID() != "sess-1" || r.rec.Error() != "" {
		t.Fatalf("record = %+v, want Stopped with sess-1", r.rec)
	}
	if loaded, ok, err := session.Load(wt); err != nil || !ok || loaded.State() != session.Stopped {
		t.Fatalf("saved record = %+v, %v, %v", loaded, ok, err)
	}
	if session.StopRequested(wt) {
		t.Error("the answered request to stop is left behind")
	}
	if c := fake.Comments(7); len(c) != 0 {
		t.Errorf("comments = %q, want none", c)
	}
	if l := fake.Labels(7); len(l) != 0 {
		t.Errorf("labels = %q, want none", l)
	}
	out, _ := os.ReadFile(session.OutputPath(wt))
	if !strings.Contains(string(out), stoppedNotice) {
		t.Errorf("output has no note about the stop: %s", out)
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if pid <= 0 {
		t.Fatalf("bad pid %q", b)
	}
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if syscall.Kill(pid, 0) == nil {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Error("the child of claude is still running")
	}
}

// A request to stop that is there before claude starts keeps it from
// starting. The session had no id yet, so the record has none.
func TestStopRequestBeforeClaudeStartsDoesNotStartIt(t *testing.T) {
	fastStopPoll(t)
	wt := worktree(t)
	argsFile, _ := fakeClaude(t, []string{initLine, resultQuestion}, 0)
	if err := session.RequestStop(wt); err != nil {
		t.Fatal(err)
	}
	rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s"})
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Stopped || rec.SessionID() != "" {
		t.Fatalf("record = %+v, want Stopped without a session id", rec)
	}
	if _, err := os.Stat(argsFile); err == nil {
		t.Error("claude was started")
	}
}

// A stop asked for after claude printed its result comes too late: the result
// wins, is written, and the log says the result was kept.
func TestStopRequestAfterTheResultKeepsTheResult(t *testing.T) {
	fastStopPoll(t)
	ready, signal := readyPipe(t)
	script := "#!/bin/sh\nprintf '%s\\n' '" + initLine + "'\nprintf '%s\\n' '" + resultDone + "'\n" + signal + "tail -f /dev/null\n"
	wt := worktree(t)
	o, fake := runOpts(t)
	done := startRun(t, wt, script, o)
	waitReady(t, ready)
	// The runner marks a result as seen before it writes the line out, so
	// once the output has it the stop below comes after it.
	deadline := time.Now().Add(10 * time.Second)
	for out, _ := os.ReadFile(session.OutputPath(wt)); !strings.Contains(string(out), `"type":"result"`); out, _ = os.ReadFile(session.OutputPath(wt)) {
		if time.Now().After(deadline) {
			t.Fatal("the runner never read the result")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := session.RequestStop(wt); err != nil {
		t.Fatal(err)
	}
	var r struct {
		rec session.Record
		err error
	}
	select {
	case r = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the runner did not go on")
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.rec.State() != session.Written {
		t.Fatalf("record = %+v, want Written", r.rec)
	}
	if c := fake.Comments(7); len(c) != 1 {
		t.Errorf("comments = %q, want the result's", c)
	}
	out, _ := os.ReadFile(session.OutputPath(wt))
	if !strings.Contains(string(out), "the result is kept") {
		t.Errorf("output has no note about the late stop: %s", out)
	}
}

// A session asked to stop as it proposes sub-issues does not create them and
// is not resumed: it is Stopped.
func TestStopRequestBeforeSubIssuesAreCreatedStopsThere(t *testing.T) {
	fastStopPoll(t)
	ready, signal := readyPipe(t)
	script := "#!/bin/sh\nprintf '%s\\n' '" + initLine + "'\nprintf '%s\\n' '" + subsLine("sess-1", "first") + "'\n" + signal + "tail -f /dev/null\n"
	wt := worktree(t)
	o, fake := runOpts(t)
	done := startRun(t, wt, script, o)
	waitReady(t, ready)
	if err := session.RequestStop(wt); err != nil {
		t.Fatal(err)
	}
	var r struct {
		rec session.Record
		err error
	}
	select {
	case r = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the runner did not go on")
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.rec.State() != session.Stopped || r.rec.SessionID() != "sess-1" {
		t.Fatalf("record = %+v, want Stopped with sess-1", r.rec)
	}
	if c := fake.Created(); len(c) != 0 {
		t.Errorf("created = %+v, want none", c)
	}
}

// A Stopped record does not block a run: continuing it resumes the session.
func TestStoppedSessionCanBeResumed(t *testing.T) {
	wt := worktree(t)
	if err := session.Save(wt, mk(t)(session.NewStopped("sess-1", session.OutputPath(wt)))); err != nil {
		t.Fatal(err)
	}
	argsFile, _ := fakeClaude(t, []string{initLine, resultQuestion}, 0)
	rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "go on", SystemPrompt: "s", Mode: session.ModeAnswer})
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Written {
		t.Fatalf("record = %+v, want Written", rec)
	}
	args := readArgs(t, argsFile)
	if i := indexOf(args, "--resume"); i < 0 || args[i+1] != "sess-1" {
		t.Errorf("args = %q, want --resume sess-1", args)
	}
}

// A claude that prints a result as it shuts down on the stop's SIGTERM is
// still stopped: that result came after the stop, so it is not written.
func TestResultPrintedOnTheStopDoesNotWinOverIt(t *testing.T) {
	fastStopPoll(t)
	ready, signal := readyPipe(t)
	script := "#!/bin/sh\nonterm() { printf '%s\\n' '" + resultDone + "'; exit 0; }\ntrap onterm TERM\n" +
		"printf '%s\\n' '" + initLine + "'\n" + signal + "tail -f /dev/null &\nwait $!\n" // wait lets the trap run at once
	wt := worktree(t)
	o, fake := runOpts(t)
	done := startRun(t, wt, script, o)
	waitReady(t, ready)
	if err := session.RequestStop(wt); err != nil {
		t.Fatal(err)
	}
	var r struct {
		rec session.Record
		err error
	}
	select {
	case r = <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the runner did not stop")
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.rec.State() != session.Stopped || r.rec.SessionID() != "sess-1" {
		t.Fatalf("record = %+v, want Stopped with sess-1", r.rec)
	}
	if c := fake.Comments(7); len(c) != 0 {
		t.Errorf("comments = %q, want none", c)
	}
	if l := fake.Labels(7); len(l) != 0 {
		t.Errorf("labels = %q, want none", l)
	}
}
