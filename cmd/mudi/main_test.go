package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/textsafe"
)

func TestVersion(t *testing.T) {
	old := versionStamp
	versionStamp = "1.2.3"
	t.Cleanup(func() { versionStamp = old })

	for _, arg := range []string{"version", "-version", "--version"} {
		var out, errOut bytes.Buffer
		if code := run([]string{arg}, nil, &out, &errOut); code != 0 {
			t.Fatalf("%s: exit code = %d, want 0", arg, code)
		}
		if got := out.String(); got != "mudi 1.2.3\n" {
			t.Errorf("%s: stdout = %q", arg, got)
		}
	}
}

func TestOtherArgsFail(t *testing.T) {
	for _, args := range [][]string{{"doctor"}, {"version", "x"}} {
		var out, errOut bytes.Buffer
		if code := run(args, nil, &out, &errOut); code == 0 {
			t.Errorf("%q: exit code = 0, want non-zero", args)
		}
		if out.Len() != 0 || errOut.Len() == 0 {
			t.Errorf("%q: want message on stderr only, got stdout=%q stderr=%q", args, out.String(), errOut.String())
		}
	}
}

func noGitHub() (runner.Publisher, error) { return nil, nil }

func TestSessionSubcommand(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"session_id\":\"s1\",\"structured_output\":{\"status\":\"question\",\"question\":\"q?\"}}'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	wt := t.TempDir()

	var out, errOut bytes.Buffer
	args := []string{"__session", "-worktree", wt, "-repo", "o/r", "-issue", "7"}
	if code := runWith(args, goInput(), &out, &errOut, noGitHub); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	rec, ok, err := session.Load(wt)
	if err != nil || !ok || rec.State() != session.Written || rec.SessionID() != "s1" {
		t.Fatalf("record = %+v, %v, %v", rec, ok, err)
	}
	if q, _ := rec.Result().(result.Question); q.Text != "q?" {
		t.Errorf("result = %+v", rec.Result())
	}

	// A record that says "running" blocks a second run, while its runner
	// holds the lock.
	unlock, err := session.LockRun(wt)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	running, err := session.NewRunning(os.Getpid(), "", session.OutputPath(wt))
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Save(wt, running); err != nil {
		t.Fatal(err)
	}
	if code := runWith(args, goInput(), &out, &errOut, noGitHub); code != 3 {
		t.Errorf("exit = %d, want 3", code)
	}
	if code := runWith([]string{"__session"}, goInput(), &out, &errOut, noGitHub); code != 2 {
		t.Errorf("missing flags: exit = %d, want 2", code)
	}
}

func TestSessionSubcommandWritesDoneToGitHub(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"session_id\":\"s1\",\"structured_output\":{\"status\":\"done\",\"outcome\":\"commented\",\"labels\":[\"mudi-done\"],\"comment\":\"all good\"}}'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	wt := t.TempDir()
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	newGitHub := func() (runner.Publisher, error) {
		return github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	}
	args := []string{"__session", "-worktree", wt, "-repo", "o/r", "-issue", "7"}
	var out, errOut bytes.Buffer
	if code := runWith(args, goInput(), &out, &errOut, newGitHub); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if got := fake.Labels(7); len(got) != 1 || got[0] != "mudi-done" {
		t.Errorf("labels = %q", got)
	}
	if got := fake.Comments(7); len(got) != 1 || !strings.HasPrefix(got[0], "all good") {
		t.Errorf("comments = %q", got)
	}
	if rec, _, _ := session.Load(wt); rec.State() != session.Written {
		t.Errorf("record = %+v", rec)
	}
	// Commented puts the issue in review (through launch.FromRecord).
	if got := fake.Status(7); got != "In review" {
		t.Errorf("status = %q, want In review", got)
	}

	// A write that fails is a failed run, and the record keeps the result.
	wt2 := t.TempDir()
	fake.FailNext("POST", "/issues/7/labels", 500)
	args[2] = wt2
	if code := runWith(args, goInput(), &out, &errOut, newGitHub); code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	if rec, _, _ := session.Load(wt2); rec.State() != session.Finished || rec.Error() == "" {
		t.Errorf("record = %+v, want finished with an error", rec)
	}
}

func TestSessionSubcommandCreatesSubIssuesWithTheFlags(t *testing.T) {
	bin := t.TempDir()
	// The first call proposes a sub-issue; the resumed one is done.
	script := "#!/bin/sh\nif [ -e '" + filepath.Join(bin, "once") + "' ]; then\n" +
		"printf '%s\\n' '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"session_id\":\"s1\",\"structured_output\":{\"status\":\"done\",\"outcome\":\"commented\",\"labels\":[],\"comment\":\"ok\"}}'\n" +
		"else\n: > '" + filepath.Join(bin, "once") + "'\n" +
		"printf '%s\\n' '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"session_id\":\"s1\",\"structured_output\":{\"status\":\"sub_issues\",\"sub_issues\":[{\"title\":\"child\",\"body\":\"b\"}]}}'\nfi\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	newGitHub := func() (runner.Publisher, error) {
		return github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
	}
	fake.SetAssignable(githubtest.Login, "octocat")
	args := []string{"__session", "-worktree", t.TempDir(), "-repo", "o/r", "-issue", "7",
		"-sub-issue-label", "from-mudi", "-sub-issue-label", "-odd", "-sub-issue-assignee", "@me", "-sub-issue-assignee", "octocat"}
	var out, errOut bytes.Buffer
	if code := runWith(args, goInput(), &out, &errOut, newGitHub); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	created := fake.Created()
	if len(created) != 1 {
		t.Fatalf("created = %+v", created)
	}
	if labels, assignees := fake.CreatedWith(created[0].Number); strings.Join(labels, ",") != "from-mudi,-odd" || strings.Join(assignees, ",") != githubtest.Login+",octocat" {
		t.Errorf("labels = %q, assignees = %q", labels, assignees)
	}
}

func TestSessionSubcommandRejectsABadRepo(t *testing.T) {
	var out, errOut bytes.Buffer
	args := []string{"__session", "-worktree", t.TempDir(), "-repo", "nope", "-issue", "1"}
	if code := runWith(args, goInput(), &out, &errOut, noGitHub); code != 2 {
		t.Errorf("exit = %d, want 2", code)
	}
}

func TestSessionFailureIsPrintedWithoutControlCharacters(t *testing.T) {
	bin := t.TempDir()
	// claude fails, and its stderr (which ends up in the record's error)
	// holds an escape sequence and a direction-changing character.
	script := "#!/bin/sh\nprintf 'bad\\033[31mred\\342\\200\\256x\\nline2\\n' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	wt := t.TempDir()
	var out, errOut bytes.Buffer
	args := []string{"__session", "-worktree", wt, "-repo", "o/r", "-issue", "7"}
	if code := runWith(args, goInput(), &out, &errOut, noGitHub); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	got := errOut.String()
	for _, r := range got {
		if r != '\n' && r != '\t' && textsafe.IsUnsafe(r) {
			t.Errorf("stderr holds %U: %q", r, got)
		}
	}
	if !strings.Contains(got, "session failed: ") || !strings.Contains(got, "red") {
		t.Errorf("stderr = %q", got)
	}
	// The record keeps the text as claude printed it; only the output is cleaned.
	if rec, _, _ := session.Load(wt); !strings.Contains(rec.Error(), "bad") {
		t.Errorf("record error = %q", rec.Error())
	}
}

func TestAnswerNeedsResume(t *testing.T) {
	var out, errOut bytes.Buffer
	args := []string{"__session", "-worktree", t.TempDir(), "-repo", "o/r", "-issue", "7", "-answer"}
	if code := runWith(args, goInput(), &out, &errOut, noGitHub); code != 2 {
		t.Errorf("exit = %d, want 2", code)
	}
}

// TestSessionRunnerWritesWithTheNewTokenAfterTheOldOneExpires runs a session
// whose GitHub token expired while claude worked: the result is written with
// the token gh gives now.
func TestSessionRunnerWritesWithTheNewTokenAfterTheOldOneExpires(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"session_id\":\"s1\",\"structured_output\":{\"status\":\"done\",\"outcome\":\"commented\",\"labels\":[\"mudi-done\"],\"comment\":\"all good\"}}'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 7})
	// The runner made its client with the old token; by the time it writes,
	// GitHub accepts only the new one, which gh gives from now on.
	var mu sync.Mutex
	token := "old-token"
	newGitHub := sessionGitHub(github.Options{Host: "github.com", Transport: fake.Transport(), Tokens: func(string) (string, string) {
		mu.Lock()
		defer mu.Unlock()
		return token, "keyring"
	}})
	wt := t.TempDir()
	args := []string{"__session", "-worktree", wt, "-repo", "o/r", "-issue", "7"}
	var out, errOut bytes.Buffer
	gh := func() (runner.Publisher, error) {
		p, err := newGitHub()
		mu.Lock()
		token = "new-token"
		mu.Unlock()
		fake.AcceptOnlyToken("new-token")
		return p, err
	}
	if code := runWith(args, goInput(), &out, &errOut, gh); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if got := fake.Labels(7); len(got) != 1 || got[0] != "mudi-done" {
		t.Errorf("labels = %q", got)
	}
	if got := fake.Comments(7); len(got) != 1 || !strings.HasPrefix(got[0], "all good") {
		t.Errorf("comments = %q", got)
	}
	if rec, _, _ := session.Load(wt); rec.State() != session.Written {
		t.Errorf("record = %+v", rec)
	}
	if a := fake.Authorizations(); a[len(a)-1] != "token new-token" {
		t.Errorf("Authorizations = %q, want the last write to use the new token", a)
	}
}

// goInput is the standard input of a runner that is to say "go".
func goInput() io.Reader { return strings.NewReader(`{"prompt":"go","system_prompt":"sp"}`) }
