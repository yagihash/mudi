package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
)

// TestScreenDraftsAnIssueEndToEnd opens the real screen on a fake GitHub and a
// fake claude: a request, a question, quitting and opening mudi again, the
// answer, a change, and the issue.
func TestScreenDraftsAnIssueEndToEnd(t *testing.T) {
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
	out := func(output string) {
		line := `{"type":"result","subtype":"success","is_error":false,"session_id":"s1","structured_output":` + output + "}\n"
		if err := os.WriteFile(filepath.Join(bin, "out"), []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	d, fake := fakeDeps(t, "repo = \"o/r\"\nmodel = \"m-x\"\nissue_labels = [\"ready\"]\n")
	d.Exe = exe
	if err := os.WriteFile(filepath.Join(filepath.Dir(d.ConfigPath), "draft-prompt.md"), []byte("DRAFT-PROMPT"), 0o644); err != nil {
		t.Fatal(err)
	}
	show := func(steps func(p *pump)) {
		t.Helper()
		d.Show = func(m tea.Model) error {
			steps(&pump{t: t, m: m, pending: []tea.Cmd{m.Init()}})
			return nil
		}
		var errOut bytes.Buffer
		if code := runScreen(&errOut, d); code != 0 {
			t.Fatalf("exit %d: %s", code, errOut.String())
		}
	}
	key := func(p *pump, s string) {
		for _, r := range s {
			p.send(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	}
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}

	out(`{"status":"question","question":"A or B?"}`)
	show(func(p *pump) {
		p.until("first issue")
		key(p, "n")
		t.Logf("request:\n%s", p.until("What do you want done?"))
		key(p, "do it")
		p.send(enter)
		t.Logf("sent:\n%s", p.until("draft: question"))
	})
	out(`{"status":"draft","title":"the title","body":"the body","assumptions":["assumed"]}`)
	show(func(p *pump) {
		p.until("draft: question") // a new mudi finds it
		key(p, "n")
		t.Logf("question:\n%s", p.until("Claude asks", "A or B?"))
		key(p, "B")
		p.send(enter)
		p.until("draft: ready")
		key(p, "n")
		t.Logf("draft:\n%s", p.until("the title", "assumed", "the body"))
		p.send(enter)
		key(p, "shorter")
		p.send(enter)
		p.until("Asked for changes to the draft.", "draft: ready")
		if n := len(fake.Created()); n != 0 {
			t.Errorf("%d issues before a", n)
		}
		key(p, "n")
		p.until("a create")
		key(p, "a")
		t.Logf("created:\n%s", p.until("Created issue #2.", "n new issue"))
	})
	if l, a := fake.CreatedWith(2); len(l) != 1 || l[0] != "ready" || len(a) != 1 || a[0] != githubtest.Login {
		t.Errorf("labels = %q, assignees = %q", l, a)
	}
	b, _ := os.ReadFile(calls)
	for _, want := range []string{"--model m-x", "system DRAFT-PROMPT", "do it", "--resume s1 stdin B", exe} {
		if !strings.Contains(string(b), want) {
			t.Errorf("claude calls lack %q:\n%s", want, b)
		}
	}
	if n := strings.Count(string(b), "call "); n != 3 {
		t.Errorf("claude ran %d times, want 3 (no session for the new issue)", n)
	}
}

func TestEmptyDraftPromptIsAnError(t *testing.T) {
	d, _ := fakeDeps(t, "repo = \"o/r\"\n")
	if err := os.WriteFile(filepath.Join(filepath.Dir(d.ConfigPath), "draft-prompt.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var errOut bytes.Buffer
	if code := runScreen(&errOut, d); code != 1 || !strings.Contains(errOut.String(), "draft-prompt.md is empty") {
		t.Errorf("exit %d: %s", code, errOut.String())
	}
}

func TestReadServerReadsGitHub(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetRawREST("GET", "/repos/o/r/issues/1", `{"number":1,"title":"hello"}`)
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"github_get","arguments":{"path":"repos/o/r/issues/1"}}}` + "\n")
	var stdout, stderr bytes.Buffer
	if code := runRead(in, &stdout, &stderr, github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()}); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `hello`) {
		t.Errorf("answer = %s", stdout.String())
	}
}

func TestDraftCommandNeedsItsFlags(t *testing.T) {
	for _, args := range [][]string{{}, {"-dir", "d", "-answer"}, {"-nope"}} {
		if code := runDraft(args, goInput(), new(bytes.Buffer)); code != 2 {
			t.Errorf("runDraft(%q) = %d, want 2", args, code)
		}
	}
	for _, in := range []string{"", "{}", "go"} {
		if code := runDraft([]string{"-dir", "d"}, strings.NewReader(in), new(bytes.Buffer)); code != 2 {
			t.Errorf("runDraft with the standard input %q = %d, want 2", in, code)
		}
	}
}
