package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/tui"
)

func TestRunVersion(t *testing.T) {
	old := versionStamp
	defer func() { versionStamp = old }()
	versionStamp = "1.2.3"

	var stdout, stderr bytes.Buffer
	if code := run([]string{"version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if got, want := stdout.String(), "mudi 1.2.3\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

func TestRunUnknown(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"nope"}, &stdout, &stderr); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), `unknown command "nope"`) {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func stubLookPath(t *testing.T, missing string) {
	t.Helper()
	old := lookPath
	t.Cleanup(func() { lookPath = old })
	lookPath = func(name string) (string, error) {
		if name == missing {
			return "", errors.New("not found")
		}
		return "/usr/bin/" + name, nil
	}
}

func TestRunDoctorAllFound(t *testing.T) {
	stubLookPath(t, "")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"doctor"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	want := "gh: /usr/bin/gh\nherdr: /usr/bin/herdr\nclaude: /usr/bin/claude\n"
	if got := stdout.String(); got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

func TestRunDoctorMissing(t *testing.T) {
	stubLookPath(t, "herdr")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"doctor"}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	want := "gh: /usr/bin/gh\nherdr: not found\nclaude: /usr/bin/claude\n"
	if got := stdout.String(); got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

type listCall struct {
	called  bool
	src     tui.Source
	query   string
	handoff tui.Handoff
}

// stubList replaces the seams of the issue list and returns what runTUI got.
func stubList(t *testing.T, cfg config.Config, cfgErr error, token string, tokenErr error, fake *githubtest.Fake) *listCall {
	t.Helper()
	oldCfg, oldTok, oldHTTP, oldRun := loadConfig, getToken, httpClient, runTUI
	t.Cleanup(func() { loadConfig, getToken, httpClient, runTUI = oldCfg, oldTok, oldHTTP, oldRun })
	call := &listCall{}
	loadConfig = func() (config.Config, error) { return cfg, cfgErr }
	getToken = func(context.Context) (string, error) { return token, tokenErr }
	if fake != nil {
		httpClient = fake.Client()
	}
	runTUI = func(src tui.Source, query string, h tui.Handoff) error {
		call.called, call.src, call.query, call.handoff = true, src, query, h
		return nil
	}
	return call
}

func TestRunListsIssuesFromConfig(t *testing.T) {
	fake := githubtest.New(t)
	fake.AddIssue("octo", "a", githubtest.Issue{Title: "shown"})
	fake.AddIssue("octo", "a", githubtest.Issue{Title: "hidden", Labels: []string{"needs_human"}})
	fake.AddIssue("other", "b", githubtest.Issue{Title: "elsewhere"})
	cfg := config.Config{BaseQuery: "user:octo", ExcludeLabels: []string{"needs_human"}}
	call := stubList(t, cfg, nil, "tok", nil, fake)

	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if !call.called {
		t.Fatal("TUI was not run")
	}
	if want := cfg.Query(); call.query != want {
		t.Errorf("query = %q, want %q", call.query, want)
	}
	res, err := call.src.Search(context.Background(), call.query)
	if err != nil {
		t.Fatal(err)
	}
	issues := res.Issues
	if len(issues) != 1 || issues[0].Title != "shown" {
		t.Errorf("issues = %+v, want only \"shown\"", issues)
	}
}

func TestRunListTokenError(t *testing.T) {
	call := stubList(t, config.Default(), nil, "", errors.New("run 'gh auth login' to log in"), nil)
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if call.called {
		t.Error("TUI was run without a token")
	}
	if !strings.Contains(stderr.String(), "gh auth login") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestRunListConfigError(t *testing.T) {
	call := stubList(t, config.Config{}, errors.New("config: bad"), "tok", nil, nil)
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if call.called || !strings.Contains(stderr.String(), "config: bad") {
		t.Errorf("called = %v, stderr = %q", call.called, stderr.String())
	}
}

func TestRunListTUIError(t *testing.T) {
	stubList(t, config.Default(), nil, "tok", nil, nil)
	runTUI = func(tui.Source, string, tui.Handoff) error { return errors.New("no tty") }
	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "no tty") {
		t.Errorf("stderr = %q", stderr.String())
	}
}

func TestRunPassesHandoffToTUI(t *testing.T) {
	call := stubList(t, config.Config{GhqRoot: t.TempDir()}, nil, "tok", nil, nil)
	f := &fakeRun{}
	old := runner
	t.Cleanup(func() { runner = old })
	runner = f.run

	var stdout, stderr bytes.Buffer
	if code := run(nil, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if call.handoff == nil {
		t.Fatal("no handoff given to the TUI")
	}
	if _, err := call.handoff(context.Background(), testIssue); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) == 0 || f.calls[0][0] != "gh" {
		t.Errorf("handoff did not use the runner: %q", f.calls)
	}
}

func TestRunRejectsExtraArguments(t *testing.T) {
	for _, args := range [][]string{{"doctor", "foo"}, {"version", "foo"}, {"help", "foo"}} {
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 2 {
			t.Errorf("run(%v) = %d, want 2", args, code)
		}
		if !strings.Contains(stderr.String(), "usage:") {
			t.Errorf("run(%v): stderr lacks usage: %q", args, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Errorf("run(%v): stdout = %q, want empty", args, stdout.String())
		}
	}
}
