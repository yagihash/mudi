// Package workspace decides where mudi keeps its local clones and per-issue
// worktrees, and creates them. Every operation is safe to repeat: calling it
// again after a success or after a crash settles on the same state.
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
)

// excludeLines are the paths mudi keeps inside the management repository's
// clone that must never show up in git status.
var excludeLines = []string{"repos/", ".mudi/"}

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

// ClonePath is where mudi keeps its own clone of owner/repo.
func ClonePath(dataDir, owner, repo string) string {
	return filepath.Join(dataDir, "repos", owner, repo)
}

// WorktreePath is where the worktree of issue number n lives.
func WorktreePath(dataDir, owner, repo string, n int) string {
	return filepath.Join(dataDir, "worktrees", owner, repo, fmt.Sprintf("issue-%d", n))
}

// EnsureClone clones url to ClonePath unless a clone is already there, and
// returns the clone's path.
func EnsureClone(ctx context.Context, dataDir, owner, repo, url string) (string, error) {
	dest := ClonePath(dataDir, owner, repo)
	if isGitRepo(ctx, dest) {
		return dest, nil
	}
	if _, err := os.Stat(dest); err == nil {
		return "", fmt.Errorf("workspace: %s exists but is not a git repository", dest)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", fmt.Errorf("workspace: %w", err)
	}
	// Clone beside the destination and rename, so a crash never leaves a
	// half-written clone at the final path.
	tmp := dest + ".partial"
	if err := os.RemoveAll(tmp); err != nil {
		return "", fmt.Errorf("workspace: %w", err)
	}
	if _, err := git(ctx, "", "clone", "--", url, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return "", fmt.Errorf("workspace: %w", err)
	}
	return dest, nil
}

// EnsureWorktree makes sure a detached worktree for issue n exists under
// dataDir, registered in the repository at clonePath, and returns its path.
// It also makes sure the clone's info/exclude lists mudi's own directories.
func EnsureWorktree(ctx context.Context, clonePath, dataDir, owner, repo string, n int) (string, error) {
	if err := EnsureExclude(ctx, clonePath); err != nil {
		return "", err
	}
	path := WorktreePath(dataDir, owner, repo, n)

	// Forget worktrees whose directory has vanished, so a leftover
	// registration cannot block re-creating the same path.
	if _, err := git(ctx, clonePath, "worktree", "prune"); err != nil {
		return "", err
	}
	registered, err := worktreeRegistered(ctx, clonePath, path)
	if err != nil {
		return "", err
	}
	if registered {
		return path, nil
	}

	if entries, err := os.ReadDir(path); err == nil {
		if len(entries) > 0 {
			return "", fmt.Errorf("workspace: %s exists and is not a worktree of %s; remove it and retry", path, clonePath)
		}
		if err := os.Remove(path); err != nil {
			return "", fmt.Errorf("workspace: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("workspace: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("workspace: %w", err)
	}
	if _, err := git(ctx, clonePath, "worktree", "add", "--detach", path); err != nil {
		return "", err
	}
	return path, nil
}

// EnsureExclude adds mudi's directories to the shared .git/info/exclude of the
// repository at repoPath, one line each, only when missing.
func EnsureExclude(ctx context.Context, repoPath string) error {
	out, err := git(ctx, repoPath, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	file := filepath.Join(strings.TrimSpace(out), "info", "exclude")
	existing, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("workspace: %w", err)
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(existing), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	var add strings.Builder
	for _, l := range excludeLines {
		if !have[l] {
			add.WriteString(l + "\n")
		}
	}
	if add.Len() == 0 {
		return nil
	}
	content := string(existing)
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return fmt.Errorf("workspace: %w", err)
	}
	if err := os.WriteFile(file, []byte(content+add.String()), 0o644); err != nil {
		return fmt.Errorf("workspace: %w", err)
	}
	return nil
}

func worktreeRegistered(ctx context.Context, clonePath, path string) (bool, error) {
	out, err := git(ctx, clonePath, "worktree", "list", "--porcelain")
	if err != nil {
		return false, err
	}
	want := canonical(path)
	for _, l := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(l, "worktree "); ok && canonical(p) == want {
			return true, nil
		}
	}
	return false, nil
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
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("workspace: git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// IssueWorktrees returns the worktree paths of the issues of owner/repo that
// have one under dataDir, in issue-number order. Missing directory means none.
func IssueWorktrees(dataDir, owner, repo string) ([]string, error) {
	dir := filepath.Dir(WorktreePath(dataDir, owner, repo, 0))
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("workspace: %w", err)
	}
	type item struct {
		n    int
		path string
	}
	var items []item
	for _, e := range entries {
		var n int
		if _, err := fmt.Sscanf(e.Name(), "issue-%d", &n); err != nil || !e.IsDir() || e.Name() != fmt.Sprintf("issue-%d", n) {
			continue
		}
		items = append(items, item{n, filepath.Join(dir, e.Name())})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].n < items[j].n })
	paths := make([]string, len(items))
	for i, it := range items {
		paths[i] = it.path
	}
	return paths, nil
}
