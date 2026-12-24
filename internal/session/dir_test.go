package session

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/yagihash/mudi/internal/result"
)

// openUmask makes the test create files as a user whose umask lets others
// read them, which is the usual one: the modes then come from mudi alone.
func openUmask(t *testing.T) {
	t.Helper()
	old := syscall.Umask(0o022)
	t.Cleanup(func() { syscall.Umask(old) })
}

func perm(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func TestMakeDirIsForTheUserAlone(t *testing.T) {
	openUmask(t)
	wt := filepath.Join(t.TempDir(), "worktrees", "issue-1")
	for i := 0; i < 2; i++ { // the second time it is there
		if err := MakeDir(wt); err != nil {
			t.Fatal(err)
		}
		if got := perm(t, Dir(wt)); got != 0o700 {
			t.Errorf("the directory is %o, want 700", got)
		}
	}
	// The worktree is the session's to fill, and is made as any directory.
	if got := perm(t, wt); got != 0o755 {
		t.Errorf("the worktree is %o, want 755", got)
	}
}

func TestMakeDirClosesADirectoryAnEarlierMudiLeftOpen(t *testing.T) {
	openUmask(t)
	wt := t.TempDir()
	if err := os.Mkdir(Dir(wt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(OutputPath(wt), []byte("kept\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MakeDir(wt); err != nil {
		t.Fatal(err)
	}
	if got := perm(t, Dir(wt)); got != 0o700 {
		t.Errorf("the directory is %o, want 700", got)
	}
	if b, err := os.ReadFile(OutputPath(wt)); err != nil || string(b) != "kept\n" {
		t.Errorf("the output file = %q, %v", b, err)
	}
}

func TestMakeDirRefusesAFileInItsPlace(t *testing.T) {
	wt := t.TempDir()
	if err := os.WriteFile(Dir(wt), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MakeDir(wt); err == nil {
		t.Error("no error for a file where the directory goes")
	}
}

// Whatever writes into the directory makes it, and its files, for the user
// alone.
func TestRecordsAreForTheUserAlone(t *testing.T) {
	openUmask(t)
	writers := map[string]func(wt string) error{
		"Save": func(wt string) error {
			return Save(wt, Record{state: Written, sessionID: "s1", outputFile: OutputPath(wt), result: result.Question{Text: "which one?"}})
		},
		"AppendAnswer": func(wt string) error { return AppendAnswer(wt, Answer{Seq: 1, Text: "this one"}) },
		"RequestStop":  RequestStop,
	}
	for name, write := range writers {
		t.Run(name, func(t *testing.T) {
			wt := t.TempDir()
			if err := write(wt); err != nil {
				t.Fatal(err)
			}
			if got := perm(t, Dir(wt)); got != 0o700 {
				t.Errorf("the directory is %o, want 700", got)
			}
			entries, err := os.ReadDir(Dir(wt))
			if err != nil || len(entries) == 0 {
				t.Fatalf("entries = %v, %v", entries, err)
			}
			for _, e := range entries {
				if got := perm(t, filepath.Join(Dir(wt), e.Name())); got != 0o600 {
					t.Errorf("%s is %o, want 600", e.Name(), got)
				}
			}
		})
	}
}
