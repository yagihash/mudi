package launch

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

const wsJSON = `{"id":"x","result":{"workspace":{"workspace_id":"w2"},"root_pane":{"pane_id":"w2:p1"}}}`

type rec struct {
	calls [][]string
	// fn decides the response by subcommand: "worktree-list",
	// "symbolic-ref", "open", "create", "get" or "start".
	fn func(sub string) ([]byte, error)
}

func (r *rec) run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	if name == "git" {
		return r.fn(map[string]string{"worktree": "worktree-list", "symbolic-ref": "symbolic-ref"}[args[2]])
	}
	if args[0] == "agent" {
		return r.fn(args[1]) // "get" or "start"
	}
	return r.fn(args[1]) // "open" or "create"
}

const listWith = "worktree /w\nHEAD abc\nbranch refs/heads/mudi/issue-42\n"
const listWithout = "worktree /c\nHEAD abc\nbranch refs/heads/main\n"

// fresh answers like a clone without the issue's worktree.
func fresh(sub string) ([]byte, error) {
	switch sub {
	case "worktree-list":
		return []byte(listWithout), nil
	case "symbolic-ref":
		return []byte("origin/main\n"), nil
	}
	return []byte(wsJSON), nil
}

// existing answers like a clone that has the issue's worktree.
func existing(sub string) ([]byte, error) {
	if sub == "worktree-list" {
		return []byte(listWith), nil
	}
	return []byte(wsJSON), nil
}

var req = Request{
	ClonePath:    "/clones/mudi",
	Issue:        Issue{Owner: "o", Name: "r", Number: 42, URL: "https://github.com/o/r/issues/42"},
	SystemPrompt: "be careful: 'quotes' $HOME \"x\"\nline2",
	Instruction:  "work on o/r#42; rm -rf /",
}

func TestCreatesWhenMissing(t *testing.T) {
	r := &rec{fn: fresh}
	res, err := Launch(context.Background(), r.run, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reused || res.PaneID != "w2:p1" || res.Branch != "mudi/issue-42" {
		t.Errorf("result = %+v", res)
	}
	if len(r.calls) != 4 {
		t.Fatalf("calls = %v", r.calls)
	}
	wantCreate := []string{"herdr", "worktree", "create", "--cwd", "/clones/mudi", "--branch", "mudi/issue-42", "--base", "origin/main", "--no-focus"}
	if !reflect.DeepEqual(r.calls[2], wantCreate) {
		t.Errorf("create = %v", r.calls[2])
	}
}

func TestCreateWithoutOriginHEADOmitsBase(t *testing.T) {
	r := &rec{fn: func(sub string) ([]byte, error) {
		if sub == "symbolic-ref" {
			return nil, errors.New("exit status 128: not a symbolic ref")
		}
		return fresh(sub)
	}}
	if _, err := Launch(context.Background(), r.run, req); err != nil {
		t.Fatal(err)
	}
	for _, a := range r.calls[2] {
		if a == "--base" {
			t.Errorf("create = %v", r.calls[2])
		}
	}
}

func TestReusesExisting(t *testing.T) {
	r := &rec{fn: existing}
	res, err := Launch(context.Background(), r.run, req)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Reused {
		t.Error("not reused")
	}
	for _, c := range r.calls {
		if len(c) > 2 && c[2] == "create" {
			t.Errorf("create was called: %v", c)
		}
	}
	if len(r.calls) != 3 {
		t.Fatalf("calls = %v", r.calls)
	}
}

func TestOpenFailureIsReturnedNotCreated(t *testing.T) {
	r := &rec{fn: func(sub string) ([]byte, error) {
		if sub == "open" {
			return nil, errors.New("exit status 1: herdr server is not running")
		}
		return existing(sub)
	}}
	_, err := Launch(context.Background(), r.run, req)
	if err == nil || !strings.Contains(err.Error(), "server is not running") {
		t.Fatalf("err = %v", err)
	}
	for _, c := range r.calls {
		if len(c) > 2 && c[2] == "create" {
			t.Errorf("create was called: %v", c)
		}
	}
}

func TestAlreadyRunning(t *testing.T) {
	r := &rec{fn: func(sub string) ([]byte, error) {
		if sub == "start" {
			return nil, errors.New("exit status 1: pane busy")
		}
		return existing(sub) // "get" succeeds: the agent exists
	}}
	_, err := Launch(context.Background(), r.run, req)
	if !errors.Is(err, ErrAlreadyRunning) || !strings.Contains(err.Error(), "issue #42") {
		t.Fatalf("err = %v", err)
	}
}

func TestStartFailureWithoutAgentKeepsError(t *testing.T) {
	r := &rec{fn: func(sub string) ([]byte, error) {
		switch sub {
		case "start":
			return nil, errors.New("exit status 1: boom")
		case "get":
			return nil, errors.New("exit status 1: no such agent")
		}
		return existing(sub)
	}}
	_, err := Launch(context.Background(), r.run, req)
	if err == nil || errors.Is(err, ErrAlreadyRunning) || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestClaudeArgsDashInstruction(t *testing.T) {
	got := ClaudeArgs("sys", "--dangerously-skip-permissions")
	want := []string{"--append-system-prompt", "sys", "--", "--dangerously-skip-permissions"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("args = %q, want %q", got, want)
	}
}

func TestClaudeArgsPassedVerbatim(t *testing.T) {
	r := &rec{fn: fresh}
	if _, err := Launch(context.Background(), r.run, req); err != nil {
		t.Fatal(err)
	}
	want := []string{"herdr", "agent", "start", "mudi-issue-42", "--kind", "claude", "--pane", "w2:p1", "--",
		"--append-system-prompt", req.SystemPrompt, "--", req.Instruction}
	if got := r.calls[len(r.calls)-1]; !reflect.DeepEqual(got, want) {
		t.Errorf("start = %q\nwant %q", got, want)
	}
}

func TestErrors(t *testing.T) {
	boom := errors.New("exit status 1: boom")
	tests := []struct {
		name string
		fn   func(sub string) ([]byte, error)
		want string
	}{
		{"create fails", func(sub string) ([]byte, error) {
			if sub == "create" {
				return nil, boom
			}
			return fresh(sub)
		}, "create worktree mudi/issue-42"},
		{"git list fails", func(sub string) ([]byte, error) {
			if sub == "worktree-list" {
				return nil, boom
			}
			return fresh(sub)
		}, "list worktrees"},
		{"herdr missing", func(sub string) ([]byte, error) {
			if sub == "worktree-list" || sub == "symbolic-ref" {
				return fresh(sub)
			}
			return nil, &exec.Error{Name: "herdr", Err: exec.ErrNotFound}
		}, "herdr not found"},
		{"bad json", func(sub string) ([]byte, error) {
			if sub == "create" {
				return []byte(`{}`), nil
			}
			return fresh(sub)
		}, "root_pane"},
		{"start fails", func(sub string) ([]byte, error) {
			if sub == "start" {
				return nil, boom
			}
			return fresh(sub)
		}, "start claude in pane w2:p1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &rec{fn: tt.fn}
			_, err := Launch(context.Background(), r.run, req)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestValidation(t *testing.T) {
	r := &rec{fn: func(string) ([]byte, error) { return nil, nil }}
	if _, err := Launch(context.Background(), r.run, Request{Issue: req.Issue}); err == nil {
		t.Error("empty clone path accepted")
	}
	if _, err := Launch(context.Background(), r.run, Request{ClonePath: "/x"}); err == nil {
		t.Error("missing issue number accepted")
	}
	if len(r.calls) != 0 {
		t.Errorf("commands ran: %v", r.calls)
	}
}
