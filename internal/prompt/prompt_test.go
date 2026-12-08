package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultMentionsRequiredBehaviours(t *testing.T) {
	if strings.TrimSpace(Default()) == "" {
		t.Fatal("default prompt is empty")
	}
	for _, w := range []string{
		"/pr", "sub-issue", "Closes", "needs_human", "unclear_description",
		"gh issue comment", "gh label create", "gh repo clone", "gh issue view",
	} {
		if !strings.Contains(Default(), w) {
			t.Errorf("default prompt does not mention %q", w)
		}
	}
}

func TestLoad(t *testing.T) {
	got, err := Load("")
	if err != nil || got != Default() {
		t.Fatalf("Load(\"\") = %q, %v; want default", got, err)
	}

	p := filepath.Join(t.TempDir(), "p.md")
	if err := os.WriteFile(p, []byte("custom"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err = Load(p)
	if err != nil || got != "custom" {
		t.Fatalf("Load(file) = %q, %v; want custom", got, err)
	}

	if _, err := Load(filepath.Join(t.TempDir(), "missing.md")); err == nil {
		t.Fatal("Load of a missing file: want error")
	}
}

func TestInitialInstruction(t *testing.T) {
	u := "https://github.com/o/r/issues/1"
	if !strings.Contains(InitialInstruction(u), u) {
		t.Fatal("instruction lacks the issue URL")
	}
}
