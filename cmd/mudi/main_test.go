package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
)

func TestVersion(t *testing.T) {
	old := versionStamp
	versionStamp = "1.2.3"
	t.Cleanup(func() { versionStamp = old })

	for _, arg := range []string{"version", "-version", "--version"} {
		var out, errOut bytes.Buffer
		if code := run([]string{arg}, &out, &errOut); code != 0 {
			t.Fatalf("%s: exit code = %d, want 0", arg, code)
		}
		if got := out.String(); got != "mudi 1.2.3\n" {
			t.Errorf("%s: stdout = %q", arg, got)
		}
	}
}

func TestOtherArgsFail(t *testing.T) {
	for _, args := range [][]string{nil, {"doctor"}, {"version", "x"}} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code == 0 {
			t.Errorf("%q: exit code = 0, want non-zero", args)
		}
		if out.Len() != 0 || errOut.Len() == 0 {
			t.Errorf("%q: want message on stderr only, got stdout=%q stderr=%q", args, out.String(), errOut.String())
		}
	}
}

func TestSessionSubcommand(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"session_id\":\"s1\",\"structured_output\":{\"status\":\"question\",\"question\":\"q?\"}}'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	wt := t.TempDir()

	var out, errOut bytes.Buffer
	args := []string{"__session", "-worktree", wt, "-prompt", "go", "-system-prompt", "sp"}
	if code := run(args, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	rec, ok, err := session.Load(wt)
	if err != nil || !ok || rec.State != session.Finished || rec.SessionID != "s1" {
		t.Fatalf("record = %+v, %v, %v", rec, ok, err)
	}
	if q, _ := rec.Result.(result.Question); q.Text != "q?" {
		t.Errorf("result = %+v", rec.Result)
	}

	// A record that says "running" blocks a second run.
	if err := session.Save(wt, session.Record{State: session.Running, PID: os.Getpid(), OutputFile: session.OutputPath(wt)}); err != nil {
		t.Fatal(err)
	}
	if code := run(args, &out, &errOut); code != 3 {
		t.Errorf("exit = %d, want 3", code)
	}
	if code := run([]string{"__session"}, &out, &errOut); code != 2 {
		t.Errorf("missing flags: exit = %d, want 2", code)
	}
}
