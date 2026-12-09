// Package runner runs one `claude -p` session in a worktree in the foreground:
// it keeps claude's stream-json output in a file and records the session id
// and the final result in the worktree's session record.
package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
)

// ErrAlreadyRunning is returned when the worktree's record says a session is
// running and its runner process is alive (a Running record whose runner died
// is stale and is taken over); no second claude is started.
var ErrAlreadyRunning = errors.New("runner: a session is already running in this worktree")

// Options describes one run.
type Options struct {
	// Worktree is the directory claude runs in and whose record is updated.
	Worktree string
	// Prompt is the instruction passed to claude.
	Prompt string
	// SystemPrompt is passed with --append-system-prompt.
	SystemPrompt string
	// Resume continues the session in the worktree's record.
	Resume bool
	// Model is passed with --model when non-empty.
	Model string
}

// Args returns the arguments passed to claude. sessionID is only used when
// resume is set.
func Args(o Options, sessionID string) []string {
	args := []string{"-p", "--verbose", "--output-format", "stream-json", "--permission-mode", "auto"}
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	args = append(args, "--json-schema", result.Schema(), "--append-system-prompt", o.SystemPrompt)
	if o.Resume {
		args = append(args, "--resume", sessionID)
	}
	return append(args, o.Prompt)
}

// Run runs claude once and returns the record it left. A claude that fails is
// not an error here: it is reported as a Failed record. Errors are for what
// stopped the run from being tried or recorded at all.
func Run(ctx context.Context, o Options) (session.Record, error) {
	prev, hasPrev, err := session.Load(o.Worktree)
	if err != nil {
		return session.Record{}, err
	}
	if hasPrev && prev.State == session.Running && session.Alive(prev.PID) {
		return session.Record{}, ErrAlreadyRunning
	}
	sessionID := ""
	if o.Resume {
		if !hasPrev || prev.SessionID == "" {
			return session.Record{}, errors.New("runner: nothing to resume: the worktree has no recorded session id")
		}
		sessionID = prev.SessionID
	}
	claude, err := exec.LookPath("claude")
	if err != nil {
		return session.Record{}, fmt.Errorf("runner: %w", err)
	}

	outPath := session.OutputPath(o.Worktree)
	rec := session.Record{State: session.Running, PID: os.Getpid(), SessionID: sessionID, OutputFile: outPath}
	if err := session.Save(o.Worktree, rec); err != nil {
		return session.Record{}, err
	}
	fail := func(msg string) (session.Record, error) {
		failed := session.Record{State: session.Failed, SessionID: rec.SessionID, OutputFile: outPath, Error: msg}
		return failed, session.Save(o.Worktree, failed)
	}

	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if o.Resume {
		flags = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	}
	out, err := os.OpenFile(outPath, flags, 0o644)
	if err != nil {
		return fail("open output file: " + err.Error())
	}
	defer out.Close()

	cmd := exec.CommandContext(ctx, claude, Args(o, sessionID)...)
	cmd.Dir = o.Worktree
	stderr := &tail{max: 2048}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fail(err.Error())
	}
	if err := cmd.Start(); err != nil {
		return fail("start claude: " + err.Error())
	}

	var lastResult []byte
	r := bufio.NewReader(stdout)
	for {
		line, rerr := r.ReadBytes('\n')
		if len(line) > 0 {
			if _, werr := out.Write(line); werr != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return fail("write output file: " + werr.Error())
			}
			trimmed := bytes.TrimSpace(line)
			var head struct {
				Type      string `json:"type"`
				SessionID string `json:"session_id"`
			}
			if json.Unmarshal(trimmed, &head) == nil {
				if head.SessionID != "" && head.SessionID != rec.SessionID {
					rec.SessionID = head.SessionID
					if err := session.Save(o.Worktree, rec); err != nil {
						_ = cmd.Process.Kill()
						_ = cmd.Wait()
						return session.Record{}, err
					}
				}
				if head.Type == "result" {
					lastResult = append(lastResult[:0], trimmed...)
				}
			}
		}
		if rerr != nil {
			if rerr != io.EOF {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return fail("read claude output: " + rerr.Error())
			}
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		msg := "claude failed: " + err.Error()
		if s := strings.TrimSpace(stderr.String()); s != "" {
			msg += ": " + s
		}
		return fail(msg)
	}
	if lastResult == nil {
		return fail("claude printed no result line")
	}
	res, err := result.ParseStreamLine(lastResult)
	if err != nil {
		return fail(err.Error())
	}
	if rec.SessionID == "" {
		return fail("claude printed no session_id")
	}
	done := session.Record{State: session.Finished, SessionID: rec.SessionID, OutputFile: outPath, Result: res}
	return done, session.Save(o.Worktree, done)
}

// tail keeps the last max bytes written to it.
type tail struct {
	max int
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = t.buf[len(t.buf)-t.max:]
	}
	return len(p), nil
}

func (t *tail) String() string { return string(t.buf) }
