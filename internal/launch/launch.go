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

// ErrRejected is returned when something is started over a record of a plan
// the user rejected: that session is ended, and nothing resumes it.
var ErrRejected = errors.New("launch: the plan was rejected; the session is not started again")

var errNothingToResume = errors.New("launch: nothing to resume: the worktree has no recorded session id")

// ErrQueued is returned by Start when the worktree's session waits in the
// queue: starting it is the queue's job (Queue.Fill), which keeps to the limit
// of sessions running at once. Start does not take the place from the queue.
var ErrQueued = errors.New("launch: the session is queued; the queue starts it")

// Options describes one start. Mode says whether it continues the recorded
// session and whether Prompt is the user's answer to its question.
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
	if o.Mode.Resumes() {
		args = append(args, "-resume")
	}
	if o.Mode.Answers() {
		args = append(args, "-answer")
	}
	return args
}

// Retry runs a failed session again: it resumes the recorded session when the
// record has a session id, and starts from the beginning otherwise. o.Mode
// is decided here. When the record holds a result that was not written to
// GitHub, the runner writes it again and does not run claude for it.
//
// o.Mode says whether o.Prompt is a user's answer. The caller knows: the
// prompt of a session that failed before its first answer is the instruction,
// which the Session log must not show as something the user said. Retry runs
// an answer again as the same answer (the log keeps one line for it), and an
// answer needs a recorded session to continue; a fresh start has none.
func Retry(o Options) error {
	o, err := retryMode(o)
	if err != nil {
		return err
	}
	return Start(o)
}

// retryMode decides o.Mode for running the failed session of o.Worktree again.
func retryMode(o Options) (Options, error) {
	rec, ok, err := session.Load(o.Worktree)
	if err != nil {
		return o, err
	}
	o.Mode, err = session.RetryMode(rec, ok, o.Mode)
	return o, err
}

// WithLock runs fn while holding what Start and the queue hold when they act
// on worktree: its launch.lock. Anything that must not race with a start (such
// as removing the worktree) reads the record and acts inside fn. It does not
// take the queue's process-wide mutex, which counts the running sessions of
// every issue: a slow fn (removing a worktree) must not keep Begin and Fill of
// the other issues waiting.
func WithLock(worktree string, fn func() error) error {
	if err := os.MkdirAll(session.Dir(worktree), 0o755); err != nil {
		return fmt.Errorf("launch: %w", err)
	}
	unlock, err := lock(worktree)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

// startTimeout bounds how long Start waits for the runner to record itself.
const startTimeout = 10 * time.Second

// Start starts the runner for o in the background and returns once it has
// recorded itself (or already ended), without waiting for the session. It
// returns runner.ErrAlreadyRunning when a runner is alive in the worktree, so
// calling it again for the same issue while it works starts nothing. Starts
// for one worktree are serialized by a file lock, so two callers (even in
// two mudi processes) can not both start.
func Start(o Options) error { return start(o, false) }

// start is Start; fromQueue says the queue is starting a session it holds, the
// only case that may start over a queued record. It takes the worktree's lock
// and reads the record under it.
func start(o Options, fromQueue bool) error {
	if err := o.check(); err != nil {
		return err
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
	return startLocked(o, prev, hasPrev, fromQueue)
}

// check says whether o holds what a start needs.
func (o Options) check() error {
	if o.Worktree == "" || o.Prompt == "" || o.Repo == (config.Repo{}) || o.Issue <= 0 {
		return errors.New("launch: worktree, prompt, repo and issue are required")
	}
	return nil
}

// startLocked is start with the worktree's lock held and prev its record. It
// is the one place that decides what a start does to the record it finds: a
// live runner is not started over, a queued session only by the queue, a
// rejected plan not at all, and a run that resumes needs a session id.
func startLocked(o Options, prev session.Record, hasPrev, fromQueue bool) error {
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
	if hasPrev && prev.Busy() {
		return runner.ErrAlreadyRunning
	}
	if hasPrev && prev.State() == session.Queued && !fromQueue {
		return ErrQueued
	}
	if hasPrev && prev.State() == session.Rejected {
		return ErrRejected
	}
	if o.Mode.Resumes() && (!hasPrev || prev.SessionID() == "") {
		return errNothingToResume
	}

	before := touch(o.Worktree)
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
			// is recorded as such; that is not a failure to start. The record
			// must be one this runner wrote: an error left by an earlier run
			// says nothing about this one.
			if rec, ok, _ := session.Load(o.Worktree); ok && rec.Error() != "" && touch(o.Worktree) != before {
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

// stamp identifies one write of a record: the record is replaced atomically,
// so a write is a new file, with its own identity, time and size.
type stamp struct {
	exists bool
	mtime  time.Time
	size   int64
	ino    uint64
}

// touch is the stamp of the record of a worktree now. Two equal stamps mean the
// record was not written in between.
func touch(worktree string) stamp {
	fi, err := os.Stat(session.Path(worktree))
	if err != nil {
		return stamp{}
	}
	st := stamp{exists: true, mtime: fi.ModTime(), size: fi.Size()}
	if sys, ok := fi.Sys().(*syscall.Stat_t); ok {
		st.ino = sys.Ino
	}
	return st
}
