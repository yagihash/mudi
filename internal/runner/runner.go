// Package runner runs one `claude -p` session in a worktree in the foreground
// (Run), or one that writes a new issue in the draft's directory (RunDraft):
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
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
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
	CreateSubIssue(ctx context.Context, repo config.Repo, parent int, key, title, body string, extra config.IssueFields) (string, error)
	// SetIssueStatus gives the issue, and its open sub-issues, a status.
	SetIssueStatus(ctx context.Context, repo config.Repo, n int, s state.IssueStatus) error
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
	// SystemPrompt is passed with --append-system-prompt-file.
	SystemPrompt string
	// Mode says whether the run continues the session in the worktree's
	// record, and whether Prompt is the user's answer to its question (not an
	// instruction); an answer is recorded for the Session log.
	Mode session.Mode
	// Model is passed with --model when non-empty.
	Model string
	// SubIssue is what each sub-issue the session proposes is created with.
	SubIssue config.IssueFields
	// StateOf turns a record of the worktree into a state.Session
	// (launch.FromRecord), to set the issue's status after the run. When it
	// is nil the status is set only when claude starts.
	StateOf func(session.Record) (state.Session, error)
}

// Args returns the arguments passed to claude. sessionID is only used when
// resume is set. The prompt is claude's standard input, and the system prompt
// a file (claudeRun.run writes it): every user of the machine can see the
// arguments of a process.
func Args(o Options, resume bool, sessionID string) []string {
	args := []string{"-p", "--verbose", "--output-format", "stream-json", "--permission-mode", "auto"}
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	args = append(args, "--json-schema", result.Schema(), "--append-system-prompt-file", session.SystemPromptPath("")) // claude runs in the worktree
	if resume {
		args = append(args, "--resume", sessionID)
	}
	return args
}

// Run runs a session and returns the record it left. A claude that fails is
// not an error here: it is reported as a Failed record, and a result that
// could not be written as a Finished record with an Error. Errors are for what
// stopped the run from being tried or recorded at all.
//
// A Finished record whose runner is gone is a result that was not written:
// Run then writes it without running claude, whatever o asks.
func Run(ctx context.Context, o Options) (session.Record, error) {
	prev, hasPrev, err := session.Load(o.Worktree)
	if err != nil {
		return session.Record{}, err
	}
	if hasPrev && prev.Busy() {
		return session.Record{}, ErrAlreadyRunning
	}
	// From here to its end the runner holds the lock that tells it lives. The
	// lock is taken before the first record is written, so no record names a
	// runner that does not hold it. The record is read again with the lock
	// held: until then another runner may have written it. Busy is not asked
	// of that one, because the lock it would see held is this runner's own.
	unlock, err := lockRun(o.Worktree)
	if err != nil {
		return session.Record{}, err
	}
	defer unlock()
	if prev, hasPrev, err = session.Load(o.Worktree); err != nil {
		return session.Record{}, err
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
	if o.Mode.Resumes() {
		if !hasPrev || prev.SessionID() == "" {
			return session.Record{}, errors.New("runner: nothing to resume: the worktree has no recorded session id")
		}
		sessionID = prev.SessionID()
	}
	var answer session.AnswerRun
	if o.Mode.Answers() {
		if answer, err = answerRun(o.Worktree, o.Prompt, prev, hasPrev); err != nil {
			return session.Record{}, err
		}
	}
	rec, err := o.runClaude(ctx, o.Prompt, o.Mode.Resumes(), sessionID, answer)
	if err != nil || rec.State() != session.Finished {
		return rec, err
	}
	return o.deliver(ctx, rec)
}

// answerRun (the zero session.AnswerRun is a run that is not for an answer: an
// instruction, or the automatic continuation after sub-issues) numbers
// prompt, the user's answer. It gets the number of the answer a run that
// did not get to its end was started for (the record says that run failed or
// stopped midway: a Running record whose runner is gone) when that answer is
// recorded with these same words: the log then keeps one "you" line.
// Otherwise it is the next number, so the same words after a run that ended
// with a result (a new round), or after a run that died before it recorded its
// answer, are an answer of their own.
func answerRun(worktree, prompt string, prev session.Record, hasPrev bool) (session.AnswerRun, error) {
	answers, err := session.LoadAnswers(worktree)
	if err != nil {
		return session.AnswerRun{}, err
	}
	next := 1
	for _, a := range answers {
		if a.Seq >= next {
			next = a.Seq + 1
		}
	}
	if hasPrev && prev.Answer().Seq() > 0 {
		for _, a := range answers {
			if a.Seq == prev.Answer().Seq() && a.Text == prompt {
				return session.NewAnswerRun(a.Seq, prompt)
			}
		}
	}
	return session.NewAnswerRun(next, prompt)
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
		if session.StopRequested(o.Worktree) {
			// The user stopped the session: its sub-issues are not created
			// and it is not resumed.
			appendNotice(o.Worktree, stoppedNotice)
			return recordStopped(o.Worktree, rec.SessionID())
		}
		next, err := o.resumeWithSubIssues(ctx, rec, sub, round)
		if err != nil {
			return o.writeFailed(ctx, rec, err)
		}
		if next.State() != session.Finished {
			return next, nil // claude failed; the record says so
		}
		rec = next
	}
	if err := o.write(ctx, rec); err != nil {
		return o.writeFailed(ctx, rec, err)
	}
	written, err := session.NewWritten(rec.SessionID(), rec.OutputFile(), rec.Result())
	if err != nil {
		return session.Record{}, err
	}
	o.statusAfter(ctx, written)
	return written, session.Save(o.Worktree, written)
}

// writeFailed records that the result of rec was not written, and why.
func (o Options) writeFailed(ctx context.Context, rec session.Record, cause error) (session.Record, error) {
	failed, err := session.NewWriteFailed(rec.SessionID(), rec.OutputFile(), rec.Result(), cause.Error())
	if err != nil {
		return session.Record{}, err
	}
	o.statusAfter(ctx, failed)
	return failed, session.Save(o.Worktree, failed)
}

// stoppedNotice is the line the Session log shows for a session the user
// stopped.
const stoppedNotice = "the session was stopped by the user"

// recordStopped records that the user stopped the session, and drops the
// request to stop, which is answered. Nothing is written to GitHub.
func recordStopped(worktree, sessionID string) (session.Record, error) {
	rec, err := session.NewStopped(sessionID, session.OutputPath(worktree))
	if err != nil {
		return session.Record{}, err
	}
	if err := session.Save(worktree, rec); err != nil {
		return session.Record{}, err
	}
	// A request left behind does no harm: the next start drops it.
	_ = session.ClearStop(worktree)
	return rec, nil
}

// statusTimeout bounds the GitHub calls of one status change, so a slow
// GitHub holds a run back only this long.
const statusTimeout = 30 * time.Second

// setStatus gives the issue the status state.IssueStatusOf decides for s. A
// failure does not stop the run: it comes back as a line for the session log
// (empty when there is none). The record that made the change is saved after
// this, so the next run can not start before it is done.
func (o Options) setStatus(ctx context.Context, s state.Session) (notice string) {
	st := state.IssueStatusOf(s)
	if o.GitHub == nil || st == state.StatusUnchanged {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	if err := o.GitHub.SetIssueStatus(ctx, o.Repo, o.Issue, st); err != nil {
		return "mudi could not set the issue status: " + err.Error()
	}
	return ""
}

// statusAfter sets the issue's status for rec, the record a run ends with,
// and notes a failure in the session log.
func (o Options) statusAfter(ctx context.Context, rec session.Record) {
	if o.StateOf == nil || o.GitHub == nil {
		return
	}
	s, err := o.StateOf(rec)
	notice := ""
	if err != nil {
		notice = "mudi could not set the issue status: " + err.Error()
	} else {
		notice = o.setStatus(ctx, s)
	}
	if notice != "" {
		appendNotice(o.Worktree, notice)
	}
}

// appendNotice adds a notice to the end of the output file of worktree, which
// the Session log shows. It only helps the log, so a failure is ignored.
func appendNotice(worktree, text string) {
	out, err := os.OpenFile(session.OutputPath(worktree), os.O_WRONLY|os.O_CREATE|os.O_APPEND, session.FileMode)
	if err != nil {
		return
	}
	defer out.Close()
	times, err := os.OpenFile(session.TimesPath(worktree), os.O_WRONLY|os.O_CREATE|os.O_APPEND, session.FileMode)
	if err != nil {
		return
	}
	defer times.Close()
	offset, err := out.Seek(0, io.SeekEnd)
	if err != nil {
		return
	}
	writeNotice(out, times, &offset, text)
}

// writeNotice writes a notice line at offset of the output file out, with its
// time in times, and moves offset past what was written.
func writeNotice(out, times *os.File, offset *int64, text string) {
	line, err := json.Marshal(struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}{"mudi_notice", textsafe.Line(text)})
	if err != nil {
		return
	}
	_ = session.AppendLineTime(times, *offset, time.Now())
	n, _ := out.Write(append(line, '\n'))
	*offset += int64(n)
}

// resumeWithSubIssues creates the sub-issues of the result as sub-issues of
// the issue, and resumes the session with their URLs. The key of each is made
// from the session id, the user's answers so far (subIssueRun), its place and
// its text, so a repeat finds the one made before.
func (o Options) resumeWithSubIssues(ctx context.Context, rec session.Record, sub result.SubIssues, round int) (session.Record, error) {
	if round >= maxSubIssueRounds {
		return session.Record{}, fmt.Errorf("claude proposed sub-issues %d times in a row", maxSubIssueRounds+1)
	}
	if o.GitHub == nil {
		return session.Record{}, errors.New("no GitHub client")
	}
	parts, err := o.subIssueRun(rec.SessionID())
	if err != nil {
		return session.Record{}, err
	}
	urls := make([]string, 0, len(sub.Issues))
	for i, s := range sub.Issues {
		key := markKey("sub", append(append([]string{}, parts...), strconv.Itoa(i), s.Title, s.Body)...)
		u, err := o.GitHub.CreateSubIssue(ctx, o.Repo, o.Issue, key, s.Title, s.Body, o.SubIssue)
		if err != nil {
			return session.Record{}, err
		}
		urls = append(urls, u)
	}
	next, err := o.runClaude(ctx, subIssuesPrompt(urls), true, rec.SessionID(), session.AnswerRun{})
	if err != nil {
		return session.Record{}, err
	}
	return next, nil
}

// subIssueRun gives the first parts of the key of a sub-issue: the session id
// and, once the user has answered the session, the highest number of their
// answers. Sub-issues may be proposed again after a follow-up (an answer), so
// one proposed later with the same text as an earlier one (redoing a pull
// request that was closed) is a new sub-issue, not the old one, which may be
// closed. Within one run the number stays the same, and so it does when the
// run is retried, which adds no answer: a repeat finds the sub-issue made
// before. Before any answer the key is the session id alone, as it was
// before answers counted.
func (o Options) subIssueRun(sessionID string) ([]string, error) {
	answers, err := session.LoadAnswers(o.Worktree)
	if err != nil {
		return nil, fmt.Errorf("read answers: %w", err)
	}
	last := 0
	for _, a := range answers {
		last = max(last, a.Seq)
	}
	if last == 0 {
		return []string{sessionID}, nil
	}
	return []string{sessionID, "answer:" + strconv.Itoa(last)}, nil
}

// subIssuesPrompt tells claude where its sub-issues are. The URLs come from
// GitHub; control characters are dropped so one can not add lines.
func subIssuesPrompt(urls []string) string {
	var sb strings.Builder
	sb.WriteString("The sub-issues you proposed were created, in the order you proposed them:\n")
	for _, u := range urls {
		sb.WriteString("- " + textsafe.Line(u) + "\n")
	}
	sb.WriteString("Continue with the issue.")
	return sb.String()
}

// write does the GitHub writes of a result. Only a done has any: a question,
// plan or not, writes nothing (a plan is shown on mudi's screen only).
func (o Options) write(ctx context.Context, rec session.Record) error {
	if d, ok := rec.Result().(result.Done); ok {
		return o.writeDone(ctx, rec.SessionID(), d)
	}
	return nil
}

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

// claudeRun is what differs between the kinds of session run runs: one that
// handles an issue (Options) and one that writes a new issue (DraftOptions).
type claudeRun struct {
	// worktree is the directory claude runs in, which holds the record.
	worktree string
	args     func(resume bool, sessionID string) []string
	// systemPrompt is what is written to session.SystemPromptPath for claude.
	systemPrompt string
	// parse reads claude's final result line.
	parse func(line []byte) (result.Result, error)
	// starting, when set, is called just before claude starts; what it
	// returns is a line for the session log (empty for none).
	starting func(ctx context.Context) string
}

// runClaude is claudeRun.run for a session that handles an issue.
func (o Options) runClaude(ctx context.Context, prompt string, resume bool, sessionID string, answer session.AnswerRun) (session.Record, error) {
	return claudeRun{
		worktree: o.Worktree,
		args: func(resume bool, sessionID string) []string {
			return Args(o, resume, sessionID)
		},
		systemPrompt: o.SystemPrompt,
		parse:        result.ParseStreamLine,
		// The issue is in progress from here on. Sub-issues created just
		// before a resume get the status here as well.
		starting: func(ctx context.Context) string { return o.setStatus(ctx, state.Running()) },
	}.run(ctx, prompt, resume, sessionID, answer)
}

// run runs claude once with prompt, resuming sessionID when resume is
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
func (c claudeRun) run(ctx context.Context, prompt string, resume bool, sessionID string, answer session.AnswerRun) (session.Record, error) {
	claude, err := exec.LookPath("claude")
	if err != nil {
		return session.Record{}, fmt.Errorf("runner: %w", err)
	}
	outPath := session.OutputPath(c.worktree)
	running := func(id string) (session.Record, error) {
		if answer.Seq() == 0 {
			return session.NewRunning(os.Getpid(), id, outPath)
		}
		return session.NewRunningForAnswer(os.Getpid(), id, outPath, answer)
	}
	rec, err := running(sessionID)
	if err != nil {
		return session.Record{}, err
	}
	if err := session.Save(c.worktree, rec); err != nil {
		return session.Record{}, err
	}
	fail := func(msg string) (session.Record, error) {
		var failed session.Record
		var err error
		if answer.Seq() > 0 {
			failed, err = session.NewFailedForAnswer(rec.SessionID(), outPath, msg, answer)
		} else {
			failed, err = session.NewFailed(rec.SessionID(), outPath, msg)
		}
		if err != nil {
			return session.Record{}, err
		}
		return failed, session.Save(c.worktree, failed)
	}

	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if resume {
		flags = os.O_WRONLY | os.O_CREATE | os.O_APPEND
	} else if err := os.Remove(session.AnswersPath(c.worktree)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail("remove old answers: " + err.Error())
	}
	out, err := os.OpenFile(outPath, flags, session.FileMode)
	if err != nil {
		return fail("open output file: " + err.Error())
	}
	defer out.Close()
	timeFlags := os.O_WRONLY | os.O_CREATE | os.O_APPEND
	if !resume {
		timeFlags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	times, err := os.OpenFile(session.TimesPath(c.worktree), timeFlags, session.FileMode)
	if err != nil {
		return fail("open times file: " + err.Error())
	}
	defer times.Close()
	offset, err := out.Seek(0, io.SeekEnd)
	if err != nil {
		return fail("output file: " + err.Error())
	}
	if answer.Seq() > 0 {
		if err := session.AppendAnswer(c.worktree, session.Answer{Seq: answer.Seq(), At: time.Now().UTC(), Text: answer.Text()}); err != nil {
			return fail("record answer: " + err.Error())
		}
	}
	if c.starting != nil {
		if notice := c.starting(ctx); notice != "" {
			writeNotice(out, times, &offset, notice)
		}
	}

	if session.StopRequested(c.worktree) {
		// Asked to stop before claude started: it is not started.
		writeNotice(out, times, &offset, stoppedNotice)
		return recordStopped(c.worktree, rec.SessionID())
	}

	if err := os.WriteFile(session.SystemPromptPath(c.worktree), []byte(c.systemPrompt), session.FileMode); err != nil {
		return fail("write the system prompt: " + err.Error())
	}
	stdin, err := session.TempFile(c.worktree, prompt)
	if err != nil {
		return fail("write the prompt: " + err.Error())
	}
	defer func() { _ = stdin.Close() }()
	cmd := exec.CommandContext(ctx, claude, c.args(resume, sessionID)...)
	cmd.Dir = c.worktree
	cmd.Stdin = stdin
	// claude runs in its own process group so that it and everything it
	// starts can be stopped together.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return signalGroup(cmd, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	stderr := &tail{max: 2048}
	cmd.Stderr = stderr
	// The pipe is made here, not with StdoutPipe, so that mudi can close the
	// read end itself: a descendant that left claude's process group can hold
	// the write end open, and the read must not wait for it.
	stdout, stdoutW, err := os.Pipe()
	if err != nil {
		return fail(err.Error())
	}
	defer stdout.Close()
	cmd.Stdout = stdoutW
	err = cmd.Start()
	stdoutW.Close()
	if err != nil {
		return fail("start claude: " + err.Error())
	}

	// The timings are read here, on the goroutine that called run. halt and
	// the stop poll run on goroutines of their own, which can be about to start
	// or still ending when run has returned, so they do not read the variables.
	grace, kill, poll := resultGrace, killGrace, stopPoll
	var lastResult []byte
	// stoppedAfterResult: mudi stopped claude because it did not exit after
	// its result. stoppedByUser: the user asked for the session to stop.
	// halted: either one made mudi signal claude's group. resultSeen: a result
	// line was read. stopBeforeResult: the user's stop was seen before any
	// result line, so a result claude prints as it shuts down does not count.
	var stoppedAfterResult, stoppedByUser, halted, resultSeen, stopBeforeResult atomic.Bool
	var stopTimer *time.Timer
	ended := make(chan struct{}) // closed when run returns
	defer close(ended)
	defer func() {
		if stopTimer != nil {
			stopTimer.Stop()
		}
	}()
	// halt stops claude's whole group, once: SIGTERM, then SIGKILL after
	// kill. It blocks, so it is run on a goroutine of its own.
	halt := func() {
		if halted.Swap(true) {
			return
		}
		_ = signalGroup(cmd, syscall.SIGTERM)
		select {
		case <-ended:
		case <-time.After(kill):
			_ = signalGroup(cmd, syscall.SIGKILL)
			// Stop reading: whatever still holds the pipe open is out of
			// reach of the group. Lines still in the pipe may be lost, which
			// does no harm: the result was read already, or the session is
			// being stopped.
			_ = stdout.Close()
		}
	}
	// The request to stop is looked for while claude runs.
	go func() {
		tick := time.NewTicker(poll)
		defer tick.Stop()
		for {
			if session.StopRequested(c.worktree) {
				stopBeforeResult.Store(!resultSeen.Load())
				stoppedByUser.Store(true)
				halt()
				return
			}
			select {
			case <-ended:
				return
			case <-tick.C:
			}
		}
	}()
	r := bufio.NewReader(stdout)
	for {
		line, rerr := r.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			var head struct {
				Type      string `json:"type"`
				SessionID string `json:"session_id"`
			}
			parsed := json.Unmarshal(trimmed, &head) == nil
			if parsed && head.Type == "result" {
				// Marked as soon as it is read, before anything else, so a
				// stop asked for after it is seen as after it.
				resultSeen.Store(true)
			}
			// The time only helps the log; failing to write it does not stop
			// the session.
			_ = session.AppendLineTime(times, offset, time.Now())
			offset += int64(len(line))
			if _, werr := out.Write(line); werr != nil {
				_ = signalGroup(cmd, syscall.SIGKILL)
				_ = cmd.Wait()
				return fail("write output file: " + werr.Error())
			}
			if parsed {
				if head.SessionID != "" && head.SessionID != rec.SessionID() {
					if err := checkSessionID(head.SessionID); err != nil {
						_ = signalGroup(cmd, syscall.SIGKILL)
						_ = cmd.Wait()
						return fail("claude printed an unusable session_id: " + err.Error())
					}
					next, err := running(head.SessionID)
					if err == nil {
						err = session.Save(c.worktree, next)
					}
					if err != nil {
						_ = signalGroup(cmd, syscall.SIGKILL)
						_ = cmd.Wait()
						return session.Record{}, err
					}
					rec = next
				}
				if head.Type == "result" {
					lastResult = append(lastResult[:0], trimmed...)
					if stopTimer == nil {
						stopTimer = time.AfterFunc(grace, func() {
							stoppedAfterResult.Store(true)
							halt()
						})
					}
				}
			}
		}
		if rerr != nil {
			if halted.Load() && errors.Is(rerr, os.ErrClosed) {
				break // mudi closed the pipe after stopping claude
			}
			if rerr != io.EOF {
				_ = signalGroup(cmd, syscall.SIGKILL)
				_ = cmd.Wait()
				return fail("read claude output: " + rerr.Error())
			}
			break
		}
	}
	werr := cmd.Wait()
	if stopTimer != nil {
		stopTimer.Stop()
	}
	// Nothing claude started stays behind, whether claude ended by itself or
	// was stopped.
	_ = signalGroup(cmd, syscall.SIGKILL)
	if stoppedByUser.Load() && (stopBeforeResult.Load() || lastResult == nil) {
		// The user stopped the session before it had a result. Whatever
		// claude's end was, and whatever it printed as it shut down (a result
		// of the interrupted turn), it is the stop.
		writeNotice(out, times, &offset, stoppedNotice)
		return recordStopped(c.worktree, rec.SessionID())
	}
	// A stop asked for after claude printed its result comes too late: the
	// result is what counts, as when mudi stops a claude that does not exit
	// after it.
	switch judgeEnd(stoppedAfterResult.Load() || stoppedByUser.Load(), lastResult != nil, werr, cmd.ProcessState) {
	case endStopped:
		// claude had printed its result and was stopped before it ended; the
		// result is what counts. Say so in the log.
		note := fmt.Sprintf("claude did not exit %s after its result; mudi stopped it", grace)
		if !stoppedAfterResult.Load() {
			note = "the session was asked to stop after claude printed its result; the result is kept"
		}
		writeNotice(out, times, &offset, note)
		werr = nil
	case endClean:
		werr = nil
	}
	if err := werr; err != nil {
		if resume && lostConversation(lastResult, stderr.String()) {
			// Resuming it again would fail the same way for ever. The record
			// is left without the session id (and without the answer the run
			// was for, which has no conversation to go to), so that a retry
			// starts over from the first instruction.
			failed, err := session.NewFailed("", outPath, "claude no longer has the conversation of this session (it removes old ones), so it can not be continued: a retry starts over from the first instruction")
			if err != nil {
				return session.Record{}, err
			}
			return failed, session.Save(c.worktree, failed)
		}
		msg := "claude failed: " + err.Error()
		if s := strings.TrimSpace(textsafe.Multiline(stderr.String())); s != "" {
			msg += ": " + s
		}
		return fail(msg)
	}
	if lastResult == nil {
		return fail("claude printed no result line")
	}
	res, err := c.parse(lastResult)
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
	return done, session.Save(c.worktree, done)
}

// noConversation is what claude says, on stderr and in the errors of its
// result line, when it is asked to resume a session it has no conversation
// of: "No conversation found with session ID: <id>". It keeps a conversation
// for a limited time (30 days unless its settings say otherwise), and one can
// be removed by hand.
const noConversation = "No conversation found"

// lostConversation reports whether a claude that was asked to resume failed
// because it has no conversation of that session. result is its result line,
// if it printed one.
func lostConversation(result []byte, stderr string) bool {
	if strings.Contains(stderr, noConversation) {
		return true
	}
	var line struct {
		IsError bool     `json:"is_error"`
		Errors  []string `json:"errors"`
	}
	if json.Unmarshal(result, &line) != nil || !line.IsError {
		return false
	}
	for _, e := range line.Errors {
		if strings.Contains(e, noConversation) {
			return true
		}
	}
	return false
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
	case strings.IndexFunc(id, textsafe.IsUnsafe) >= 0:
		return errors.New("holds a control or direction-changing character")
	}
	return nil
}

// resultGrace is how long claude may stay alive after it printed its result
// line before mudi stops it; killGrace is the time between SIGTERM and SIGKILL.
// stopPoll is how often the request to stop (session.RequestStop) is looked
// for while claude runs. They are variables so tests can shorten them.
var (
	resultGrace = 30 * time.Second
	killGrace   = 5 * time.Second
	stopPoll    = 200 * time.Millisecond
)

// claudeEnd is how claude's end, after the result line, is counted.
type claudeEnd int

const (
	// endFailed: claude failed. That is: no result line and a non-nil werr; or a
	// result line and a non-nil werr (not ErrWaitDelay) that is not explained by
	// mudi having stopped claude (it did not, or the signal or exit code is not
	// one mudi's stop would cause).
	endFailed claudeEnd = iota
	// endClean: nothing to note. That is: a nil werr, with or without a result
	// line and even if mudi had stopped claude; or a result line, exec.ErrWaitDelay
	// and mudi had not stopped claude.
	endClean
	// endStopped: mudi stopped claude after its result line and it ended because
	// of that: exec.ErrWaitDelay, or SIGTERM/SIGKILL (or exit code 128+those).
	endStopped
)

// judgeEnd is the one place that decides whether claude's end counts as a
// failure. stopped says mudi sent its signals after the result line; werr is
// what Wait returned.
//
//   - Without a result line: endClean if werr is nil, else endFailed.
//   - With one and a nil werr: endClean, even if mudi had stopped claude (it
//     exited 0 anyway, so there is nothing to note).
//   - With one and exec.ErrWaitDelay (Wait reports it only for a claude that
//     exited 0 while something outside its group held stderr open): endStopped
//     if mudi had stopped claude, else endClean. Not a failure either way.
//   - With one and any other werr: endFailed unless mudi had stopped claude and
//     it died of SIGTERM or SIGKILL, or exited with the code of a shell for
//     those (128+signal; node does this on SIGTERM); that is endStopped. Any
//     other code, or a signal mudi did not send, is endFailed.
func judgeEnd(stopped, haveResult bool, werr error, ps *os.ProcessState) claudeEnd {
	if !haveResult {
		if werr == nil {
			return endClean
		}
		return endFailed
	}
	if werr == nil {
		return endClean
	}
	if errors.Is(werr, exec.ErrWaitDelay) {
		if stopped {
			return endStopped
		}
		return endClean
	}
	if !stopped || ps == nil {
		return endFailed
	}
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok {
		var stoppedByUs bool
		switch {
		case ws.Signaled():
			stoppedByUs = ws.Signal() == syscall.SIGTERM || ws.Signal() == syscall.SIGKILL
		case ws.Exited():
			c := ws.ExitStatus()
			stoppedByUs = c == 128+int(syscall.SIGTERM) || c == 128+int(syscall.SIGKILL)
		}
		if stoppedByUs {
			return endStopped
		}
	}
	return endFailed
}

// signalGroup sends sig to claude's whole process group.
func signalGroup(cmd *exec.Cmd, sig syscall.Signal) error {
	if cmd.Process == nil {
		return nil
	}
	return syscall.Kill(-cmd.Process.Pid, sig)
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
