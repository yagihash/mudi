package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/yagihash/mudi/internal/session"
)

func FuzzCheckSessionID(f *testing.F) {
	for _, s := range []string{
		"sess-1", "", "-rf", "--resume", "a\x1b[31m", "a\nb", "a\tb", "a\u202eb", "a\u2066b",
		"a\u200fb", "a\u061cb", strings.Repeat("a", maxSessionIDLen+1), "\xff", "a\x00",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, id string) {
		if checkSessionID(id) != nil {
			return
		}
		if id == "" || len(id) > maxSessionIDLen || id[0] == '-' || !utf8.ValidString(id) {
			t.Fatalf("accepted %q", id)
		}
		for _, r := range id {
			if unicode.IsControl(r) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) || r == 0x200E || r == 0x200F || r == 0x061C {
				t.Fatalf("accepted %q holding %U", id, r)
			}
		}
	})
}

func TestUnusableSessionIDFails(t *testing.T) {
	for name, id := range map[string]string{
		"dash":    `-rf`,
		"control": `a\u001bb`,
		"bidi":    `a\u202eb`,
		"long":    strings.Repeat("a", maxSessionIDLen+1),
	} {
		t.Run(name, func(t *testing.T) {
			wt := worktree(t)
			line := `{"type":"system","subtype":"init","session_id":"` + id + `"}`
			fakeClaude(t, []string{line, resultQuestion}, 0)
			rec, err := Run(context.Background(), Options{Worktree: wt})
			if err != nil {
				t.Fatal(err)
			}
			if rec.State() != session.Failed || rec.SessionID() != "" || rec.Result() != nil || !strings.Contains(rec.Error(), "session_id") {
				t.Errorf("record = %+v, want failed without a session id", rec)
			}
			if loaded, _, _ := session.Load(wt); loaded.SessionID() != "" || loaded.State() != session.Failed {
				t.Errorf("loaded = %+v", loaded)
			}
		})
	}
}

func TestStderrIsCleanedInError(t *testing.T) {
	wt := worktree(t)
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf 'bad\\033[31m\\342\\200\\256txt\\r\\nline\\ttab\\n' >&2\nexit 2\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	rec, err := Run(context.Background(), Options{Worktree: wt})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.Error(), "bad[31mtxt\nline\ttab") {
		t.Errorf("error = %q", rec.Error())
	}
	for _, r := range rec.Error() {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || r == 0x202e) {
			t.Errorf("error keeps %U: %q", r, rec.Error())
		}
	}
}
