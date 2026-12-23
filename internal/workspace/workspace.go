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

	"github.com/yagihash/mudi/internal/config"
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

// EnsureClone clones url to ClonePath unless a clone is already there, and
// returns the clone's path.
func EnsureClone(ctx context.Context, dataDir string, repo config.Repo, url string) (string, error) {
	dest := ClonePath(dataDir, repo)
	if isGitRepo(ctx, dest) {
		return dest, nil
	}
	if _, err := os.Stat(dest); err == nil {
		return "", fmt.Errorf("workspace: %s exists but is not a git repository; remove or move it and retry (mudi will clone %s there again)", dest, repo)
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
//
// It repairs only this issue's worktree, never the others: a registration
// whose directory vanished is re-created over (git worktree add --force), and
// a worktree whose creation was interrupted (git still marks it locked as
// "initializing") is deleted and created again.
func EnsureWorktree(ctx context.Context, clonePath, dataDir string, repo config.Repo, n int) (string, error) {
	if err := EnsureExclude(ctx, clonePath); err != nil {
		return "", err
	}
	path := WorktreePath(dataDir, repo, n)

	entry, registered, err := findWorktree(ctx, clonePath, path)
	if err != nil {
		return "", err
	}
	addArgs := []string{"worktree", "add", "--detach"}
	if registered {
		_, statErr := os.Stat(path)
		switch {
		case entry.lockReason == "initializing":
			// A previous add was killed while checking out.
			if err := os.RemoveAll(path); err != nil {
				return "", fmt.Errorf("workspace: %w", err)
			}
			addArgs = append(addArgs, "--force", "--force")
		case errors.Is(statErr, os.ErrNotExist) && entry.locked:
			// git refuses to add over a locked registration even with --force
			// given once, and someone may have locked it on purpose.
			return "", fmt.Errorf("workspace: the worktree %s is locked (%q) and its directory is gone; mudi leaves a worktree that was locked on purpose alone: run `git -C %s worktree unlock %s` and retry", path, entry.lockReason, clonePath, path)
		case errors.Is(statErr, os.ErrNotExist):
			// Registered, directory deleted: take the registration over.
			addArgs = append(addArgs, "--force")
		case statErr != nil:
			return "", fmt.Errorf("workspace: %w", statErr)
		default:
			return path, nil
		}
	} else if entries, err := os.ReadDir(path); err == nil {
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
	if _, err := git(ctx, clonePath, append(addArgs, path)...); err != nil {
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

type worktreeEntry struct {
	// lockReason is the reason git recorded for locking the worktree, if any.
	lockReason string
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
		if reason, ok := strings.CutPrefix(l, "locked"); ok && inMatch {
			cur.locked = true
			cur.lockReason = strings.TrimSpace(reason)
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
	// The lock reason "initializing" is translated in some locales; mudi
	// compares it, so run git untranslated.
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
// inside it (the clones under repos/ and the session records), and drops its
// registration from mudi's clone of repo. It is safe to repeat and settles on
// "no worktree" from any half-removed state: nothing there, a registration
// with no directory, a directory with no registration, or a partly deleted one.
//
// The caller must make sure no session of this issue is running: this function
// does not check, and deletes the files out from under it.
//
// EnsureWorktree makes detached worktrees, so there is no branch of the issue
// to delete; creating the worktree again afterwards starts from scratch.
// Registrations of other issues whose directories are already gone may be
// pruned as a side effect; EnsureWorktree re-creates over those anyway.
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
