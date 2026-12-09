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
	"unicode"

	"github.com/BurntSushi/toml"
)

const (
	DefaultQuery       = "is:open assignee:@me"
	DefaultMaxSessions = 3
)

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
}

type raw struct {
	Repo        *string `toml:"repo"`
	Query       *string `toml:"query"`
	MaxSessions *int    `toml:"max_sessions"`
	Model       *string `toml:"model"`
}

// Defaults returns the configuration used when there is no file.
func Defaults() Config {
	return Config{Query: DefaultQuery, MaxSessions: DefaultMaxSessions}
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
		if err := checkText(*r.Query); err != nil {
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
	return c, nil
}

// checkText rejects free text that could not be shown safely on a terminal or
// in a prompt: control characters other than newline and tab, and Unicode
// bidirectional formatting characters (U+202A–U+202E, U+2066–U+2069), which
// can make text read differently from how it is stored. It rejects rather
// than strips, so a stray byte in config.toml is reported instead of
// silently changing the value.
func checkText(s string) error {
	for _, r := range s {
		if r == '\n' || r == '\t' {
			continue
		}
		if unicode.IsControl(r) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) ||
			r == 0x200E || r == 0x200F || r == 0x061C {
			return fmt.Errorf("contains control or direction-changing character %U", r)
		}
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

var scpLike = regexp.MustCompile(`^(?:[^@/]+@)?github\.com:(.+)$`)

func parseRemoteURL(s string) (Repo, bool) {
	var path string
	if m := scpLike.FindStringSubmatch(s); m != nil {
		path = m[1]
	} else if u, err := url.Parse(s); err == nil && u.Hostname() == "github.com" &&
		(u.Scheme == "https" || u.Scheme == "http" || u.Scheme == "ssh" || u.Scheme == "git") {
		path = strings.TrimPrefix(u.Path, "/")
	} else {
		return Repo{}, false
	}
	path = strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git")
	repo, err := ParseRepo(path)
	return repo, err == nil
}
