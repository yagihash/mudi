package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSystemNamesEveryStatus(t *testing.T) {
	for _, status := range []string{"question", "sub_issues", "done"} {
		if !strings.Contains(Default(), `"status": "`+status+`"`) && !strings.Contains(Default(), "status: "+status) {
			t.Errorf("system prompt does not describe status %q", status)
		}
	}
}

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
