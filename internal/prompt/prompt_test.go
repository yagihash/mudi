package prompt

import (
	"os"
	"path/filepath"
	"testing"
)

func configIn(t *testing.T, promptFile *string) string {
	t.Helper()
	dir := t.TempDir()
	if promptFile != nil {
		if err := os.WriteFile(filepath.Join(dir, FileName), []byte(*promptFile), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "config.toml")
}

func TestLoadUsesTheDefaultWithoutAFile(t *testing.T) {
	got, err := Load(configIn(t, nil))
	if err != nil || got != Default() {
		t.Errorf("Load = %q, %v; want the default", got, err)
	}
}

func TestLoadUsesTheUsersFile(t *testing.T) {
	text := "my own prompt\n"
	got, err := Load(configIn(t, &text))
	if err != nil || got != text {
		t.Errorf("Load = %q, %v; want %q", got, err, text)
	}
}

func TestLoadRejectsAnEmptyFile(t *testing.T) {
	for _, text := range []string{"", " \n\t\n"} {
		if got, err := Load(configIn(t, &text)); err == nil {
			t.Errorf("Load of %q = %q, nil; want an error", text, got)
		}
	}
}

func TestLoadReportsAnUnreadableFile(t *testing.T) {
	cfg := configIn(t, nil)
	// A directory where the file should be cannot be read.
	if err := os.Mkdir(filepath.Join(filepath.Dir(cfg), FileName), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(cfg); err == nil {
		t.Error("Load of an unreadable file succeeded; it must not fall back to the default")
	}
}

func TestLoadRejectsNULAndInvalidUTF8(t *testing.T) {
	for _, text := range []string{"a\x00b", "bad \xff\xfe bytes"} {
		if got, err := Load(configIn(t, &text)); err == nil {
			t.Errorf("Load of %q = %q, nil; want an error", text, got)
		}
	}
}

func TestLoadDraftHasItsOwnFileAndTheSameRules(t *testing.T) {
	cfg := configIn(t, nil)
	if got, err := LoadDraft(cfg); err != nil || got != DefaultDraft() || got == Default() {
		t.Errorf("without a file: %v", err)
	}
	path := filepath.Join(filepath.Dir(cfg), DraftFileName)
	for text, ok := range map[string]bool{"mine": true, " \n": false, "a\x00b": false, "\xff": false} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := LoadDraft(cfg); (err == nil) != ok || (ok && got != text) {
			t.Errorf("LoadDraft of %q = %q, %v", text, got, err)
		}
		if got, err := Load(cfg); err != nil || got != Default() {
			t.Errorf("draft-prompt.md changed the prompt of sessions: %v", err)
		}
	}
}
