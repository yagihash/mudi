package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/session"
)

// lostLine is the result line claude 2.1 prints, with exit code 1, when it is
// asked to resume a session it has no conversation of; lostStderr is what it
// writes to stderr then.
const (
	lostLine   = `{"type":"result","subtype":"error_during_execution","duration_ms":0,"is_error":true,"num_turns":0,"session_id":"sess-1","errors":["No conversation found with session ID: sess-1"]}`
	lostStderr = "No conversation found with session ID: sess-1"
)

// claudeThatLostIt installs a claude that answers a first run with first and
// every later one as a claude that has no conversation to resume.
func claudeThatLostIt(t *testing.T, first, stdout, stderr string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ncd '" + dir + "'\nif [ ! -e ran ]; then : > ran; printf '%s\\n' '" + first + "'; exit 0; fi\n"
	if stdout != "" {
		script += "printf '%s\\n' '" + stdout + "'\n"
	}
	script += "echo '" + stderr + "' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// claude keeps a conversation for a limited time. A session that is resumed
// after that fails, and resuming it again would fail the same way for ever. So
// the record of that failure has no session id: a retry of it starts over.
func TestResumeOfALostConversationLeavesNothingToResume(t *testing.T) {
	for name, c := range map[string]struct{ stdout, stderr string }{
		"said on stderr and in the result line": {lostLine, lostStderr},
		"said on stderr only":                   {"", lostStderr},
		"said in the result line only":          {lostLine, "exit"},
	} {
		for kind, mode := range map[string]session.Mode{"a resume": session.ModeResume, "an answer": session.ModeAnswer} {
			t.Run(kind+", "+name, func(t *testing.T) {
				wt := worktree(t)
				claudeThatLostIt(t, resultQuestion, c.stdout, c.stderr)
				if rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s"}); err != nil || rec.SessionID() != "sess-1" {
					t.Fatalf("first run: %+v, %v", rec, err)
				}
				rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "this one", SystemPrompt: "s", Mode: mode})
				if err != nil {
					t.Fatal(err)
				}
				if rec.State() != session.Failed || rec.SessionID() != "" || rec.Answer().Seq() != 0 {
					t.Fatalf("record = %v, session %q, answer %d; want failed with no session and no answer", rec.State(), rec.SessionID(), rec.Answer().Seq())
				}
				if !strings.Contains(rec.Error(), "starts over") {
					t.Errorf("error = %q", rec.Error())
				}
				saved, ok, err := session.Load(wt)
				if err != nil || !ok || saved.State() != session.Failed || saved.SessionID() != "" {
					t.Errorf("saved record = %+v, %v, %v", saved, ok, err)
				}
				// What a retry does with it: a new session.
				if m, err := session.RetryMode(saved, ok, session.ModeFresh); err != nil || m != session.ModeFresh {
					t.Errorf("retry mode = %+v, %v; want a fresh start", m, err)
				}
			})
		}
	}
}

// Any other failure of a resumed run keeps the session id: the conversation
// is there, and a retry continues it.
func TestResumeThatFailsOtherwiseKeepsTheSession(t *testing.T) {
	wt := worktree(t)
	claudeThatLostIt(t, resultQuestion, "", "API Error: 529 overloaded")
	if _, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s"}); err != nil {
		t.Fatal(err)
	}
	rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s", Mode: session.ModeResume})
	if err != nil || rec.State() != session.Failed || rec.SessionID() != "sess-1" {
		t.Fatalf("record = %v, session %q, %v; want failed with the session kept", rec.State(), rec.SessionID(), err)
	}
}

// A first run has no conversation to lose: the words alone do not drop
// anything.
func TestLostConversationIsOnlyForAResume(t *testing.T) {
	wt := worktree(t)
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' '" + initLine + "'\necho '" + lostStderr + "' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	rec, err := Run(context.Background(), Options{Worktree: wt, Prompt: "p", SystemPrompt: "s"})
	if err != nil || rec.State() != session.Failed || rec.SessionID() != "sess-1" || !strings.Contains(rec.Error(), "claude failed") {
		t.Fatalf("record = %v, session %q, %q, %v", rec.State(), rec.SessionID(), rec.Error(), err)
	}
}
