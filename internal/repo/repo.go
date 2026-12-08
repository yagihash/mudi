// Package repo locates the local clone of a GitHub repository following the
// ghq convention, cloning it with gh when it does not exist yet.
package repo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yagihash/mudi/internal/ghauth"
)

// Locate returns the path of the local clone of owner/name at
// <root>/github.com/<owner>/<name>. If root is empty, `ghq root` is used.
// A missing clone is created with `gh repo clone`. An existing path that is
// not a git working tree is an error and is left untouched. A nil run uses
// ghauth.ExecRunner.
func Locate(ctx context.Context, run ghauth.Runner, root, owner, name string) (string, error) {
	if run == nil {
		run = ghauth.ExecRunner
	}
	if owner == "" || name == "" || strings.ContainsAny(owner+name, `/\`) || owner == ".." || name == ".." || owner == "." || name == "." {
		return "", fmt.Errorf("invalid repository %q/%q", owner, name)
	}
	if root == "" {
		out, err := run(ctx, "ghq", "root")
		if err != nil {
			return "", fmt.Errorf("find the ghq root (install ghq or set the root explicitly): %w", err)
		}
		root = strings.TrimSpace(string(out))
		if root == "" {
			return "", fmt.Errorf("ghq root returned no path")
		}
	}
	path := filepath.Join(root, "github.com", owner, name)

	_, err := os.Stat(filepath.Join(path, ".git"))
	switch {
	case err == nil:
		return path, nil
	case !os.IsNotExist(err):
		return "", fmt.Errorf("check %s: %w", path, err)
	}
	if _, err := os.Stat(path); err == nil {
		return "", fmt.Errorf("%s exists but is not a git working tree (a clone that stopped midway leaves this; delete the directory by hand and try again)", path)
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("check %s: %w", path, err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("create parent of %s: %w", path, err)
	}
	if _, err := run(ctx, "gh", "repo", "clone", owner+"/"+name, path); err != nil {
		return "", fmt.Errorf("clone %s/%s into %s: %w", owner, name, path, err)
	}
	return path, nil
}
