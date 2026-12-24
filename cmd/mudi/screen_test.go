package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/yagihash/mudi/internal/actions"
	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/workspace"
)

func TestNoArgsOpensTheScreen(t *testing.T) {
	var shown tea.Model
	old := screenDepsFor
	screenDepsFor = func() (screenDeps, error) {
		d, _ := fakeDeps(t, "repo = \"o/r\"\n")
		d.Show = func(m tea.Model) error { shown = m; return nil }
		return d, nil
	}
	t.Cleanup(func() { screenDepsFor = old })
	var out, errOut bytes.Buffer
	if code := run(nil, nil, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if shown == nil || out.Len() != 0 || errOut.Len() != 0 {
		t.Errorf("shown = %v, stdout = %q, stderr = %q", shown, out.String(), errOut.String())
	}
}

// fakeDeps gives runScreen a temp dir that is not a clone, a config file with
// the given text, a data dir, and a fake GitHub holding issue 1 of o/r.
func fakeDeps(t *testing.T, config string) (screenDeps, *githubtest.Server) {
	t.Helper()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfg, []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, Title: "first issue", URL: "https://github.com/o/r/issues/1"})
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return screenDeps{
		Dir: dir, ConfigPath: cfg, DataDir: data, Host: "github.com",
		NewClient: func() (*github.Client, error) {
			return github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
		},
		Show: func(tea.Model) error { t.Error("the screen was opened"); return nil },
	}, fake
}

// gh's default host can be another GitHub than github.com: GH_HOST, or the
// one host gh is logged in to. The management repository is on github.com all
// the same, so a mudi started by the user names the issue there.
func TestFirstInstructionNamesGitHubComWhateverGHsDefaultHostIs(t *testing.T) {
	t.Setenv("GH_HOST", "ghe.example.com")
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // the data dir is not used, only found
	d, err := realScreenDeps()
	if err != nil {
		t.Fatal(err)
	}
	a := actions.Actions{Queue: launch.Queue{Repo: config.Repo{Owner: "o", Name: "r"}}, Host: d.Host}
	if got, want := a.Instruction(1), "Handle issue https://github.com/o/r/issues/1."; got != want {
		t.Errorf("first instruction = %q, want %q", got, want)
	}
}

func TestScreenStartErrorsGoToStderrWithoutOpeningTheScreen(t *testing.T) {
	cases := map[string]struct {
		config     string
		promptFile *string // written next to the config when set
		client     error
		want       string
	}{
		"bad config":          {config: "max_sessions = 0\n", want: "max_sessions"},
		"no repo":             {config: "", want: "no target repository"},
		"empty system prompt": {config: "repo = \"o/r\"\n", promptFile: new(string), want: "system-prompt.md is empty"},
		"no gh login":         {config: "repo = \"o/r\"\n", client: errors.New("authentication token not found\x1b[31m"), want: "authentication token not found"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			d, _ := fakeDeps(t, c.config)
			if c.promptFile != nil {
				if err := os.WriteFile(filepath.Join(filepath.Dir(d.ConfigPath), "system-prompt.md"), []byte(*c.promptFile), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if c.client != nil {
				d.NewClient = func() (*github.Client, error) { return nil, c.client }
			}
			var errOut bytes.Buffer
			if code := runScreen(&errOut, d); code != 1 {
				t.Errorf("exit = %d, want 1", code)
			}
			if got := errOut.String(); !strings.Contains(got, c.want) || strings.Contains(got, "\x1b") {
				t.Errorf("stderr = %q, want %q without control characters", got, c.want)
			}
		})
	}
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")

// pump runs the screen like the Bubble Tea runtime, one command at a time,
// until its view holds every one of want.
type pump struct {
	t       *testing.T
	m       tea.Model
	pending []tea.Cmd
}

func (p *pump) send(msg tea.Msg) {
	if b, ok := msg.(tea.BatchMsg); ok { // the runtime runs the commands of a batch itself
		p.pending = append(p.pending, b...)
		return
	}
	next, cmd := p.m.Update(msg)
	p.m = next
	p.pending = append(p.pending, cmd)
}

func (p *pump) until(want ...string) string {
	p.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		v := ansi.ReplaceAllString(p.m.View().Content, "")
		ok := true
		for _, w := range want {
			ok = ok && strings.Contains(v, w)
		}
		if ok {
			return v
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("the screen never showed %q:\n%s", want, v)
		}
		if len(p.pending) == 0 {
			time.Sleep(5 * time.Millisecond)
			continue
		}
		cmd := p.pending[0]
		p.pending = p.pending[1:]
		if cmd != nil {
			if msg := cmd(); msg != nil {
				p.send(msg)
			}
		}
	}
}

// TestScreenRunsAnIssueEndToEnd opens the real screen on a fake GitHub and a
// fake claude, starts the issue, answers its question and sees it Done. The
// screens it shows are logged (go test -v).
func TestScreenRunsAnIssueEndToEnd(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "mudi")
	if out, err := exec.Command("go", "build", "-o", exe, "github.com/yagihash/mudi/cmd/mudi").CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	// a line break inside an argument is written as \n, so a test can tell it from a space
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\n{ printf 'call'; printf ' %s' \"$@\" | awk '{ printf \"%s%s\", sep, $0; sep = \"\\\\n\" } END { print \"\" }'; } >> '" + calls + "'\ncat '" + filepath.Join(bin, "out") + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	out := func(line string) {
		if err := os.WriteFile(filepath.Join(bin, "out"), []byte(line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out(`{"type":"result","subtype":"success","is_error":false,"session_id":"s1","structured_output":{"status":"question","question":"A or B?"}}`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	githubtest.Unreachable(t)              // the runner's own GitHub: its result writes nothing
	t.Setenv("GH_HOST", "ghe.example.com") // gh's default host is another GitHub: the runner does not go by it

	d, fake := fakeDeps(t, "repo = \"o/r\"\nmodel = \"m-x\"\nmax_sessions = 2\n")
	if err := os.WriteFile(filepath.Join(filepath.Dir(d.ConfigPath), "system-prompt.md"), []byte("USERS-PROMPT"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.Exe = exe
	d.Show = func(m tea.Model) error {
		p := &pump{t: t, m: m, pending: []tea.Cmd{m.Init()}}
		t.Logf("start:\n%s", p.until("Not started 1", "first issue"))
		p.send(tea.KeyPressMsg{Code: tea.KeyEnter})
		t.Logf("start screen:\n%s", p.until("Start", "How should Claude handle it?", "enter start  shift+enter new line"))
		for _, r := range "keep it small" {
			p.send(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
		p.send(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
		for _, r := range "no new deps" {
			p.send(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
		t.Logf("typed:\n%s", p.until("▎keep it small", "▎no new deps"))
		p.send(tea.KeyPressMsg{Code: tea.KeyEnter})
		t.Logf("started:\n%s", p.until("Started a session for #1.", "1 needs input"))
		p.send(tea.KeyPressMsg{Code: tea.KeyEnter})
		for _, r := range "B" {
			p.send(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
		p.send(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
		p.send(tea.KeyPressMsg{Code: 'C', Text: "C"})
		t.Logf("typing:\n%s", p.until("Claude asks", "▎B", "▎C"))
		out(`{"type":"result","subtype":"success","is_error":false,"session_id":"s1","structured_output":{"status":"done","outcome":"commented"}}`)
		p.send(tea.KeyPressMsg{Code: tea.KeyEnter})
		t.Logf("done:\n%s", p.until("Sent the answer for #1.", "Done 1"))
		return nil
	}
	var errOut bytes.Buffer
	if code := runScreen(&errOut, d); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	b, _ := os.ReadFile(calls)
	got := string(b)
	for _, want := range []string{"--model m-x", "system USERS-PROMPT", "Handle issue https://github.com/o/r/issues/1.", `keep it small\nno new deps`, `--resume s1 stdin B\nC`} {
		if !strings.Contains(got, want) {
			t.Errorf("claude calls lack %q:\n%s", want, got)
		}
	}
	if _, err := os.Stat(filepath.Join(d.DataDir, "worktrees", "o", "r", "issue-1")); err == nil {
		t.Error("the worktree of the Done issue is still there")
	}
	if n := len(fake.Searches()); n != 2 {
		t.Errorf("GitHub was searched %d times, want 2 (reads reuse it; the sweep of the Done issue needed one fresh read)", n)
	}
}

// planScreen opens the real screen on a fake GitHub with issue 1 of o/r, whose
// session stopped with a plan, and a fake claude that prints claudeOut. It runs
// steps on the screen and returns the data dir, the fake GitHub and the calls
// of claude.
func planScreen(t *testing.T, claudeOut string, steps func(p *pump, d screenDeps)) (screenDeps, *githubtest.Server, string) {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "mudi")
	if out, err := exec.Command("go", "build", "-o", exe, "github.com/yagihash/mudi/cmd/mudi").CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	script := "#!/bin/sh\nset -- system \"$(cat .mudi/system-prompt.md)\" \"$@\" stdin \"$(cat)\"\n{ printf 'call'; printf ' %s' \"$@\" | tr '\\n' ' '; echo; } >> '" + calls + "'\ncat '" + filepath.Join(bin, "out") + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "out"), []byte(claudeOut+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	githubtest.Unreachable(t)

	d, fake := fakeDeps(t, "repo = \"o/r\"\nmax_sessions = 2\n")
	d.Exe = exe
	wt := workspace.WorktreePath(d.DataDir, config.Repo{Owner: "o", Name: "r"}, 1)
	if err := os.MkdirAll(session.Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	rec, err := session.NewWritten("s1", session.OutputPath(wt), result.Question{Text: "# Plan\n\n1. change repo a\n2. change repo b", Plan: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Save(wt, rec); err != nil {
		t.Fatal(err)
	}
	d.Show = func(m tea.Model) error {
		p := &pump{t: t, m: m, pending: []tea.Cmd{m.Init()}}
		t.Logf("list:\n%s", p.until("In progress 1", "needs input", "enter review plan"))
		p.send(tea.KeyPressMsg{Code: tea.KeyEnter})
		t.Logf("plan screen:\n%s", p.until("Plan", "change repo b", "a approve  x reject  enter request changes  pgup/pgdn scroll  esc back"))
		steps(p, d)
		return nil
	}
	var errOut bytes.Buffer
	if code := runScreen(&errOut, d); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	b, _ := os.ReadFile(calls)
	return d, fake, string(b)
}

func TestScreenRejectsAPlanEndToEnd(t *testing.T) {
	d, fake, calls := planScreen(t, `{}`, func(p *pump, d screenDeps) {
		p.send(tea.KeyPressMsg{Code: 'x', Text: "x"})
		t.Logf("rejected:\n%s", p.until("Rejected the plan for #1.", "In progress 1"))
		p.send(tea.KeyPressMsg{Code: 'r', Text: "r"})
		t.Logf("reloaded:\n%s", p.until("Done 1", "Rejected"))
	})
	if calls != "" {
		t.Errorf("claude ran for a reject:\n%s", calls)
	}
	if _, err := os.Stat(filepath.Join(d.DataDir, "worktrees", "o", "r", "issue-1")); err == nil {
		t.Error("the worktree of the rejected issue is still there")
	}
	if c, l := fake.Comments(1), fake.Labels(1); len(c) != 0 || len(l) != 0 {
		t.Errorf("GitHub was written to: comments %q, labels %q", c, l)
	}
}

func TestScreenApprovesAPlanEndToEnd(t *testing.T) {
	_, _, calls := planScreen(t, `{"type":"result","subtype":"success","is_error":false,"session_id":"s1","structured_output":{"status":"done","outcome":"commented"}}`,
		func(p *pump, d screenDeps) {
			p.send(tea.KeyPressMsg{Code: 'a', Text: "a"})
			t.Logf("approved:\n%s", p.until("Approved the plan for #1."))
			p.send(tea.KeyPressMsg{Code: 'r', Text: "r"})
			t.Logf("reloaded:\n%s", p.until("Done 1", "Commented"))
		})
	if !strings.Contains(calls, "--resume s1 stdin "+launch.ApprovalPrompt) {
		t.Errorf("claude calls:\n%s", calls)
	}
}

// TestScreenReadsWithTheNewTokenAfterTheOldOneExpires opens the screen on a
// fake GitHub, expires the token it started with, and reloads: the list is
// read again with the token gh gives now, without a restart.
func TestScreenReadsWithTheNewTokenAfterTheOldOneExpires(t *testing.T) {
	d, fake := fakeDeps(t, "repo = \"o/r\"\nmax_sessions = 2\n")
	var mu sync.Mutex
	token := "old-token"
	d.NewClient = screenClient(github.Options{Host: "github.com", Transport: fake.Transport(), Tokens: func(string) (string, string) {
		mu.Lock()
		defer mu.Unlock()
		return token, "keyring"
	}})
	d.Show = func(m tea.Model) error {
		p := &pump{t: t, m: m, pending: []tea.Cmd{m.Init()}}
		p.until("first issue")
		// gh renews its token; the old one stops working.
		mu.Lock()
		token = "new-token"
		mu.Unlock()
		fake.AcceptOnlyToken("new-token")
		fake.SetIssues(githubtest.Issue{Number: 2, Title: "second issue", URL: "https://github.com/o/r/issues/2"})
		p.send(tea.KeyPressMsg{Code: 'r', Text: "r"})
		got := p.until("second issue")
		if strings.Contains(got, "token") {
			t.Errorf("the screen shows a token or an error about one:\n%s", got)
		}
		return nil
	}
	var errOut bytes.Buffer
	if code := runScreen(&errOut, d); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if a := fake.Authorizations(); len(a) < 3 || a[len(a)-1] != "token new-token" {
		t.Errorf("Authorizations = %q, want the last read to use the new token", a)
	}
}
