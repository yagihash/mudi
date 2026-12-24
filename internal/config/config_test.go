package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr string
		check   func(*testing.T, Config)
	}{
		{"empty gives defaults", "", "", func(t *testing.T, c Config) {
			if c.Query != DefaultQuery || c.MaxSessions != 3 || c.HasRepo {
				t.Errorf("got %+v", c)
			}
			if _, ok := c.Model.Name(); ok {
				t.Error("model should be unset")
			}
			if len(c.SubIssue.Labels) != 0 || !slices.Equal(c.SubIssue.Assignees, []string{Me}) {
				t.Errorf("sub-issue = %+v, want no labels and assignee @me", c.SubIssue)
			}
		}},
		{"sub-issue labels and assignees", "sub_issue_labels = [\"mudi\", \"good first issue\"]\nsub_issue_assignees = [\"@me\", \"octocat\"]\n", "", func(t *testing.T, c Config) {
			if !slices.Equal(c.SubIssue.Labels, []string{"mudi", "good first issue"}) || !slices.Equal(c.SubIssue.Assignees, []string{"@me", "octocat"}) {
				t.Errorf("sub-issue = %+v", c.SubIssue)
			}
		}},
		{"empty sub-issue assignees means none", "sub_issue_assignees = []\n", "", func(t *testing.T, c Config) {
			if len(c.SubIssue.Assignees) != 0 {
				t.Errorf("assignees = %q, want none", c.SubIssue.Assignees)
			}
		}},
		{"empty sub-issue labels", "sub_issue_labels = []\n", "", func(t *testing.T, c Config) {
			if len(c.SubIssue.Labels) != 0 || !slices.Equal(c.SubIssue.Assignees, []string{Me}) {
				t.Errorf("sub-issue = %+v", c.SubIssue)
			}
		}},
		{"empty sub-issue label", "sub_issue_labels = [\"a\", \"\"]\n", "sub_issue_labels: item 2 is empty", nil},
		{"blank sub-issue assignee", "sub_issue_assignees = [\" \"]\n", "sub_issue_assignees: item 1 is empty", nil},
		{"duplicate sub-issue label", "sub_issue_labels = [\"Bug\", \"bug\"]\n", "sub_issue_labels:", nil},
		{"duplicate sub-issue assignee", "sub_issue_assignees = [\"@me\", \"@me\"]\n", "sub_issue_assignees:", nil},
		{"newline in sub-issue label", "sub_issue_labels = [\"a\\nb\"]\n", "sub_issue_labels:", nil},
		{"tab in sub-issue assignee", "sub_issue_assignees = [\"a\\tb\"]\n", "sub_issue_assignees:", nil},
		{"sub-issue labels not a list", "sub_issue_labels = \"bug\"\n", "sub_issue_labels", nil},
		{"sub-issue assignees not strings", "sub_issue_assignees = [1]\n", "sub_issue_assignees", nil},
		{"issue labels and assignees", "issue_labels = [\"todo\"]\nissue_assignees = []\n", "", func(t *testing.T, c Config) {
			if !slices.Equal(c.Issue.Labels, []string{"todo"}) || len(c.Issue.Assignees) != 0 {
				t.Errorf("issue = %+v", c.Issue)
			}
			if len(c.SubIssue.Labels) != 0 || !slices.Equal(c.SubIssue.Assignees, []string{Me}) {
				t.Errorf("sub-issue = %+v, want its own defaults", c.SubIssue)
			}
		}},
		{"issue defaults", "sub_issue_labels = [\"x\"]\nsub_issue_assignees = []\n", "", func(t *testing.T, c Config) {
			if len(c.Issue.Labels) != 0 || !slices.Equal(c.Issue.Assignees, []string{Me}) {
				t.Errorf("issue = %+v, want no labels and assignee @me", c.Issue)
			}
		}},
		{"empty issue label", "issue_labels = [\"\"]\n", "issue_labels: item 1 is empty", nil},
		{"duplicate issue assignee", "issue_assignees = [\"a\", \"A\"]\n", "issue_assignees:", nil},
		{"all fields", "repo = \"a/b\"\nquery = \"is:open\"\nmax_sessions = 5\nmodel = \"opus\"\n", "", func(t *testing.T, c Config) {
			m, ok := c.Model.Name()
			if c.Repo != (Repo{"a", "b"}) || !c.HasRepo || c.Query != "is:open" || c.MaxSessions != 5 || m != "opus" || !ok {
				t.Errorf("got %+v", c)
			}
		}},
		{"no model", "repo = \"a/b\"\n", "", func(t *testing.T, c Config) {
			if _, ok := c.Model.Name(); ok {
				t.Error("model should be unset")
			}
		}},
		{"empty model means unset", "model = \"\"\n", "", func(t *testing.T, c Config) {
			if _, ok := c.Model.Name(); ok {
				t.Error("model should be unset")
			}
		}},
		{"empty query", "query = \"\"\n", "query:", nil},
		{"blank query", "query = \" \\t\\n\"\n", "query:", nil},
		{"closing first", "query = \"a) OR (b\"\n", "query:", nil},
		{"unclosed", "query = \"(a\"\n", "query:", nil},
		{"unopened", "query = \"a)\"\n", "query:", nil},
		{"unterminated quote", "query = \"\\\"a)\"\n", "query:", nil},
		{"paren in quotes", "query = \"\\\"a (b\\\" OR (c AND d)\"\n", "", func(t *testing.T, c Config) { wantQuery(t, c, `"a (b" OR (c AND d)`) }},
		{"escaped quote with paren after it", "query = \"\\\"a \\\\\\\" (\\\" x\"\n", "query:", nil},
		{"escaped quote in quotes", "query = '\"a \\\" b\\\" c\" (d)'\n", "", func(t *testing.T, c Config) { wantQuery(t, c, `"a \" b\" c" (d)`) }},
		{"plain query", "query = \"is:open (label:a OR label:b)\"\n", "", func(t *testing.T, c Config) { wantQuery(t, c, "is:open (label:a OR label:b)") }},
		{"backslash escape hides a group end", "query = '\"a\\\" x) OR (y\"'\n", "query:", nil},
		{"backslash escape hides a group start", "query = '\"a\\\" (x\" OR y)'\n", "query:", nil},
		{"backslash before closing quote", "query = '\"a\\\\\" (b)'\n", "", func(t *testing.T, c Config) { wantQuery(t, c, `"a\\" (b)`) }},
		{"unknown key", "foo = 1\n", "foo", nil},
		{"wrong type", "max_sessions = \"3\"\n", "max_sessions", nil},
		{"max_sessions zero", "max_sessions = 0\n", "max_sessions", nil},
		{"bad repo", "repo = \"nope\"\n", "repo", nil},
		{"bad repo extra slash", "repo = \"a/b/c\"\n", "repo", nil},
		{"invalid toml", "repo = \n", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := Parse([]byte(tt.in))
			wantErr := tt.wantErr != "" || tt.name == "invalid toml"
			if (err != nil) != wantErr {
				t.Fatalf("err = %v", err)
			}
			if err != nil {
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err %q lacks %q", err, tt.wantErr)
				}
				return
			}
			tt.check(t, c)
		})
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	c, err := Load(filepath.Join(dir, "missing.toml"))
	if err != nil || c.MaxSessions != 3 {
		t.Fatalf("missing file: %+v %v", c, err)
	}
	p := filepath.Join(dir, "c.toml")
	if err := os.WriteFile(p, []byte("max_sessions = 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil || !strings.Contains(err.Error(), p) {
		t.Errorf("err = %v", err)
	}
}

func TestPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/x")
	if p, _ := Path(); p != "/x/mudi/config.toml" {
		t.Errorf("got %s", p)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "/h")
	if p, _ := Path(); p != "/h/.config/mudi/config.toml" {
		t.Errorf("got %s", p)
	}
}

func gitRepo(t *testing.T, origin string) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	if origin != "" {
		run("remote", "add", "origin", origin)
	}
	return dir
}

func TestResolveRepo(t *testing.T) {
	cfg := Config{Repo: Repo{"cfg", "repo"}, HasRepo: true}
	tests := []struct {
		name   string
		origin string
		cfg    Config
		want   Repo
		err    bool
	}{
		{"https", "https://github.com/o/r.git", cfg, Repo{"o", "r"}, false},
		{"https no suffix", "https://github.com/o/r", cfg, Repo{"o", "r"}, false},
		{"scp ssh", "git@github.com:o/r.git", cfg, Repo{"o", "r"}, false},
		{"ssh url", "ssh://git@github.com/o/r.git", cfg, Repo{"o", "r"}, false},
		{"host in another case", "git@GitHub.com:o/r.git", cfg, Repo{"o", "r"}, false},
		{"https host in another case", "https://GitHub.com/o/r", cfg, Repo{"o", "r"}, false},
		{"ssh over the https port", "ssh://git@ssh.github.com:443/o/r.git", cfg, Repo{"o", "r"}, false},
		{"scp ssh over ssh.github.com", "git@ssh.github.com:o/r.git", cfg, Repo{"o", "r"}, false},
		{"a host that ends like github's", "https://evilgithub.com/o/r", cfg, Repo{"cfg", "repo"}, false},
		{"not github falls back", "https://gitlab.com/o/r.git", cfg, Repo{"cfg", "repo"}, false},
		{"no origin falls back", "", cfg, Repo{"cfg", "repo"}, false},
		{"not github no config", "https://gitlab.com/o/r.git", Defaults(), Repo{}, true},
		{"no origin no config", "", Defaults(), Repo{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveRepo(gitRepo(t, tt.origin), tt.cfg)
			if (err != nil) != tt.err || got != tt.want {
				t.Errorf("got %v, %v", got, err)
			}
		})
	}
	t.Run("not a git dir falls back", func(t *testing.T) {
		got, err := ResolveRepo(t.TempDir(), cfg)
		if err != nil || got != (Repo{"cfg", "repo"}) {
			t.Errorf("got %v, %v", got, err)
		}
	})
}

func wantQuery(t *testing.T, c Config, want string) {
	t.Helper()
	if c.Query != want {
		t.Errorf("Query = %q, want %q", c.Query, want)
	}
}
