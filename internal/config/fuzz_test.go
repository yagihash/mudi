package config

import (
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

// wrapsAsOneGroup reports whether, outside double quotes, the parentheses of s
// balance and its first "(" closes only at the last ")": the depth never
// returns to 0 before the end, so an OR in the group cannot escape it.
func wrapsAsOneGroup(s string, backslashEscapes bool) bool {
	depth, quoted, opened := 0, false, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quoted && backslashEscapes && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '(':
			depth++
			opened = true
		case c == ')':
			depth--
			if depth < 0 || (depth == 0 && i != len(s)-1) {
				return false
			}
		}
	}
	return opened && !quoted && depth == 0
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"",
		`repo = "o/r"`,
		`repo = "../.."`,
		`repo = "./.."`,
		`repo = "../x"`,
		`repo = "o/.."`,
		`repo = "./."`,
		`repo = "o/r/.."`,
		`query = "is:open\u0000"`,
		`query = "a\u001b[31mred"`,
		`query = "a‮b"`,
		`query = "a⁦b⁩"`,
		`query = "a\u200eb"`,
		`query = "a\u200fb"`,
		`query = "a\u061cb"`,
		`model = "m\u007f"`,
		`model = "x\u0085y"`,
		`query = "a) OR (b"`,
		`query = "\"a (b\" OR (c)"`,
		`query = '"a\" x) OR (y"'`,
		`query = '"a\\" (b)'`,
		"query = \"line\\nbreak\\tand tab\"",
		`sub_issue_labels = ["a", "A"]`,
		`sub_issue_assignees = ["@me", "x\u202e"]`,
		`sub_issue_assignees = []`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		c, err := Parse([]byte(in))
		if err != nil {
			return
		}
		for _, escapes := range []bool{true, false} {
			if !wrapsAsOneGroup("repo:x ("+c.Query+")", escapes) {
				t.Fatalf("accepted query %q does not stay inside its group (backslash escapes: %v)", c.Query, escapes)
			}
		}
		for _, names := range [][]string{c.Issue.Labels, c.Issue.Assignees, c.SubIssue.Labels, c.SubIssue.Assignees} {
			if err := checkNames(names); err != nil {
				t.Fatalf("accepted %q: %v", names, err)
			}
		}
		texts := []string{c.Query}
		if m, ok := c.Model.Name(); ok {
			texts = append(texts, m)
		}
		for _, s := range texts {
			if err := checkText(s); err != nil {
				t.Fatalf("accepted %q: %v", s, err)
			}
			for _, r := range s {
				if r != '\n' && r != '\t' && unicode.IsControl(r) {
					t.Fatalf("control character %U left in %q", r, s)
				}
				if (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) ||
					r == 0x200E || r == 0x200F || r == 0x061C {
					t.Fatalf("direction character %U left in %q", r, s)
				}
			}
		}
		if c.HasRepo {
			// The paths built from a Repo stay inside their data dir.
			data := filepath.Join(string(filepath.Separator), "data")
			for _, p := range []string{
				filepath.Join(data, "repos", c.Repo.Owner, c.Repo.Name),
				filepath.Join(data, "worktrees", c.Repo.Owner, c.Repo.Name, "issue-1"),
			} {
				rel, err := filepath.Rel(data, p)
				if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					t.Fatalf("repo %q escapes the data dir: %s", c.Repo, p)
				}
				if strings.Count(rel, string(filepath.Separator)) < 2 {
					t.Fatalf("repo %q collapses to %s", c.Repo, rel)
				}
			}
		}
	})
}

func TestParseRepoRejectsDots(t *testing.T) {
	for _, s := range []string{"../..", "./.", "../x", "x/..", "./x", "x/.", "..//x", "a/b/c", "/"} {
		if r, err := ParseRepo(s); err == nil {
			t.Errorf("ParseRepo(%q) = %v, want error", s, r)
		}
	}
	if _, err := ParseRepo("o/.github"); err != nil {
		t.Errorf("o/.github: %v", err)
	}
	if _, err := ParseRepo("o/a..b"); err != nil {
		t.Errorf("o/a..b: %v", err)
	}
}

func TestParseRejectsUnsafeText(t *testing.T) {
	for _, key := range []string{"sub_issue_labels", "sub_issue_assignees"} {
		for _, bad := range []string{`\u0000`, `\u001b`, `\u007f`, `\u0085`, `‮`, `⁦`, `⁩`} {
			_, err := Parse([]byte(key + ` = ["a` + bad + `b"]` + "\n"))
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("%s with %s: err = %v", key, bad, err)
			}
		}
	}
	for _, key := range []string{"query", "model"} {
		for _, bad := range []string{`\u0000`, `\u001b`, `\u007f`, `\u0085`, `‮`, `⁦`, `⁩`} {
			_, err := Parse([]byte(key + ` = "a` + bad + `b"` + "\n"))
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("%s with %s: err = %v", key, bad, err)
			}
		}
		if _, err := Parse([]byte(key + ` = "a\nb\tc"` + "\n")); err != nil {
			t.Errorf("%s with newline and tab: %v", key, err)
		}
	}
}
