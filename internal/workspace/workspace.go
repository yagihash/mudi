// Package workspace decides where mudi keeps its data, and lists and removes
// the per-issue worktrees. The worktree of an issue is the directory its
// session runs in. It is a plain directory, not a git worktree: launch makes
// it, and claude clones the repositories it works on into it (under repos/,
// as the built-in system prompt says).
package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yagihash/mudi/internal/config"
)

// DataDir returns the directory mudi stores its data in: $XDG_DATA_HOME/mudi
// when xdgDataHome is non-empty, otherwise <home>/.local/share/mudi.
func DataDir(xdgDataHome, home string) string {
	if xdgDataHome != "" {
		return filepath.Join(xdgDataHome, "mudi")
	}
	return filepath.Join(home, ".local", "share", "mudi")
}

// DefaultDataDir resolves DataDir from the process environment.
func DefaultDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil && os.Getenv("XDG_DATA_HOME") == "" {
		return "", fmt.Errorf("workspace: find home directory: %w", err)
	}
	return DataDir(os.Getenv("XDG_DATA_HOME"), home), nil
}

// ClonePath is where a clone of owner/repo would be that has the worktrees of
// its issues registered as git worktrees. mudi makes no such clone;
// RemoveWorktree looks there in case one is there all the same.
func ClonePath(dataDir string, repo config.Repo) string {
	return filepath.Join(dataDir, "repos", repo.Owner, repo.Name)
}

// WorktreePath is where the worktree of issue number n lives.
func WorktreePath(dataDir string, repo config.Repo, n int) string {
	return filepath.Join(dataDir, "worktrees", repo.Owner, repo.Name, fmt.Sprintf("issue-%d", n))
}

// DonePath is the file that keeps the small record of issue number n once it
// is Done. It lives outside the worktree, so it outlives it.
func DonePath(dataDir string, repo config.Repo, n int) string {
	return filepath.Join(dataDir, "done", repo.Owner, repo.Name, fmt.Sprintf("issue-%d.json", n))
}

// DraftPath is the directory of the draft of a new issue of repo: claude runs
// in it, and it holds the records of the draft.
func DraftPath(dataDir string, repo config.Repo) string {
	return filepath.Join(dataDir, "drafts", repo.Owner, repo.Name)
}

type worktreeEntry struct {
	// locked is true when git marks the worktree locked, with or without a reason.
	locked bool
}

// findWorktree looks for the registered worktree at path.
func findWorktree(ctx context.Context, clonePath, path string) (worktreeEntry, bool, error) {
	out, err := git(ctx, clonePath, "worktree", "list", "--porcelain")
	if err != nil {
		return worktreeEntry{}, false, err
	}
	want := canonical(path)
	var cur worktreeEntry
	inMatch, found := false, false
	for _, l := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(l, "worktree "); ok {
			inMatch = canonical(p) == want
			found = found || inMatch
			continue
		}
		if strings.HasPrefix(l, "locked") && inMatch {
			cur.locked = true
		}
	}
	return cur, found, nil
}

// canonical resolves symlinks in the longest existing prefix of p, so paths
// compare equal whether or not the final component exists yet.
func canonical(p string) string {
	p = filepath.Clean(p)
	var rest []string
	for cur := p; ; cur = filepath.Dir(cur) {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(append([]string{r}, rest...)...)
		}
		if filepath.Dir(cur) == cur {
			return p
		}
		rest = append([]string{filepath.Base(cur)}, rest...)
	}
}

func isGitRepo(ctx context.Context, path string) bool {
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		return false
	}
	_, err := git(ctx, path, "rev-parse", "--git-dir")
	return err == nil
}

func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	// mudi reads what git prints (findWorktree), and puts what git says of a
	// failure into its own error, so run git untranslated.
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("workspace: git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// IssueWorktree is the worktree of one issue.
type IssueWorktree struct {
	Number int
	Path   string
}

// IssueWorktrees returns the worktrees of the issues of repo that have
// one under dataDir, in issue-number order. A missing directory means none.
func IssueWorktrees(dataDir string, repo config.Repo) ([]IssueWorktree, error) {
	dir := filepath.Dir(WorktreePath(dataDir, repo, 0))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("workspace: %w", err)
	}
	var items []IssueWorktree
	for _, e := range entries {
		var n int
		if _, err := fmt.Sscanf(e.Name(), "issue-%d", &n); err != nil || !e.IsDir() || e.Name() != fmt.Sprintf("issue-%d", n) {
			continue
		}
		items = append(items, IssueWorktree{n, filepath.Join(dir, e.Name())})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Number < items[j].Number })
	return items, nil
}

// RemoveWorktree deletes the worktree of issue n of repo, with everything
// inside it (the clones under repos/ and the session records). It is safe to
// repeat and settles on "no worktree" from any half-removed state.
//
// The caller must make sure no session of this issue is running: this function
// does not check, and deletes the files out from under it.
//
// A worktree is a plain directory, so deleting it is all there is to do. If a
// git repository at ClonePath has the directory registered as a git worktree
// all the same (mudi registers none), the registration is dropped too,
// whatever is left of it: a registration with no directory, a locked one, a
// partly deleted checkout. Registrations of other issues whose directories
// are already gone may be pruned as a side effect.
func RemoveWorktree(ctx context.Context, dataDir string, repo config.Repo, n int) error {
	if n <= 0 {
		return fmt.Errorf("workspace: invalid issue number %d", n)
	}
	path := WorktreePath(dataDir, repo, n)
	root := filepath.Join(dataDir, "worktrees")
	if rel, err := filepath.Rel(root, path); err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("workspace: %s is outside %s", path, root)
	}
	if err := os.RemoveAll(path); err != nil {
		return fmt.Errorf("workspace: %w", err)
	}
	clonePath := ClonePath(dataDir, repo)
	if !isGitRepo(ctx, clonePath) {
		return nil
	}
	entry, registered, err := findWorktree(ctx, clonePath, path)
	if err != nil || !registered {
		return err
	}
	// prune skips locked entries (an interrupted add leaves one).
	if entry.locked {
		if _, err := git(ctx, clonePath, "worktree", "unlock", path); err != nil {
			return err
		}
	}
	if _, err := git(ctx, clonePath, "worktree", "prune"); err != nil {
		return err
	}
	if _, left, err := findWorktree(ctx, clonePath, path); err != nil {
		return err
	} else if left {
		return fmt.Errorf("workspace: the registration of %s is still in %s after prune", path, clonePath)
	}
	return nil
}
