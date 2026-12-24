// Package config reads ~/.config/mudi/config.toml, validates it once at the
// boundary and turns it into a typed Config, and decides which repository
// holds the issues mudi manages.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/yagihash/mudi/internal/textsafe"
)

const (
	DefaultQuery       = "is:open assignee:@me no:parent-issue"
	DefaultMaxSessions = 3
	// Me stands for the user the token belongs to in issue_assignees and
	// sub_issue_assignees.
	Me = "@me"
)

// Host is the one GitHub host mudi works with: a remote on another host is
// not taken for the management repository (parseRemoteURL), and the github
// package rejects a URL that is not on it. It is a constant on purpose. gh's
// default host (GH_HOST, or the one host gh is logged in to) can be another
// GitHub, so mudi never goes by it.
const Host = "github.com"

// Repo is a GitHub repository.
type Repo struct {
	Owner string
	Name  string
}

func (r Repo) String() string { return r.Owner + "/" + r.Name }

var repoPart = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// validRepoPart rejects "." and "..", which the character set allows but
// which would turn a path built from the repo into a path outside its parent.
func validRepoPart(s string) bool {
	return s != "." && s != ".." && repoPart.MatchString(s)
}

// ParseRepo parses "owner/name".
func ParseRepo(s string) (Repo, error) {
	owner, name, ok := strings.Cut(s, "/")
	if !ok || !validRepoPart(owner) || !validRepoPart(name) {
		return Repo{}, fmt.Errorf("%q is not in the form owner/name", s)
	}
	return Repo{Owner: owner, Name: name}, nil
}

// Model is the optional model name. The zero value means "do not pass --model".
type Model struct {
	name string
	set  bool
}

// Name returns the model name and whether one is set.
func (m Model) Name() (string, bool) { return m.name, m.set }

// Config is the validated configuration.
type Config struct {
	// Repo is the configured issue repository; HasRepo is false when unset.
	Repo        Repo
	HasRepo     bool
	Query       string
	MaxSessions int
	Model       Model
	// Issue is what an issue made from a draft is given, SubIssue what a
	// sub-issue a session proposes is given.
	Issue    IssueFields
	SubIssue IssueFields
}

// IssueFields is what an issue mudi creates is given when it is created.
// Labels and Assignees are names as GitHub knows them; an assignee of Me is
// the user the token belongs to. Empty lists give none.
type IssueFields struct {
	Labels    []string
	Assignees []string
}

type raw struct {
	Repo              *string   `toml:"repo"`
	Query             *string   `toml:"query"`
	MaxSessions       *int      `toml:"max_sessions"`
	Model             *string   `toml:"model"`
	IssueLabels       *[]string `toml:"issue_labels"`
	IssueAssignees    *[]string `toml:"issue_assignees"`
	SubIssueLabels    *[]string `toml:"sub_issue_labels"`
	SubIssueAssignees *[]string `toml:"sub_issue_assignees"`
}

// Defaults returns the configuration used when there is no file. An issue
// mudi creates is assigned to the user running mudi and has no labels.
func Defaults() Config {
	return Config{Query: DefaultQuery, MaxSessions: DefaultMaxSessions,
		Issue: IssueFields{Assignees: []string{Me}}, SubIssue: IssueFields{Assignees: []string{Me}}}
}

// Path returns the config file path: $XDG_CONFIG_HOME/mudi/config.toml, or
// ~/.config/mudi/config.toml.
func Path() (string, error) {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "mudi", "config.toml"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "mudi", "config.toml"), nil
}

// Load reads the config file at path. A missing file gives the defaults.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Defaults(), nil
	}
	if err != nil {
		return Config{}, err
	}
	c, err := Parse(data)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Parse validates TOML text into a Config.
func Parse(data []byte) (Config, error) {
	var r raw
	md, err := toml.Decode(string(data), &r)
	if err != nil {
		return Config{}, err
	}
	if undec := md.Undecoded(); len(undec) > 0 {
		keys := make([]string, len(undec))
		for i, k := range undec {
			keys[i] = k.String()
		}
		return Config{}, fmt.Errorf("unknown key(s): %s", strings.Join(keys, ", "))
	}
	c := Defaults()
	if r.Repo != nil {
		repo, err := ParseRepo(*r.Repo)
		if err != nil {
			return Config{}, fmt.Errorf("repo: %w", err)
		}
		c.Repo, c.HasRepo = repo, true
	}
	if r.Query != nil {
		if err := checkQuery(*r.Query); err != nil {
			return Config{}, fmt.Errorf("query: %w", err)
		}
		c.Query = *r.Query
	}
	if r.MaxSessions != nil {
		if *r.MaxSessions < 1 {
			return Config{}, fmt.Errorf("max_sessions: must be 1 or more, got %d", *r.MaxSessions)
		}
		c.MaxSessions = *r.MaxSessions
	}
	if r.Model != nil {
		if err := checkText(*r.Model); err != nil {
			return Config{}, fmt.Errorf("model: %w", err)
		}
	}
	if r.Model != nil && *r.Model != "" {
		c.Model = Model{name: *r.Model, set: true}
	}
	for _, l := range []struct {
		key  string
		from *[]string
		to   *[]string
	}{
		{"issue_labels", r.IssueLabels, &c.Issue.Labels},
		{"issue_assignees", r.IssueAssignees, &c.Issue.Assignees},
		{"sub_issue_labels", r.SubIssueLabels, &c.SubIssue.Labels},
		{"sub_issue_assignees", r.SubIssueAssignees, &c.SubIssue.Assignees},
	} {
		if l.from == nil {
			continue
		}
		if err := checkNames(*l.from); err != nil {
			return Config{}, fmt.Errorf("%s: %w", l.key, err)
		}
		// An empty list, written out, replaces the default: no assignee.
		*l.to = *l.from
	}
	return c, nil
}

// checkNames rejects a list of label or user names with an empty or blank
// name, a name with a control or direction-changing character (newline and
// tab included: a name is one line), or the same name twice. GitHub compares
// both kinds of name without case, so the check does too. Whether a name
// exists is left to GitHub.
func checkNames(names []string) error {
	seen := map[string]bool{}
	for i, n := range names {
		if strings.TrimSpace(n) == "" {
			return fmt.Errorf("item %d is empty", i+1)
		}
		for _, r := range n {
			if r == '\n' || r == '\t' || textsafe.IsUnsafe(r) {
				return fmt.Errorf("item %d contains control or direction-changing character %U", i+1, r)
			}
		}
		k := strings.ToLower(n)
		if seen[k] {
			return fmt.Errorf("%q is listed twice", n)
		}
		seen[k] = true
	}
	return nil
}

// checkText rejects free text that could not be shown safely on a terminal or
// in a prompt: the characters textsafe.IsUnsafe reports (control characters
// and the bidirectional formatting characters), except newline and tab. It rejects rather
// than strips, so a stray byte in config.toml is reported instead of
// silently changing the value.
func checkText(s string) error {
	for _, r := range s {
		if r == '\n' || r == '\t' {
			continue
		}
		if textsafe.IsUnsafe(r) {
			return fmt.Errorf("contains control or direction-changing character %U", r)
		}
	}
	return nil
}

// checkQuery rejects a search condition that cannot sit inside the
// parentheses ListIssues wraps it in: an empty one, or one whose parentheses do
// not pair up (`a) OR (b` would close the group early and let an OR escape the
// repo: qualifier). Parentheses inside double quotes are not counted, and an
// unterminated quote is rejected because it would hide the rest from this check.
//
// Whether GitHub reads a backslash inside quotes as an escape is not known, so
// the condition must be well formed under both readings: with `\"` as an
// escaped quote and with `\` as an ordinary character (where `"` closes the
// quote). `"a\" x) OR (y"` is balanced under the first and not under the second.
func checkQuery(s string) error {
	if err := checkText(s); err != nil {
		return err
	}
	if strings.TrimSpace(s) == "" {
		return errors.New("must not be empty")
	}
	for _, escapes := range []bool{true, false} {
		if err := checkParens(s, escapes); err != nil {
			return err
		}
	}
	return nil
}

// checkParens checks the parentheses and quotes of s under one reading of the
// backslash inside double quotes.
func checkParens(s string, backslashEscapes bool) error {
	depth, quoted := 0, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quoted && backslashEscapes && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth < 0 {
				return errors.New("has a closing parenthesis without an opening one")
			}
		}
	}
	if quoted {
		return errors.New("has an unterminated double quote")
	}
	if depth != 0 {
		return errors.New("has an opening parenthesis without a closing one")
	}
	return nil
}

// ResolveRepo decides the target repository: the GitHub repository whose
// clone dir is in (by its origin remote), else the configured one.
func ResolveRepo(dir string, c Config) (Repo, error) {
	if repo, ok := repoFromOrigin(dir); ok {
		return repo, nil
	}
	if c.HasRepo {
		return c.Repo, nil
	}
	return Repo{}, errors.New("no target repository: run mudi inside a clone of it, or set repo in config.toml")
}

func repoFromOrigin(dir string) (Repo, bool) {
	cmd := exec.Command("git", "remote", "get-url", "origin")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return Repo{}, false
	}
	return parseRemoteURL(strings.TrimSpace(string(out)))
}

// sshHost is where GitHub takes SSH on port 443.
const sshHost = "ssh." + Host

// Host names are the same in any case.
var scpLike = regexp.MustCompile(`^(?:[^@/]+@)?(?i:(?:ssh\.)?` + regexp.QuoteMeta(Host) + `):(.+)$`)

func parseRemoteURL(s string) (Repo, bool) {
	var path string
	if m := scpLike.FindStringSubmatch(s); m != nil {
		path = m[1]
	} else if u, err := url.Parse(s); err == nil &&
		(strings.EqualFold(u.Hostname(), Host) && (u.Scheme == "https" || u.Scheme == "http" || u.Scheme == "ssh" || u.Scheme == "git") ||
			strings.EqualFold(u.Hostname(), sshHost) && u.Scheme == "ssh") {
		path = strings.TrimPrefix(u.Path, "/")
	} else {
		return Repo{}, false
	}
	path = strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git")
	repo, err := ParseRepo(path)
	return repo, err == nil
}
