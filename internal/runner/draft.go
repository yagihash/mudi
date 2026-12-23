package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
)

// ReadCommand is the internal subcommand of mudi that serves the one tool a
// draft's claude has (package ghread) on its standard streams.
const ReadCommand = "__github-read"

// readTool is the name claude knows that tool by: mcp__<server>__<tool>.
const readTool = "mcp__mudi__github_get"

// DraftOptions describes one run of the session that writes a new issue.
type DraftOptions struct {
	// Dir is the draft's directory: claude runs in it, and it holds the
	// session's record.
	Dir string
	// Prompt, SystemPrompt, Mode and Model are as in Options.
	Prompt       string
	SystemPrompt string
	Mode         session.Mode
	Model        string
	// Exe is the mudi that serves claude's read tool.
	Exe string
}

// DraftArgs returns the arguments passed to claude. This claude can only read,
// and only GitHub: it has no built-in tool at all (--tools ""), so there is
// no shell, no file and no web access for the user's own permission rules to
// allow; the only MCP server is mudi's, whose single tool sends GET requests;
// and anything else that would ask for permission is denied (dontAsk).
func DraftArgs(o DraftOptions, prompt string, resume bool, sessionID string) ([]string, error) {
	type server struct {
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	mcp, err := json.Marshal(map[string]map[string]server{"mcpServers": {"mudi": {o.Exe, []string{ReadCommand}}}})
	if err != nil {
		return nil, err
	}
	args := []string{"-p", "--verbose", "--output-format", "stream-json",
		"--permission-mode", "dontAsk", "--tools", "", "--disable-slash-commands",
		"--strict-mcp-config", "--mcp-config", string(mcp), "--allowedTools", readTool}
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	args = append(args, "--json-schema", result.DraftSchema(), "--append-system-prompt", o.SystemPrompt)
	if resume {
		args = append(args, "--resume", sessionID)
	}
	return append(args, "--", prompt), nil
}

// RunDraft runs the session that writes a new issue once and returns the
// record it left: Written with a result.Question or a result.Draft, Failed or
// Stopped. Nothing is written to GitHub.
func RunDraft(ctx context.Context, o DraftOptions) (session.Record, error) {
	unlock, err := lockDraft(o.Dir)
	if err != nil {
		return session.Record{}, err
	}
	defer unlock()
	prev, hasPrev, err := session.Load(o.Dir)
	if err != nil {
		return session.Record{}, err
	}
	sessionID := ""
	if o.Mode.Resumes() {
		if !hasPrev || prev.SessionID() == "" {
			return session.Record{}, errors.New("runner: nothing to resume: the draft has no recorded session id")
		}
		sessionID = prev.SessionID()
	}
	var answer session.AnswerRun
	if o.Mode.Answers() {
		if answer, err = answerRun(o.Dir, o.Prompt, prev, hasPrev); err != nil {
			return session.Record{}, err
		}
	}
	args, err := DraftArgs(o, o.Prompt, o.Mode.Resumes(), sessionID)
	if err != nil {
		return session.Record{}, err
	}
	rec, err := claudeRun{
		worktree: o.Dir,
		args:     func(string, bool, string) []string { return args },
		parse:    result.ParseDraftStreamLine,
	}.run(ctx, o.Prompt, o.Mode.Resumes(), sessionID, answer)
	if err != nil || rec.State() != session.Finished {
		return rec, err
	}
	done, err := session.NewWritten(rec.SessionID(), rec.OutputFile(), rec.Result())
	if err != nil {
		return session.Record{}, err
	}
	return done, session.Save(o.Dir, done)
}

// The runner of a draft holds a lock for as long as it lives, so whether it
// works is known for certain. The pid in the record alone is not enough here:
// after a restart of the machine another process may have it, and there is one
// draft at a time, so a draft that looks busy for ever would block the feature.

func draftLockPath(dir string) string { return filepath.Join(session.Dir(dir), "run.lock") }

// lockDraft takes the lock. DraftBusy holds it for a moment to look, so a
// lock that is taken is tried again for a while.
func lockDraft(dir string) (unlock func(), err error) {
	if err := os.MkdirAll(session.Dir(dir), 0o755); err != nil {
		return nil, fmt.Errorf("runner: %w", err)
	}
	f, err := os.OpenFile(draftLockPath(dir), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("runner: %w", err)
	}
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil // closing releases the lock
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			f.Close()
			return nil, fmt.Errorf("runner: %w", err)
		}
		if time.Now().After(end) {
			f.Close()
			return nil, ErrAlreadyRunning
		}
	}
}

// DraftBusy reports whether a runner works on the draft in dir.
func DraftBusy(dir string) bool {
	f, err := os.Open(draftLockPath(dir))
	if err != nil {
		return false
	}
	defer f.Close()
	return errors.Is(syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}
