// Package runner runs one `claude -p` session in a worktree in the foreground:
// it keeps claude's stream-json output in a file, records the session id and
// the final result in the worktree's session record, and then writes the
// result to the management repository's issue. The writing is done here, in
// the runner process, so it goes on when mudi's screen is closed.
package runner

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
)

// ErrAlreadyRunning is returned when the worktree's record says a session is
// running and its runner process is alive (a Running record whose runner died
// is stale and is taken over); no second claude is started.
var ErrAlreadyRunning = errors.New("runner: a session is already running in this worktree")

// Publisher is what the runner writes to the management repository.
// *github.Client is the implementation; every write is safe to repeat.
type Publisher interface {
	AddLabels(ctx context.Context, repo config.Repo, n int, labels []string) error
	AddComment(ctx context.Context, repo config.Repo, n int, key, body string) (bool, error)
	CreateSubIssue(ctx context.Context, repo config.Repo, parent int, key, title, body string) (string, error)
}

// Options describes one run.
type Options struct {
	// Repo and Issue name the management repository and the issue the
	// session handles; its result is written there.
	Repo  config.Repo
	Issue int
	// GitHub writes the result. It may be nil when nothing is written.
	GitHub Publisher
	// Worktree is the directory claude runs in and whose record is updated.
	Worktree string
	// Prompt is the instruction passed to claude.
	Prompt string
	// SystemPrompt is passed with --append-system-prompt.
	SystemPrompt string
	// Resume continues the session in the worktree's record.
	Resume bool
	// Answer says Prompt is the user's answer to the session's question, not
	// an instruction; it is recorded for the Session log. It needs Resume.
	Answer bool
	// Model is passed with --model when non-empty.
	Model string
}

// Args returns the arguments passed to claude. sessionID is only used when
// resume is set.
func Args(o Options, prompt string, resume bool, sessionID string) []string {
	args := []string{"-p", "--verbose", "--output-format", "stream-json", "--permission-mode", "auto"}
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	args = append(args, "--json-schema", result.Schema(), "--append-system-prompt", o.SystemPrompt)
	if resume {
		args = append(args, "--resume", sessionID)
	}
	return append(args, prompt)
}

// Run runs a session and returns the record it left. A claude that fails is
// not an error here: it is reported as a Failed record, and a result that
// could not be written as a Finished record with an Error. Errors are for what
// stopped the run from being tried or recorded at all.
//
// A Finished record whose runner is gone is a result that was not written:
// Run then writes it without running claude, whatever o asks.
func Run(ctx context.Context, o Options) (session.Record, error) {
	if o.Answer && !o.Resume {
		return session.Record{}, errors.New("runner: an answer continues a recorded session")
	}
	prev, hasPrev, err := session.Load(o.Worktree)
	if err != nil {
		return session.Record{}, err
	}
	if hasPrev && prev.Busy() {
		return session.Record{}, ErrAlreadyRunning
	}
	if hasPrev && prev.State() == session.Finished {
		owned, err := session.NewFinished(os.Getpid(), prev.SessionID(), prev.OutputFile(), prev.Result())
		if err != nil {
			return session.Record{}, err
		}
		if err := session.Save(o.Worktree, owned); err != nil {
			return session.Record{}, err
		}
		return o.deliver(ctx, owned)
	}
	sessionID := ""
	if o.Resume {
		if !hasPrev || prev.SessionID() == "" {
			return session.Record{}, errors.New("runner: nothing to resume: the worktree has no recorded session id")
		}
		sessionID = prev.SessionID()
	}
	var answer answerRun
	if o.Answer {
		if answer, err = o.answerRun(prev, hasPrev); err != nil {
			return session.Record{}, err
		}
	}
	rec, err := o.runClaude(ctx, o.Prompt, o.Resume, sessionID, answer)
	if err != nil || rec.State() != session.Finished {
		return rec, err
	}
	return o.deliver(ctx, rec)
}

// answerRun is the user's answer a run is started for: its number in the
// answers file and its text. The zero value is a run that is not for an
// answer (an instruction, or the automatic continuation after sub-issues).
type answerRun struct {
	seq  int
	text string
}

// answerRun numbers o.Prompt, the user's answer. It gets the number of the
// answer a run that did not get to its end was started for (the record says
// that run failed or stopped midway: a Running record whose runner is gone)
// when that answer is recorded with these same words: the log then keeps one
// "you" line. Otherwise it is the next number, so the same words after a run
// that ended with a result (a new round), or after a run that died before it
// recorded its answer, are an answer of their own.
func (o Options) answerRun(prev session.Record, hasPrev bool) (answerRun, error) {
	answers, err := session.LoadAnswers(o.Worktree)
	if err != nil {
		return answerRun{}, err
	}
	next := 1
	for _, a := range answers {
		if a.Seq >= next {
			next = a.Seq + 1
		}
	}
	if hasPrev && prev.AnswerSeq() > 0 {
		for _, a := range answers {
			if a.Seq == prev.AnswerSeq() && a.Text == o.Prompt {
				return answerRun{seq: a.Seq, text: o.Prompt}, nil
			}
		}
	}
	return answerRun{seq: next, text: o.Prompt}, nil
}

// maxSubIssueRounds bounds how many times one run creates sub-issues and
// resumes claude, so a session that keeps proposing them does not go on
// forever. A retry counts again from zero.
const maxSubIssueRounds = 5

// deliver writes the result of a Finished record, owned by this process, to
// GitHub and records that it is written. When the result is sub_issues, it
// creates them, resumes the same session with their URLs, and goes on with
// the result of that, in this same process. A write that fails is recorded on
// the Finished record (no runner, with the reason), which is what a retry picks
// up. Every write is safe to repeat, so the retry does not double anything.
func (o Options) deliver(ctx context.Context, rec session.Record) (session.Record, error) {
	for round := 0; ; round++ {
		sub, isSub := rec.Result().(result.SubIssues)
		if !isSub {
			break
		}
		next, err := o.resumeWithSubIssues(ctx, rec, sub, round)
		if err != nil {
			return o.writeFailed(rec, err)
		}
		if next.State() != session.Finished {
			return next, nil // claude failed; the record says so
		}
		rec = next
	}
	if err := o.write(ctx, rec); err != nil {
		return o.writeFailed(rec, err)
	}
	written, err := session.NewWritten(rec.SessionID(), rec.OutputFile(), rec.Result())
	if err != nil {
		return session.Record{}, err
	}
	return written, session.Save(o.Worktree, written)
}

// writeFailed records that the result of rec was not written, and why.
func (o Options) writeFailed(rec session.Record, cause error) (session.Record, error) {
	failed, err := session.NewWriteFailed(rec.SessionID(), rec.OutputFile(), rec.Result(), cause.Error())
	if err != nil {
		return session.Record{}, err
	}
	return failed, session.Save(o.Worktree, failed)
}

// resumeWithSubIssues creates the sub-issues of the result as sub-issues of
// the issue, and resumes the session with their URLs. The key of each is made
// from the session id, its place and its text, so a repeat finds the one made
// before.
func (o Options) resumeWithSubIssues(ctx context.Context, rec session.Record, sub result.SubIssues, round int) (session.Record, error) {
	if round >= maxSubIssueRounds {
		return session.Record{}, fmt.Errorf("claude proposed sub-issues %d times in a row", maxSubIssueRounds+1)
	}
	if o.GitHub == nil {
		return session.Record{}, errors.New("no GitHub client")
	}
	urls := make([]string, 0, len(sub.Issues))
	for i, s := range sub.Issues {
		key := markKey("sub", rec.SessionID(), strconv.Itoa(i), s.Title, s.Body)
		u, err := o.GitHub.CreateSubIssue(ctx, o.Repo, o.Issue, key, s.Title, s.Body)
		if err != nil {
			return session.Record{}, err
		}
		urls = append(urls, u)
	}
	next, err := o.runClaude(ctx, subIssuesPrompt(urls), true, rec.SessionID(), answerRun{})
	if err != nil {
		return session.Record{}, err
	}
	return next, nil
}

// subIssuesPrompt tells claude where its sub-issues are. The URLs come from
// GitHub; control characters are dropped so one can not add lines.
func subIssuesPrompt(urls []string) string {
	var sb strings.Builder
	sb.WriteString("The sub-issues you proposed were created, in the order you proposed them:\n")
	for _, u := range urls {
		sb.WriteString("- " + strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, u) + "\n")
	}
	sb.WriteString("Continue with the issue.")
	return sb.String()
}

// write does the GitHub writes of a result. An ordinary question has none; a
// plan is written as a comment, so the issue shows what was proposed.
func (o Options) write(ctx context.Context, rec session.Record) error {
	switch r := rec.Result().(type) {
	case result.Done:
		return o.writeDone(ctx, rec.SessionID(), r)
	case result.Question:
		if r.Plan {
			if o.GitHub == nil {
				return errors.New("no GitHub client")
			}
			_, err := o.GitHub.AddComment(ctx, o.Repo, o.Issue, planKey(rec.SessionID(), r.Text), r.Text)
			return err
		}
	}
	return nil
}

// planKey is the key of a plan's comment: the same plan of the same session
// is written once, and another plan of that session is another comment. The
// user's answer to a plan is not written to GitHub.
func planKey(sessionID, plan string) string { return markKey("plan", sessionID, plan) }

// writeDone adds the labels claude returned and writes its comment. The
// comment's mark depends on the session and the text, so doing it again
// writes nothing new, and a later done of the same session (after a rework)
// with another comment is written.
func (o Options) writeDone(ctx context.Context, sessionID string, d result.Done) error {
	if o.GitHub == nil {
		return errors.New("no GitHub client")
	}
	if err := o.GitHub.AddLabels(ctx, o.Repo, o.Issue, d.Labels); err != nil {
		return err
	}
	if strings.TrimSpace(d.Comment) == "" {
		return nil
	}
	_, err := o.GitHub.AddComment(ctx, o.Repo, o.Issue, markKey("done", sessionID, d.Comment), d.Comment)
	return err
}

// markKey makes the key of a hidden mark from the session id and the parts of
// what is written, so the same write has the same key and a different one a
// different key. It is a hash because the parts are free text.
func markKey(kind string, parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s\n", len(p), p)
	}
	return kind + ":" + hex.EncodeToString(h.Sum(nil)[:16])
}

// runClaude runs claude once with prompt, resuming sessionID when resume is
// set, and records the outcome. It returns a Failed record when claude fails,
// and a Finished record owned by this process when it ends with a result.
//
// answer is the user's answer to record for the Session log (the zero value
// when prompt is not one, as with the automatic continuation after
// sub-issues). Its number is saved in the records of this run, and the answer
// is written after the Running record is saved, so a run that died before that
// leaves no answer, and a run for an answer already written does not write it
// again. A start that is not a resume begins a new
// session, so the answers and times of the old one are dropped with its output.
func (o Options) runClaude(ctx context.Context, prompt string, resume bool, sessionID string, answer answerRun) (session.Record, error) {
	claude, err := exec.LookPath("claude")
	if err != nil {
		return session.Record{}, fmt.Errorf("runner: %w", err)
	}
	outPath := session.OutputPath(o.Worktree)
	running := func(id string) (session.Record, error) {
		r, err := session.NewRunning(os.Getpid(), id, outPath)
		if err != nil || answer.seq == 0 {
			return r, err
		}
		return r.ForAnswer(answer.seq)
	}
	rec, err := running(sessionID)
	if err != nil {
		return session.Record{}, err
	}
	if err := session.Save(o.Worktree, rec); err != nil {
		return session.Record{}, err
	}
	fail := func(msg string) (session.Record, error) {
		failed, err := session.NewFailed(rec.SessionID(), outPath, msg)
		if err == nil && answer.seq > 0 {
			failed, err = failed.ForAnswer(answer.seq)
		}
		if err != nil {
			return session.Record{}, err
		}
		return failed, session.Save(o.Worktree, failed)
	}

	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if resume {
		flags = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	} else if err := os.Remove(session.AnswersPath(o.Worktree)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail("remove old answers: " + err.Error())
	}
	out, err := os.OpenFile(outPath, flags, 0o644)
	if err != nil {
		return fail("open output file: " + err.Error())
	}
	defer out.Close()
	timeFlags := os.O_WRONLY | os.O_CREATE | os.O_APPEND
	if !resume {
		timeFlags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	times, err := os.OpenFile(session.TimesPath(o.Worktree), timeFlags, 0o644)
	if err != nil {
		return fail("open times file: " + err.Error())
	}
	defer times.Close()
	offset, err := out.Seek(0, io.SeekEnd)
	if err != nil {
		return fail("output file: " + err.Error())
	}
	if answer.seq > 0 {
		if err := session.AppendAnswer(o.Worktree, session.Answer{Seq: answer.seq, At: time.Now().UTC(), Text: answer.text}); err != nil {
			return fail("record answer: " + err.Error())
		}
	}

	cmd := exec.CommandContext(ctx, claude, Args(o, prompt, resume, sessionID)...)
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
			// The time only helps the log; failing to write it does not stop
			// the session.
			_ = session.AppendLineTime(times, offset, time.Now())
			offset += int64(len(line))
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
				if head.SessionID != "" && head.SessionID != rec.SessionID() {
					if err := checkSessionID(head.SessionID); err != nil {
						_ = cmd.Process.Kill()
						_ = cmd.Wait()
						return fail("claude printed an unusable session_id: " + err.Error())
					}
					next, err := running(head.SessionID)
					if err == nil {
						err = session.Save(o.Worktree, next)
					}
					if err != nil {
						_ = cmd.Process.Kill()
						_ = cmd.Wait()
						return session.Record{}, err
					}
					rec = next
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
		if s := strings.TrimSpace(result.Sanitize(stderr.String())); s != "" {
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
	if rec.SessionID() == "" {
		return fail("claude printed no session_id")
	}
	done, err := session.NewFinished(os.Getpid(), rec.SessionID(), outPath, res)
	if err != nil {
		return session.Record{}, err
	}
	return done, session.Save(o.Worktree, done)
}

// maxSessionIDLen bounds the length of a session id taken from claude.
const maxSessionIDLen = 128

// checkSessionID checks a session id read from claude's output, once, where it
// is read. It is later passed to `--resume` and used in keys, so it must not be
// empty, hold control or direction-changing characters, or start with "-"
// (which would read as a flag), and must be short.
func checkSessionID(id string) error {
	switch {
	case id == "":
		return errors.New("empty")
	case len(id) > maxSessionIDLen:
		return fmt.Errorf("longer than %d bytes", maxSessionIDLen)
	case strings.HasPrefix(id, "-"):
		return errors.New("starts with \"-\"")
	case !utf8.ValidString(id):
		return errors.New("not valid UTF-8")
	case strings.IndexFunc(id, result.IsUnsafeRune) >= 0:
		return errors.New("holds a control or direction-changing character")
	}
	return nil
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
