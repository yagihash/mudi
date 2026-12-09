// Package launch starts the session runner as a process detached from mudi's
// screen, and reads a worktree's record back as a state.Session.
//
// Starting is done by mudi running its own executable with the internal
// session subcommand in a new session (so closing the terminal does not stop
// it) with no standard streams. The runner records its own pid in the
// worktree's record; Read turns that record into a state.Session.
package launch

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
)

// SessionCommand is the internal subcommand of mudi that runs one session in
// the foreground (see Args for its flags).
const SessionCommand = "__session"

// Options describes one start. Resume continues the recorded session.
type Options struct {
	runner.Options
	// Exe is the program run as the runner; empty means mudi's own
	// executable. It is set by tests to a freshly built mudi.
	Exe string
}

// Args returns the arguments of the session subcommand for o.
func Args(o runner.Options) []string {
	args := []string{SessionCommand, "-worktree", o.Worktree, "-repo", o.Repo.String(), "-issue", strconv.Itoa(o.Issue),
		"-prompt", o.Prompt, "-system-prompt", o.SystemPrompt}
	if o.Model != "" {
		args = append(args, "-model", o.Model)
	}
	if o.Resume {
		args = append(args, "-resume")
	}
	return args
}

// Retry runs a failed session again: it resumes the recorded session when the
// record has a session id, and starts from the beginning otherwise. o.Resume
// is decided here. When the record holds a result that was not written to
// GitHub, the runner writes it again and does not run claude for it.
func Retry(o Options) error {
	rec, ok, err := session.Load(o.Worktree)
	if err != nil {
		return err
	}
	o.Resume = ok && rec.SessionID() != ""
	return Start(o)
}

// startTimeout bounds how long Start waits for the runner to record itself.
const startTimeout = 10 * time.Second

// Start starts the runner for o in the background and returns once it has
// recorded itself (or already ended), without waiting for the session. It
// returns runner.ErrAlreadyRunning when a runner is alive in the worktree, so
// calling it again for the same issue while it works starts nothing. Starts
// for one worktree are serialized by a file lock, so two callers (even in
// two mudi processes) can not both start.
func Start(o Options) error {
	if o.Worktree == "" || o.Prompt == "" || o.Repo == (config.Repo{}) || o.Issue <= 0 {
		return errors.New("launch: worktree, prompt, repo and issue are required")
	}
	exe := o.Exe
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return fmt.Errorf("launch: %w", err)
		}
	}
	if _, err := exec.LookPath("claude"); err != nil {
		return fmt.Errorf("launch: %w", err)
	}
	if err := os.MkdirAll(session.Dir(o.Worktree), 0o755); err != nil {
		return fmt.Errorf("launch: %w", err)
	}
	unlock, err := lock(o.Worktree)
	if err != nil {
		return err
	}
	defer unlock()

	prev, hasPrev, err := session.Load(o.Worktree)
	if err != nil {
		return err
	}
	if hasPrev && prev.Busy() {
		return runner.ErrAlreadyRunning
	}
	if o.Resume && (!hasPrev || prev.SessionID() == "") {
		return errors.New("launch: nothing to resume: the worktree has no recorded session id")
	}

	cmd := exec.Command(exe, Args(o.Options)...)
	cmd.Dir = o.Worktree
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch: %w", err)
	}
	pid := cmd.Process.Pid
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }() // also reaps the child

	deadline := time.After(startTimeout)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case werr := <-exited:
			if werr == nil {
				return nil
			}
			// A session that failed, or a result that could not be written,
			// is recorded as such; that is not a failure to start.
			if rec, ok, _ := session.Load(o.Worktree); ok && rec.Error() != "" {
				return nil
			}
			return fmt.Errorf("launch: runner exited before recording itself: %w", werr)
		case <-tick.C:
			if rec, ok, _ := session.Load(o.Worktree); ok && rec.PID() == pid {
				return nil
			}
		case <-deadline:
			return fmt.Errorf("launch: runner pid %s did not record itself within %s", strconv.Itoa(pid), startTimeout)
		}
	}
}

func lock(worktree string) (unlock func(), err error) {
	f, err := os.OpenFile(filepath.Join(session.Dir(worktree), "launch.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("launch: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, fmt.Errorf("launch: %w", err)
	}
	return func() { _ = f.Close() }, nil // closing releases the lock
}
