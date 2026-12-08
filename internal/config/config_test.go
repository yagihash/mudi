package config_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
)

func write(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), config.FileName)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPath(t *testing.T) {
	home := func() (string, error) { return "/home/u", nil }
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "XDG_CONFIG_HOME" {
				return v
			}
			return ""
		}
	}
	if got, _ := config.Path(env("/xdg"), home); got != "/xdg/mudi/config.json" {
		t.Errorf("xdg: got %q", got)
	}
	if got, _ := config.Path(env(""), home); got != "/home/u/.config/mudi/config.json" {
		t.Errorf("home: got %q", got)
	}
}

func TestLoad(t *testing.T) {
	def := config.Default()
	for _, tc := range []struct {
		name    string
		content *string
		want    config.Config
		wantErr bool
	}{
		{name: "missing file", want: def},
		{name: "empty object", content: ptr(`{}`), want: def},
		{name: "only base", content: ptr(`{"base_query":"repo:o/r"}`),
			want: config.Config{BaseQuery: "repo:o/r", ExcludeLabels: def.ExcludeLabels}},
		{name: "only labels", content: ptr(`{"exclude_labels":["wip"]}`),
			want: config.Config{BaseQuery: def.BaseQuery, ExcludeLabels: []string{"wip"}}},
		{name: "empty labels", content: ptr(`{"exclude_labels":[]}`),
			want: config.Config{BaseQuery: def.BaseQuery, ExcludeLabels: []string{}}},
		{name: "launch fields", content: ptr(`{"ghq_root":"/src","system_prompt_file":"/p.md"}`),
			want: config.Config{BaseQuery: def.BaseQuery, ExcludeLabels: def.ExcludeLabels, GhqRoot: "/src", SystemPromptFile: "/p.md"}},
		{name: "broken", content: ptr(`{"base_query":`), wantErr: true},
		{name: "unknown field", content: ptr(`{"base_qeury":"x"}`), wantErr: true},
		{name: "wrong type", content: ptr(`{"exclude_labels":"wip"}`), wantErr: true},
		{name: "trailing data", content: ptr(`{} {}`), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "nope.json")
			if tc.content != nil {
				path = write(t, *tc.content)
			}
			got, err := config.Load(path)
			if tc.wantErr {
				if err == nil {
					t.Fatal("want error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func ptr(s string) *string { return &s }

func TestQuery(t *testing.T) {
	got := config.Config{BaseQuery: "repo:o/r", ExcludeLabels: []string{"a", "b c"}}.Query()
	want := `is:open is:issue repo:o/r -label:"a" -label:"b c"`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := (config.Config{}).Query(); got != "is:open is:issue" {
		t.Errorf("empty: got %q", got)
	}
}

func TestQueryAgainstFake(t *testing.T) {
	fake := githubtest.New(t)
	c := github.New(fake.Client(), "test-token")
	fake.AddIssue("octo", "a", githubtest.Issue{Title: "plain"})
	fake.AddIssue("octo", "a", githubtest.Issue{Title: "human", Labels: []string{"needs_human"}})
	fake.AddIssue("octo", "a", githubtest.Issue{Title: "unclear", Labels: []string{"unclear_description"}})
	fake.AddIssue("octo", "a", githubtest.Issue{Title: "wip", Labels: []string{"wip"}})
	fake.AddIssue("octo", "a", githubtest.Issue{Title: "closed", State: "closed"})
	fake.AddIssue("octo", "a", githubtest.Issue{Title: "pr", PullRequest: true})
	fake.AddIssue("other", "b", githubtest.Issue{Title: "out of scope"})

	titles := func(cfg config.Config) []string {
		t.Helper()
		got, err := c.SearchIssues(context.Background(), cfg.Query())
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, is := range got {
			out = append(out, is.Title)
		}
		return out
	}

	cfg := config.Default()
	cfg.BaseQuery = "user:octo" // the default scope is provisional; pin it
	if got, want := titles(cfg), []string{"plain", "wip"}; !reflect.DeepEqual(got, want) {
		t.Errorf("default labels: got %v, want %v", got, want)
	}

	cfg.ExcludeLabels = []string{"wip"}
	if got, want := titles(cfg), []string{"plain", "human", "unclear"}; !reflect.DeepEqual(got, want) {
		t.Errorf("custom labels: got %v, want %v", got, want)
	}

	cfg.ExcludeLabels = []string{}
	cfg.BaseQuery = "repo:octo/a"
	if got := titles(cfg); len(got) != 4 {
		t.Errorf("no exclusions: got %v", got)
	}

	// The provisional default scope must itself be parseable by the fake.
	if _, err := c.SearchIssues(context.Background(), config.Default().Query()); err != nil {
		t.Errorf("default query: %v", err)
	}
}

func TestLoadRejectsLabelsThatCannotBeQueried(t *testing.T) {
	for _, label := range []string{`a\"b`, `a\\b`} {
		p := write(t, `{"exclude_labels": ["`+label+`"]}`)
		if _, err := config.Load(p); err == nil {
			t.Errorf("label %q: want error", label)
		}
	}
	p := write(t, `{"exclude_labels": ["needs human", "wip"]}`)
	if _, err := config.Load(p); err != nil {
		t.Errorf("plain labels: %v", err)
	}
}
