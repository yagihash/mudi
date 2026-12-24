package runner

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
)

const resultDraft = `{"type":"result","subtype":"success","is_error":false,"session_id":"sess-1","structured_output":{"status":"draft","title":"t","body":"b","assumptions":["x"]}}`

// after is the argument that follows flag.
func after(t *testing.T, args []string, flag string) string {
	t.Helper()
	i := slices.Index(args, flag)
	if i < 0 || i+1 >= len(args) {
		t.Fatalf("no %s in %q", flag, args)
	}
	return args[i+1]
}

func TestDraftArgsLeaveClaudeNothingButTheReadTool(t *testing.T) {
	args, err := DraftArgs(DraftOptions{Dir: "/d", Model: "m", Exe: `/a b/"mudi"`}, true, "s1")
	if err != nil {
		t.Fatal(err)
	}
	for flag, want := range map[string]string{
		"--tools":                     "",
		"--permission-mode":           "dontAsk",
		"--allowedTools":              "mcp__mudi__github_get",
		"--mcp-config":                `{"mcpServers":{"mudi":{"command":"/a b/\"mudi\"","args":["__github-read"]}}}`,
		"--model":                     "m",
		"--json-schema":               result.DraftSchema(),
		"--append-system-prompt-file": ".mudi/system-prompt.md",
		"--resume":                    "s1",
	} {
		if got := after(t, args, flag); got != want {
			t.Errorf("%s = %q, want %q", flag, got, want)
		}
	}
	if !slices.Contains(args, "--strict-mcp-config") || !slices.Contains(args, "--disable-slash-commands") {
		t.Errorf("args = %q", args)
	}
	fresh, _ := DraftArgs(DraftOptions{}, false, "")
	if slices.Contains(fresh, "--resume") || slices.Contains(fresh, "--model") {
		t.Errorf("a fresh run without a model = %q", fresh)
	}
}

func TestRunDraftRecordsTheResultAndRunsInItsDirectory(t *testing.T) {
	dir := worktree(t)
	_, cwd := fakeClaude(t, []string{resultDraft}, 0)
	rec, err := RunDraft(context.Background(), DraftOptions{Dir: dir, Prompt: "go", SystemPrompt: "sp", Exe: "mudi"})
	if err != nil || rec.State() != session.Written {
		t.Fatalf("RunDraft = %+v, %v", rec, err)
	}
	if got := readArgs(t, cwd); got[0] != dir {
		t.Errorf("claude ran in %q, want %q", got[0], dir)
	}
	got, ok, err := session.Load(dir)
	if d, isDraft := got.Result().(result.Draft); err != nil || !ok || !isDraft || d.Title != "t" || d.Assumptions[0] != "x" {
		t.Errorf("record = %+v, %v", got, err)
	}
	if DraftBusy(dir) {
		t.Error("the draft is busy after its run")
	}
}

func TestRunDraftRefusesASecondRunnerAndASessionsResult(t *testing.T) {
	dir := worktree(t)
	fakeClaude(t, []string{resultDone}, 0)
	rec, err := RunDraft(context.Background(), DraftOptions{Dir: dir, Prompt: "go", Exe: "mudi"})
	if err != nil || rec.State() != session.Failed || !strings.Contains(rec.Error(), "result:") {
		t.Errorf("a done result = %+v, %v; want a failed run", rec, err)
	}
	unlock, err := lockRun(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if !DraftBusy(dir) {
		t.Error("a held lock does not count as busy")
	}
	if _, err := RunDraft(context.Background(), DraftOptions{Dir: dir, Prompt: "go", Exe: "mudi"}); err != ErrAlreadyRunning {
		t.Errorf("err = %v, want ErrAlreadyRunning", err)
	}
}
