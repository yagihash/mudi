package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
)

const resultQuestion = `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"question","question":"which?"}}`
const resultDone = `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"done","outcome":"commented","comment":"ok"}}`

// fakeClaude installs a `claude` on PATH that records its arguments (one per
// line, NUL-free), after "system" and its system prompt, and then "stdin" and
// its standard input, in args.txt and its working directory in cwd.txt, prints
// the lines of stdout, and exits with exitCode.
func fakeClaude(t *testing.T, stdout []string, exitCode int) (argsFile, cwdFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args.txt")
	cwdFile = filepath.Join(dir, "cwd.txt")
	var sb strings.Builder
	sb.WriteString("#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\nprintf '%s\\n' \"$@\" > '" + argsFile + "'\npwd > '" + cwdFile + "'\n")
	for _, l := range stdout {
		sb.WriteString("printf '%s\\n' '" + l + "'\n")
	}
	sb.WriteString("echo oops >&2\n")
	sb.WriteString("exit " + string(rune('0'+exitCode)) + "\n")
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(sb.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return argsFile, cwdFile
}

func readArgs(t *testing.T, f string) []string {
	t.Helper()
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func worktree(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

const initLine = `{"type":"system","subtype":"init","session_id":"sess-1"}`
const midLine = `{"type":"assistant","session_id":"sess-1"}`

func TestStartRecordsQuestion(t *testing.T) {
	wt := worktree(t)
	argsFile, cwdFile := fakeClaude(t, []string{initLine, midLine, resultQuestion}, 0)

	rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "do it", SystemPrompt: "be nice"})
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := []string{"system", "be nice", "-p", "--verbose", "--output-format", "stream-json", "--permission-mode", "auto",
		"--json-schema", result.Schema(), "--append-system-prompt-file", ".mudi/system-prompt.md", "stdin", "do it"}
	// printf '%s\n' prints the schema's own newlines too, so compare joined.
	if got := strings.Join(readArgs(t, argsFile), "\n"); got != strings.Join(wantArgs, "\n") {
		t.Errorf("args = %q\nwant %q", got, strings.Join(wantArgs, "\n"))
	}
	if cwd, _ := os.ReadFile(cwdFile); strings.TrimSpace(string(cwd)) != wt {
		t.Errorf("cwd = %q, want %q", cwd, wt)
	}
	out, _ := os.ReadFile(session.OutputPath(wt))
	if want := strings.Join([]string{initLine, midLine, resultQuestion}, "\n") + "\n"; string(out) != want {
		t.Errorf("output = %q", out)
	}
	loaded, ok, err := session.Load(wt)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	want := mk(t)(session.NewWritten("sess-1", session.OutputPath(wt), result.Question{Text: "which?"}))
	if !reflect.DeepEqual(loaded, want) || !reflect.DeepEqual(rec, want) {
		t.Errorf("record = %+v / %+v, want %+v", loaded, rec, want)
	}
}

func TestModelPassedOnlyWhenSet(t *testing.T) {
	wt := worktree(t)
	argsFile, _ := fakeClaude(t, []string{resultQuestion}, 0)
	if _, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Model: "opus"}); err != nil {
		t.Fatal(err)
	}
	args := readArgs(t, argsFile)
	if i := indexOf(args, "--model"); i < 0 || args[i+1] != "opus" {
		t.Errorf("args = %q, want --model opus", args)
	}
	if _, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s"}); err != nil {
		t.Fatal(err)
	}
	if indexOf(readArgs(t, argsFile), "--model") >= 0 {
		t.Error("--model passed although unset")
	}
}

func indexOf(s []string, v string) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return -1
}

func TestResumeUsesRecordedSessionID(t *testing.T) {
	wt := worktree(t)
	fakeClaude(t, []string{initLine, resultQuestion}, 0)
	if _, err := Run(context.Background(), Options{Worktree: wt, Prompt: "start", SystemPrompt: "s"}); err != nil {
		t.Fatal(err)
	}
	argsFile, _ := fakeClaude(t, []string{initLine, resultDone}, 0)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "my answer", SystemPrompt: "s", Mode: session.ModeResume, Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)})
	if err != nil {
		t.Fatal(err)
	}
	args := readArgs(t, argsFile)
	if i := indexOf(args, "--resume"); i < 0 || args[i+1] != "sess-1" || args[len(args)-1] != "my answer" {
		t.Errorf("args = %q", args)
	}
	if d, ok := rec.Result().(result.Done); !ok || d.Outcome != result.Commented {
		t.Errorf("result = %+v", rec.Result())
	}
	if loaded, _, _ := session.Load(wt); !reflect.DeepEqual(loaded, rec) {
		t.Errorf("recorded %+v, returned %+v", loaded, rec)
	}
	// Output of the resumed run is appended to the first run's.
	out, _ := os.ReadFile(session.OutputPath(wt))
	if got := strings.Count(string(out), `"type":"result"`); got != 2 {
		t.Errorf("output has %d result lines, want 2: %q", got, out)
	}
}

func TestResumeWithoutSessionFails(t *testing.T) {
	wt := worktree(t)
	argsFile, _ := fakeClaude(t, []string{resultQuestion}, 0)
	if _, err := Run(context.Background(), Options{Worktree: wt, Mode: session.ModeResume}); err == nil {
		t.Fatal("want error")
	}
	if _, err := os.Stat(argsFile); err == nil {
		t.Error("claude ran")
	}
}

func TestFailuresAreRecorded(t *testing.T) {
	cases := map[string]struct {
		stdout []string
		exit   int
	}{
		"is_error":      {[]string{initLine, `{"type":"result","subtype":"success","is_error":true,"session_id":"sess-1"}`}, 0},
		"error subtype": {[]string{initLine, `{"type":"result","subtype":"error_max_turns","is_error":false,"session_id":"sess-1"}`}, 0},
		"no result":     {[]string{initLine, midLine}, 0},
		"no output":     {nil, 0},
		"bad result":    {[]string{initLine, `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"bogus"}}`}, 0},
		"nonzero exit":  {[]string{initLine, resultQuestion}, 3},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			wt := worktree(t)
			fakeClaude(t, c.stdout, c.exit)
			rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s"})
			if err != nil {
				t.Fatal(err)
			}
			if rec.State() != session.Failed || rec.Error() == "" || rec.Result() != nil {
				t.Errorf("record = %+v, want failed with an error", rec)
			}
			loaded, ok, err := session.Load(wt)
			if err != nil || !ok || !reflect.DeepEqual(loaded, rec) {
				t.Errorf("loaded = %+v, %v, %v", loaded, ok, err)
			}
			if len(c.stdout) > 0 && !strings.Contains(rec.SessionID(), "sess-1") {
				t.Errorf("session id = %q, want it kept for resume", rec.SessionID())
			}
		})
	}
}

func TestNonzeroExitMentionsStderr(t *testing.T) {
	wt := worktree(t)
	fakeClaude(t, nil, 2)
	rec, _ := Run(context.Background(), Options{Worktree: wt})
	if !strings.Contains(rec.Error(), "oops") {
		t.Errorf("error = %q, want stderr included", rec.Error())
	}
}

func TestRunningRecordBlocksSecondRun(t *testing.T) {
	wt := worktree(t)
	argsFile, _ := fakeClaude(t, []string{resultQuestion}, 0)
	running := mk(t)(session.NewRunning(os.Getpid(), "sess-1", session.OutputPath(wt)))
	if err := session.Save(wt, running); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []session.Mode{session.ModeFresh, session.ModeResume} {
		_, err := Run(context.Background(), Options{Worktree: wt, Mode: mode})
		if !errors.Is(err, ErrAlreadyRunning) {
			t.Errorf("mode=%v: err = %v, want ErrAlreadyRunning", mode, err)
		}
	}
	if _, err := os.Stat(argsFile); err == nil {
		t.Error("claude ran")
	}
	if got, _, _ := session.Load(wt); !reflect.DeepEqual(got, running) {
		t.Errorf("record changed: %+v", got)
	}
}

func TestMissingClaudeLeavesRecordAlone(t *testing.T) {
	wt := worktree(t)
	t.Setenv("PATH", t.TempDir())
	if _, err := Run(context.Background(), Options{Worktree: wt}); err == nil {
		t.Fatal("want error")
	}
	if _, ok, _ := session.Load(wt); ok {
		t.Error("a record was written")
	}
}

var testRepo = config.Repo{Owner: "o", Name: "r"}

func ghClient(t *testing.T, fake *githubtest.Server) *github.Client {
	t.Helper()
	c, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDashPromptIsDeliveredByTheRunner(t *testing.T) {
	wt := worktree(t)
	argsFile, _ := fakeClaude(t, []string{initLine, resultQuestion}, 0)
	if _, err := Run(context.Background(), Options{Worktree: wt, Prompt: "--foo bar", SystemPrompt: "s"}); err != nil {
		t.Fatal(err)
	}
	args := readArgs(t, argsFile)
	if n := len(args); n < 2 || args[n-2] != "stdin" || args[n-1] != "--foo bar" {
		t.Errorf("args = %q", args)
	}
}

// A prompt longer than one argument of a process may be (128 KiB on Linux)
// reaches claude whole, and no argument has the words of a prompt.
func TestLongPromptReachesClaudeAndIsNotInItsArguments(t *testing.T) {
	wt := worktree(t)
	argsFile, _ := fakeClaude(t, []string{initLine, resultQuestion}, 0)
	prompt := strings.Repeat("secret words ", 20000) + "end"
	o := Options{Worktree: wt, Prompt: prompt, SystemPrompt: "secret rules"}
	if rec, err := Run(context.Background(), o); err != nil || rec.State() != session.Written {
		t.Fatalf("Run = %+v, %v", rec, err)
	}
	if args := readArgs(t, argsFile); args[len(args)-1] != prompt {
		t.Error("claude did not read the whole prompt")
	}
	if args := Args(o, true, "sess-1"); strings.Contains(strings.Join(args, " "), "secret") {
		t.Errorf("Args = %q", args)
	}
	left, _ := filepath.Glob(filepath.Join(session.Dir(wt), "io-*"))
	if len(left) > 0 {
		t.Errorf("left behind: %q", left)
	}
}

// TestClaudeThatDoesNotExitAfterItsResultIsStopped: claude prints its result
// and then sleeps with a child that holds stdout. After the grace the runner
// goes on, the record is Written, and nothing is left running.
func TestClaudeThatDoesNotExitAfterItsResultIsStopped(t *testing.T) {
	oldR, oldK := resultGrace, killGrace
	resultGrace, killGrace = 300*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { resultGrace, killGrace = oldR, oldK })

	dir := t.TempDir()
	pidFile := filepath.Join(dir, "child.pid")
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\ntrap '' TERM\n(trap '' TERM; exec tail -f /dev/null) &\necho $! > '" + pidFile + "'\n" +
		"printf '%s\\n' '" + initLine + "'\nprintf '%s\\n' '" + resultDone + "'\ntail -f /dev/null\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	wt := worktree(t)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	done := make(chan error, 1)
	var rec session.Record
	go func() {
		var err error
		rec, err = Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("runner did not go on after the result")
	}
	if rec.State() != session.Written {
		t.Fatalf("state = %v, want Written", rec.State())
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
		time.Sleep(50 * time.Millisecond)
	}
	if syscall.Kill(pid, 0) == nil {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Error("the child of claude is still running")
	}
	out, _ := os.ReadFile(session.OutputPath(wt))
	if !strings.Contains(string(out), "mudi stopped it") {
		t.Errorf("output has no note about the stop: %s", out)
	}
}

// shortGraces makes the grace after a result short for the test.
func shortGraces(t *testing.T) {
	t.Helper()
	oldR, oldK := resultGrace, killGrace
	resultGrace, killGrace = 300*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { resultGrace, killGrace = oldR, oldK })
}

// runFakeClaude installs script as claude and runs the runner on a fresh
// worktree, failing the test if it does not return.
func runFakeClaude(t *testing.T, script string) (session.Record, error, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	wt := worktree(t)
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	type res struct {
		rec session.Record
		err error
	}
	done := make(chan res, 1)
	go func() {
		rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)})
		done <- res{rec, err}
	}()
	select {
	case r := <-done:
		out, _ := os.ReadFile(session.OutputPath(wt))
		return r.rec, r.err, string(out)
	case <-time.After(20 * time.Second):
		t.Fatal("runner did not go on after the result")
		return session.Record{}, nil, ""
	}
}

// TestRunnerGoesOnWhenADescendantOutsideTheGroupHoldsStdout: a child that left
// claude's process group (setsid) keeps stdout open after claude was stopped.
// The runner must not wait for it.
func TestRunnerGoesOnWhenADescendantOutsideTheGroupHoldsStdout(t *testing.T) {
	shortGraces(t)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\ntrap '' TERM\n" +
		"perl -e 'use POSIX; setsid(); $SIG{TERM}=\"IGNORE\"; open(F,\">\",$ARGV[0]); print F $$; close F; POSIX::pause()' '" + pidFile + "' &\n" +
		"while [ ! -s '" + pidFile + "' ]; do :; done\n" +
		"printf '%s\\n' '" + initLine + "'\nprintf '%s\\n' '" + resultDone + "'\ntail -f /dev/null\n"
	t.Cleanup(func() {
		if b, err := os.ReadFile(pidFile); err == nil {
			if pid, _ := strconv.Atoi(strings.TrimSpace(string(b))); pid > 0 {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	rec, err, out := runFakeClaude(t, script)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Written {
		t.Fatalf("state = %v, want Written", rec.State())
	}
	if !strings.Contains(out, "mudi stopped it") {
		t.Errorf("output has no note about the stop: %s", out)
	}
}

// TestClaudeThatFailsOnItsOwnAfterItsResultIsReported: claude ends with an
// error of its own when it is asked to stop, instead of being killed by the
// signal; that error is not dropped.
func TestClaudeThatFailsOnItsOwnAfterItsResultIsReported(t *testing.T) {
	shortGraces(t)
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\ntrap 'exit 3' TERM\n" +
		"printf '%s\\n' '" + initLine + "'\nprintf '%s\\n' '" + resultDone + "'\ntail -f /dev/null & wait $!\n"
	rec, err, out := runFakeClaude(t, script)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Failed || !strings.Contains(rec.Error(), "claude failed") {
		t.Fatalf("record = %v %q, want Failed with claude failed", rec.State(), rec.Error())
	}
	if strings.Contains(out, "mudi stopped it") {
		t.Errorf("a failure of claude's own was noted as a stop: %s", out)
	}
}

// reapPidFile kills the process whose pid the fake claude wrote to pidFile.
func reapPidFile(t *testing.T, pidFile string) {
	t.Cleanup(func() {
		if b, err := os.ReadFile(pidFile); err == nil {
			if pid, _ := strconv.Atoi(strings.TrimSpace(string(b))); pid > 0 {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
}

// TestClaudeThatExitsWithTheCodeOfSigtermAfterItsResultWasStopped: node exits
// 143 on SIGTERM instead of dying of the signal; that is still mudi's stop.
func TestClaudeThatExitsWithTheCodeOfSigtermAfterItsResultWasStopped(t *testing.T) {
	shortGraces(t)
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\ntrap 'exit 143' TERM\n" +
		"printf '%s\\n' '" + initLine + "'\nprintf '%s\\n' '" + resultDone + "'\ntail -f /dev/null & wait $!\n"
	rec, err, out := runFakeClaude(t, script)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Written {
		t.Fatalf("state = %v %q, want Written", rec.State(), rec.Error())
	}
	if !strings.Contains(out, "mudi stopped it") {
		t.Errorf("output has no note about the stop: %s", out)
	}
}

// TestRunnerGoesOnWhenADescendantOutsideTheGroupHoldsStderr: like the stdout
// case, for stderr.
func TestRunnerGoesOnWhenADescendantOutsideTheGroupHoldsStderr(t *testing.T) {
	shortGraces(t)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	reapPidFile(t, pidFile)
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\ntrap '' TERM\n" +
		"perl -e 'use POSIX; setsid(); $SIG{TERM}=\"IGNORE\"; open(F,\">\",$ARGV[0]); print F $$; close F; POSIX::pause()' '" + pidFile + "' >/dev/null &\n" +
		"while [ ! -s '" + pidFile + "' ]; do :; done\n" +
		"printf '%s\\n' '" + initLine + "'\nprintf '%s\\n' '" + resultDone + "'\ntail -f /dev/null\n"
	rec, err, out := runFakeClaude(t, script)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Written {
		t.Fatalf("state = %v %q, want Written", rec.State(), rec.Error())
	}
	if !strings.Contains(out, "mudi stopped it") {
		t.Errorf("output has no note about the stop: %s", out)
	}
}

func TestClaudeThatExitsOneBeforeItsResultFails(t *testing.T) {
	shortGraces(t)
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\nprintf '%s\\n' '" + initLine + "'\nexit 1\n"
	rec, err, _ := runFakeClaude(t, script)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Failed || !strings.Contains(rec.Error(), "claude failed") {
		t.Fatalf("record = %v %q, want Failed with claude failed", rec.State(), rec.Error())
	}
}

func TestClaudeThatExitsTwoRightAfterItsResultFails(t *testing.T) {
	shortGraces(t)
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\nprintf '%s\\n' '" + initLine + "'\nprintf '%s\\n' '" + resultDone + "'\nexit 2\n"
	rec, err, out := runFakeClaude(t, script)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Failed || !strings.Contains(rec.Error(), "claude failed") {
		t.Fatalf("record = %v %q, want Failed with claude failed", rec.State(), rec.Error())
	}
	if strings.Contains(out, "mudi stopped it") {
		t.Errorf("a failure of claude's own was noted as a stop: %s", out)
	}
}

// stderrHolder is the shell for a fake claude's child that leaves its process
// group (setsid) and keeps stderr open; its pid goes to pidFile.
func stderrHolder(pidFile string) string {
	return "perl -e 'use POSIX; setsid(); $SIG{TERM}=\"IGNORE\"; open(F,\">\",$ARGV[0]); print F $$; close F; POSIX::pause()' '" + pidFile + "' >/dev/null &\n" +
		"while [ ! -s '" + pidFile + "' ]; do :; done\n"
}

// TestClaudeThatExitsZeroByItselfWhileADescendantHoldsStderrIsDone: claude
// printed its result and ended with 0 before mudi stopped it; the child that
// holds stderr is no failure.
func TestClaudeThatExitsZeroByItselfWhileADescendantHoldsStderrIsDone(t *testing.T) {
	shortGraces(t)
	// Longer than cmd.WaitDelay, as the real grace is, so that mudi's stop
	// does not fire while Wait is still waiting for the child.
	resultGrace = 5 * time.Second
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	reapPidFile(t, pidFile)
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\n" + stderrHolder(pidFile) +
		"printf '%s\\n' '" + initLine + "'\nprintf '%s\\n' '" + resultDone + "'\nexit 0\n"
	rec, err, out := runFakeClaude(t, script)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Written {
		t.Fatalf("state = %v %q, want Written", rec.State(), rec.Error())
	}
	if strings.Contains(out, "mudi stopped it") {
		t.Errorf("an exit on its own was noted as a stop: %s", out)
	}
}

// TestClaudeThatExitsZeroOnSigtermWhileADescendantHoldsStderrIsDone: mudi
// stops claude after its result, claude ends with 0, and a child outside the
// group holds stderr (exec.ErrWaitDelay).
func TestClaudeThatExitsZeroOnSigtermWhileADescendantHoldsStderrIsDone(t *testing.T) {
	shortGraces(t)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	reapPidFile(t, pidFile)
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\ntrap 'exit 0' TERM\n" + stderrHolder(pidFile) +
		"printf '%s\\n' '" + initLine + "'\nprintf '%s\\n' '" + resultDone + "'\ntail -f /dev/null & wait $!\n"
	rec, err, out := runFakeClaude(t, script)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Written {
		t.Fatalf("state = %v %q, want Written", rec.State(), rec.Error())
	}
	if !strings.Contains(out, "mudi stopped it") {
		t.Errorf("output has no note about the stop: %s", out)
	}
}

// TestClaudeThatExitsZeroWithoutAResultWhileADescendantHoldsStderrFails: with
// no result line the same end is still a failure.
func TestClaudeThatExitsZeroWithoutAResultWhileADescendantHoldsStderrFails(t *testing.T) {
	shortGraces(t)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	reapPidFile(t, pidFile)
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\n" + stderrHolder(pidFile) +
		"printf '%s\\n' '" + initLine + "'\nexit 0\n"
	rec, err, _ := runFakeClaude(t, script)
	if err != nil {
		t.Fatal(err)
	}
	if rec.State() != session.Failed {
		t.Fatalf("state = %v, want Failed", rec.State())
	}
}

// TestRunnerHoldsItsLockForItsLifeOnly: a record names a pid that a process
// has (here the test's own), but the runner that wrote it is gone, as its free
// lock tells: the session is run again. While the new runner works the lock is
// held, and it is free again when the runner ends, even though a process that
// claude started lives on: that one must not hold the runner's lock.
func TestRunnerHoldsItsLockForItsLifeOnly(t *testing.T) {
	dir := t.TempDir()
	pidFile, seen, goOn := filepath.Join(dir, "child.pid"), filepath.Join(dir, "seen"), filepath.Join(dir, "go")
	if err := syscall.Mkfifo(goOn, 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\n" +
		"perl -e 'use POSIX; setsid(); open(F,\">\",$ARGV[0]); print F $$; close F; POSIX::pause()' '" + pidFile + "' </dev/null >/dev/null 2>&1 &\n" +
		"while [ ! -s '" + pidFile + "' ]; do :; done\n" +
		"printf '%s\\n' '" + initLine + "'\n: > '" + seen + "'\nread x < '" + goOn + "'\n" +
		"printf '%s\\n' '" + resultQuestion + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	reapPidFile(t, pidFile)

	wt := worktree(t)
	unlock, err := lockRun(wt)
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	stale := mk(t)(session.NewRunning(os.Getpid(), "sess-0", session.OutputPath(wt)))
	if err := session.Save(wt, stale); err != nil {
		t.Fatal(err)
	}
	busy := func() bool {
		t.Helper()
		// The record is one of a runner, whatever the runner wrote since.
		if err := session.Save(wt, stale); err != nil {
			t.Fatal(err)
		}
		rec, _, err := session.Load(wt)
		if err != nil {
			t.Fatal(err)
		}
		return rec.Busy()
	}
	if busy() {
		t.Fatal("a record whose runner let go of the lock is busy")
	}

	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	type res struct {
		rec session.Record
		err error
	}
	done := make(chan res, 1)
	go func() {
		rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Repo: testRepo, Issue: 7, GitHub: ghClient(t, fake)})
		done <- res{rec, err}
	}()
	// Opening the fifo for writing waits until claude reads it, which it does
	// after it printed its first line.
	w, err := os.OpenFile(goOn, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(seen); err != nil {
		t.Fatal(err)
	}
	// A second runner is tried only when the first is seen: one that is let
	// in would run claude too, and wait for the test for ever.
	if rec, _, err := session.Load(wt); err != nil || !rec.Busy() || rec.SessionID() == "sess-0" {
		t.Errorf("while the runner works: record = %+v, %v; want a busy record of the new run", rec, err)
	} else if _, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p"}); err != ErrAlreadyRunning {
		t.Errorf("a second runner: err = %v, want ErrAlreadyRunning", err)
	}
	if _, err := w.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	w.Close()
	r := <-done
	if r.err != nil || r.rec.State() != session.Written {
		t.Fatalf("Run = %+v, %v; want a written question", r.rec, r.err)
	}
	if b, err := os.ReadFile(pidFile); err != nil || len(b) == 0 {
		t.Fatalf("pid of claude's child: %q, %v", b, err)
	} else if pid, _ := strconv.Atoi(string(b)); !session.Alive(pid) {
		t.Fatal("claude's child is gone, so the test shows nothing")
	}
	if busy() {
		t.Error("the lock is held after the runner ended: a process claude started has it")
	}
}
