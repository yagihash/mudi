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
	// fn decides the response by subcommand ("open", "create", "start").
	fn func(sub string) ([]byte, error)
}

func (r *rec) run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, append([]string{name}, args...))
	return r.fn(args[1]) // "open", "create" or "start"
}

var req = Request{
	ClonePath:    "/clones/mudi",
	Issue:        Issue{Owner: "o", Name: "r", Number: 42, URL: "https://github.com/o/r/issues/42"},
	SystemPrompt: "be careful: 'quotes' $HOME \"x\"\nline2",
	Instruction:  "work on o/r#42; rm -rf /",
}

func TestCreatesWhenMissing(t *testing.T) {
	r := &rec{fn: func(sub string) ([]byte, error) {
		switch sub {
		case "open":
			return nil, errors.New("exit status 1: worktree not found")
		}
		return []byte(wsJSON), nil
	}}
	res, err := Launch(context.Background(), r.run, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reused || res.PaneID != "w2:p1" || res.Branch != "mudi/issue-42" {
		t.Errorf("result = %+v", res)
	}
	if len(r.calls) != 3 {
		t.Fatalf("calls = %v", r.calls)
	}
	wantCreate := []string{"herdr", "worktree", "create", "--cwd", "/clones/mudi", "--branch", "mudi/issue-42", "--no-focus"}
	if !reflect.DeepEqual(r.calls[1], wantCreate) {
		t.Errorf("create = %v", r.calls[1])
	}
}

func TestReusesExisting(t *testing.T) {
	r := &rec{fn: func(string) ([]byte, error) { return []byte(wsJSON), nil }}
	res, err := Launch(context.Background(), r.run, req)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Reused {
		t.Error("not reused")
	}
	for _, c := range r.calls {
		if c[2] == "create" {
			t.Errorf("create was called: %v", c)
		}
	}
	if len(r.calls) != 2 {
		t.Fatalf("calls = %v", r.calls)
	}
}

func TestClaudeArgsPassedVerbatim(t *testing.T) {
	r := &rec{fn: func(string) ([]byte, error) { return []byte(wsJSON), nil }}
	if _, err := Launch(context.Background(), r.run, req); err != nil {
		t.Fatal(err)
	}
	want := []string{"herdr", "agent", "start", "mudi-issue-42", "--kind", "claude", "--pane", "w2:p1", "--",
		"--append-system-prompt", req.SystemPrompt, req.Instruction}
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
			if sub == "start" {
				return nil, nil
			}
			return nil, boom
		}, "create worktree mudi/issue-42"},
		{"herdr missing", func(string) ([]byte, error) {
			return nil, &exec.Error{Name: "herdr", Err: exec.ErrNotFound}
		}, "herdr not found"},
		{"bad json", func(sub string) ([]byte, error) { return []byte(`{}`), nil }, "root_pane"},
		{"start fails", func(sub string) ([]byte, error) {
			if sub == "start" {
				return nil, boom
			}
			return []byte(wsJSON), nil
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
