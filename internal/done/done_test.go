package done

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/workspace"
)

var repo = config.Repo{Owner: "o", Name: "r"}

func TestRoundTripAndIdempotentSave(t *testing.T) {
	data := t.TempDir()
	at := time.Date(2026, 12, 10, 1, 2, 3, 0, time.UTC)
	for _, o := range []state.Outcome{state.PRsOpened, state.Commented, state.NeedsHuman, state.Unclear, state.Rejected} {
		rec, err := New("sess-1", o, at)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := Save(data, repo, 7, rec); err != nil {
				t.Fatal(err)
			}
		}
		got, ok, err := Load(data, repo, 7)
		if err != nil || !ok || got != rec {
			t.Errorf("%v: got %+v %v %v", o, got, ok, err)
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(workspace.DonePath(data, repo, 7)))
	if len(entries) != 1 {
		t.Errorf("want one file, got %v", entries)
	}
	if _, ok, err := Load(data, repo, 8); ok || err != nil {
		t.Errorf("missing: %v %v", ok, err)
	}
}

func TestNewRejects(t *testing.T) {
	at := time.Now()
	if _, err := New("s", state.Failed, at); err == nil {
		t.Error("Failed accepted")
	}
	if _, err := New("", state.Commented, at); err == nil {
		t.Error("empty session id accepted")
	}
	if _, err := New("a\x1b[2Jb", state.Commented, at); err == nil {
		t.Error("control characters accepted")
	}
}

func TestLoadRejectsInvalid(t *testing.T) {
	for name, body := range map[string]string{
		"broken":  `{`,
		"failed":  `{"session_id":"s","outcome":"failed","at":"2026-12-10T00:00:00Z"}`,
		"unknown": `{"session_id":"s","outcome":"zzz","at":"2026-12-10T00:00:00Z"}`,
		"control": `{"session_id":"a\u001b[2J","outcome":"commented","at":"2026-12-10T00:00:00Z"}`,
		"empty":   `{"session_id":"","outcome":"commented","at":"2026-12-10T00:00:00Z"}`,
		"extra":   `{"session_id":"s","outcome":"commented","at":"2026-12-10T00:00:00Z","x":1}`,
	} {
		data := t.TempDir()
		p := workspace.DonePath(data, repo, 1)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, ok, err := Load(data, repo, 1); err == nil || ok || !strings.Contains(err.Error(), "done:") {
			t.Errorf("%s: %v %v", name, ok, err)
		}
	}
}
