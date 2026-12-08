// Package ghauth obtains the GitHub token of the current gh login session.
package ghauth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Runner runs an external command and returns its standard output. On a
// non-zero exit it returns an error; if the process wrote to stderr, the
// error is expected to carry it (see ExecRunner). Tests replace it.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// ExecRunner runs the command with os/exec. A failed run returns an
// *exec.ExitError-wrapping error that includes the trimmed stderr.
func ExecRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return stdout.Bytes(), fmt.Errorf("%w: %s", err, msg)
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

// Token returns the token printed by `gh auth token`, using run to execute
// gh. A nil run uses ExecRunner.
func Token(ctx context.Context, run Runner) (string, error) {
	if run == nil {
		run = ExecRunner
	}
	out, err := run(ctx, "gh", "auth", "token")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", fmt.Errorf("gh not found on PATH: install the GitHub CLI (https://cli.github.com) and run 'gh auth login': %w", err)
		}
		return "", fmt.Errorf("'gh auth token' failed: run 'gh auth login' to log in: %w", err)
	}
	token := strings.TrimSpace(string(out))
	if token == "" {
		return "", errors.New("'gh auth token' printed no token: run 'gh auth login' to log in")
	}
	return token, nil
}
