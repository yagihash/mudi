package sessionlog

import (
	"os"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/session"
)

func TestCacheReadsAgainOnlyWhenAFileChanged(t *testing.T) {
	wt := t.TempDir()
	if err := session.MakeDir(wt); err != nil {
		t.Fatal(err)
	}
	add := func(text string) {
		t.Helper()
		f, err := os.OpenFile(session.OutputPath(wt), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.WriteString(`{"type":"assistant","session_id":"s","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"/x/` + text + `"}}]}}` + "\n"); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	var c Cache
	load := func(want int) []Entry {
		t.Helper()
		got, err := c.Load(wt)
		if err != nil || len(got) != want {
			t.Fatalf("Load = %+v, %v; want %d entries", got, err, want)
		}
		return got
	}
	add("one")
	load(1)[0].Text = "changed by the caller"
	if !strings.Contains(c.entries[0].Text, "one") {
		t.Error("the caller changed the kept log")
	}
	c.entries[0].Text = "kept"
	if got := load(1); got[0].Text != "kept" {
		t.Error("an unchanged log was read again")
	}
	add("two")
	if got := load(2); !strings.Contains(got[0].Text, "one") {
		t.Errorf("after a change: %+v", got)
	}
}
