// Package launch starts the session runner as a process detached from mudi's
// screen, and reads a worktree's record back as a state.Session.
//
// Starting is done by mudi running its own executable with the internal
// session subcommand in a new session (so closing the terminal does not stop
// it); its standard input is a file with what it is asked to do (RunInput). The runner records its own pid in the
// worktree's record; Read turns that record into a state.Session.
package launch

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/runner"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/textsafe"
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

// RunInput is what a runner reads from its standard input: the user's words,
// and the issue's, are not for its arguments, which every user of the machine
// can see.
type RunInput struct {
	Prompt       string `json:"prompt"`
	SystemPrompt string `json:"system_prompt"`
}

// ReadRunInput reads the RunInput of a runner.
func ReadRunInput(r io.Reader) (in RunInput, err error) {
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return RunInput{}, fmt.Errorf("launch: what to run is not on the standard input: %w", err)
	}
	return in, nil
}

// Args returns the arguments of the session subcommand for o. Its prompts go
// in its RunInput.
func Args(o runner.Options) []string {
	args := []string{SessionCommand, "-worktree", o.Worktree, "-repo", o.Repo.String(), "-issue", strconv.Itoa(o.Issue)}
	if o.Model != "" {
		args = append(args, "-model", o.Model)
	}
	for _, l := range o.SubIssue.Labels {
		args = append(args, "-sub-issue-label", l)
	}
	for _, a := range o.SubIssue.Assignees {
		args = append(args, "-sub-issue-assignee", a)
	}
	if o.Mode.Resumes() {
		args = append(args, "-resume")
	}
	if o.Mode.Answers() {
		args = append(args, "-answer")
	}
	return args
}

// WithLock runs fn while holding what Start and the queue hold when they act
// on worktree: its launch.lock. Anything that must not race with a start (such
// as removing the worktree) reads the record and acts inside fn. It does not
// take the queue's process-wide mutex, which counts the running sessions of
// every issue: a slow fn (removing a worktree) must not keep Begin and Fill of
// the other issues waiting.
func WithLock(worktree string, fn func() error) error {
	if err := session.MakeDir(worktree); err != nil {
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
	if err := session.MakeDir(o.Worktree); err != nil {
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
	exe, err := runnerExe(o.Exe)
	if err != nil {
		return err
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

	return spawn(exe, Args(o.Options), RunInput{o.Prompt, o.SystemPrompt}, o.Worktree)
}

// runnerExe is the program to run as the runner: exe, or mudi's own executable
// when it is empty. It fails when there is no claude to run.
func runnerExe(exe string) (string, error) {
	if _, err := exec.LookPath("claude"); err != nil {
		return "", fmt.Errorf("launch: %w", err)
	}
	if exe != "" {
		return exe, nil
	}
	own, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("launch: %w", err)
	}
	return own, nil
}

// spawn runs exe with args and in as the detached runner of worktree, and returns
// once it has recorded itself (or already ended). The caller holds the
// worktree's lock.
func spawn(exe string, args []string, in RunInput, worktree string) error {
	// A request to stop left from before (the session ended on its own as it
	// was asked to stop) is not for this run.
	if err := session.ClearStop(worktree); err != nil {
		return fmt.Errorf("launch: %w", err)
	}
	text, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("launch: %w", err)
	}
	stdin, err := session.TempFile(worktree, string(text))
	if err != nil {
		return fmt.Errorf("launch: %w", err)
	}
	defer func() { _ = stdin.Close() }()
	// A file and not a pipe: the runner outlives mudi's screen.
	stderr, err := session.TempFile(worktree, "")
	if err != nil {
		return fmt.Errorf("launch: %w", err)
	}
	defer func() { _ = stderr.Close() }()
	before := touch(worktree)
	cmd := exec.Command(exe, args...)
	cmd.Dir = worktree
	cmd.Stdin, cmd.Stderr = stdin, stderr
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
			if rec, ok, _ := session.Load(worktree); ok && rec.Error() != "" && touch(worktree) != before {
				return nil
			}
			return fmt.Errorf("launch: runner exited before recording itself: %w%s", werr, said(stderr))
		case <-tick.C:
			if rec, ok, _ := session.Load(worktree); ok && rec.PID() == pid {
				return nil
			}
		case <-deadline:
			return fmt.Errorf("launch: runner pid %s did not record itself within %s", strconv.Itoa(pid), startTimeout)
		}
	}
}

// said is the end of what a runner wrote to its standard error, to be put
// after an error; empty when it wrote nothing.
func said(stderr *os.File) string {
	const most = 1024
	fi, err := stderr.Stat()
	if err != nil {
		return ""
	}
	b := make([]byte, min(fi.Size(), most))
	n, _ := stderr.ReadAt(b, max(fi.Size()-most, 0))
	text := strings.TrimSpace(textsafe.Line(strings.ToValidUTF8(string(b[:n]), "")))
	if text == "" {
		return ""
	}
	return ": " + text
}

// lock takes the worktree's launch.lock. The holder before may have removed
// the worktree (a sweep of a Done issue that is being started again): the
// lock then held is of a file that is gone, so the directory is made again and
// the lock taken again on the file that is there now.
func lock(worktree string) (unlock func(), err error) {
	path := filepath.Join(session.Dir(worktree), "launch.lock")
	for {
		if err := session.MakeDir(worktree); err != nil {
			return nil, fmt.Errorf("launch: %w", err)
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, session.FileMode)
		if err != nil {
			return nil, fmt.Errorf("launch: %w", err)
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			f.Close()
			return nil, fmt.Errorf("launch: %w", err)
		}
		held, herr := f.Stat()
		now, nerr := os.Stat(path)
		if herr == nil && nerr == nil && os.SameFile(held, now) {
			return func() { _ = f.Close() }, nil // closing releases the lock
		}
		f.Close()
		if herr != nil {
			return nil, fmt.Errorf("launch: %w", herr)
		}
	}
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
