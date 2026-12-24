// Package session reads and writes the record mudi keeps in a worktree's
// .mudi directory about the `claude -p` session running (or last run) there.
//
// The record is the only state shared between the runner process and whoever
// reads it back, so its shape rules out impossible combinations: a running
// session has no outcome, a queued one has no runner, a finished one has a validated result that is not
// yet written to GitHub, a written one has a result that is, and a failed one
// says why.
package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/yagihash/mudi/internal/result"
)

// State is where a session is in its life.
type State string

const (
	// Queued means the session waits for a free slot; no runner exists yet
	// and Record.Queued says how to start it. It excludes Running by being
	// a different State.
	Queued State = "queued"
	// Running means a runner started claude and has not recorded the end yet.
	Running State = "running"
	// Finished means claude ended with a valid final result that is not yet
	// written to GitHub. The runner that is writing it has its pid in the
	// record; a failed write leaves the pid at 0 and says why in Error. Either
	// way the record is Finished until the write is done, so a retry can write
	// again without running claude.
	Finished State = "finished"
	// Written means the result is written to GitHub (a question has nothing
	// to write). Nothing is left for the runner to do.
	Written State = "written"
	// Failed means the session did not produce a valid final result.
	Failed State = "failed"
	// Rejected means the user rejected the plan the session stopped with.
	// mudi decides this end, not claude, so there is no result, runner or
	// error.
	Rejected State = "rejected"
	// Stopped means the user stopped the session while it ran or waited in
	// the queue. mudi decides this end, not claude, so there is no result,
	// runner or error. The session id is kept when there is one, so the
	// session can be continued.
	Stopped State = "stopped"
)

// QueuedRun is what a queued session needs to be started later, and when it
// was queued (the order slots are given out in).
type QueuedRun struct {
	At           time.Time
	Prompt       string
	SystemPrompt string
	Model        string
	// SubIssueLabels and SubIssueAssignees are what the sub-issues the
	// session creates are given (config.IssueFields).
	SubIssueLabels    []string
	SubIssueAssignees []string
	// Mode says whether the run continues the record's SessionID and whether
	// Prompt is the user's answer to the session's question.
	Mode Mode
	// Answer is the answer a retried run was started for, kept so the run
	// that leaves the queue numbers the answer as the failed one did (the
	// zero AnswerRun when the run is not a retry of an answer). It needs a
	// Mode that answers.
	Answer AnswerRun
}

// Mode is how a run starts: from the beginning, continuing the recorded
// session with an instruction, or continuing it with the user's answer. The
// only impossible combination (an answer that does not continue a session) can
// not be made: the zero value is a fresh start and the fields are private, so
// NewMode is the one place that decides, and the others are valid by
// construction.
type Mode struct{ resume, answer bool }

var (
	// ModeFresh starts a new session.
	ModeFresh = Mode{}
	// ModeResume continues the recorded session.
	ModeResume = Mode{resume: true}
	// ModeAnswer continues the recorded session with the user's answer (also
	// what a plan's approval or a request for a fix is).
	ModeAnswer = Mode{resume: true, answer: true}
)

// NewMode is the Mode for flags read from outside (a command line, a record
// on disk). An answer needs a session to continue.
func NewMode(resume, answer bool) (Mode, error) {
	if answer && !resume {
		return Mode{}, errors.New("session: an answer continues a recorded session")
	}
	return Mode{resume: resume, answer: answer}, nil
}

// RetryMode decides the Mode for running the failed session recorded in rec
// again (ok is false when there is no record). m is what the caller asked for:
// an answer to run again as the same answer, or not. It resumes the recorded
// session when the record has a session id, and starts from the beginning
// otherwise; an answer needs a recorded session to continue, so m asking for
// one without it is an error. It is the one place that decides this.
func RetryMode(rec Record, ok bool, m Mode) (Mode, error) {
	switch {
	case ok && rec.SessionID() != "":
		if !m.Resumes() {
			return ModeResume, nil
		}
		return m, nil
	case m.Answers():
		return Mode{}, errors.New("session: nothing to answer: the worktree has no recorded session id")
	default:
		return ModeFresh, nil
	}
}

// Resumes says the run continues the recorded session.
func (m Mode) Resumes() bool { return m.resume }

// Answers says the prompt is the user's answer to the session's question.
func (m Mode) Answers() bool { return m.answer }

// Record is what mudi remembers about the session of one worktree. Its fields
// are private and the only ways to make one are the constructors below and
// Load, which all refuse the impossible combinations, so a Record that exists
// is a valid one. The zero Record is not valid and Save rejects it.
type Record struct {
	state State
	// pid is the runner process that owns the record: set when state is
	// Running, and when it is Finished while a runner writes the result.
	pid int
	// sessionID is claude's session id, used to resume. It may be empty
	// while Running (claude has not printed one yet) or when Failed.
	sessionID string
	// outputFile is the file the stream-json output is appended to.
	outputFile string
	// queued is set exactly when state is Queued.
	queued *QueuedRun
	// result is the validated final answer; set exactly when state is
	// Finished or Written.
	result result.Result
	// err says why the session failed (Failed), or why writing the result
	// failed (Finished with no runner).
	err string
	// endedAt is when err was recorded; set exactly when err is.
	endedAt time.Time
	// answerSeq is the number (in the answers file) of the answer the run
	// that wrote this record was started for; 0 when it was not started for
	// an answer. Only Running and Failed records have it.
	answerSeq int
	// answerText is that answer's words, kept so a retry can send them again
	// when the run failed before they reached the answers file; set exactly
	// when answerSeq is.
	answerText string
	// lock is what the runner's lock said when the record was loaded. It is
	// not stored.
	lock runLock
}

// runLock is what is known of the lock a runner holds for as long as it lives.
type runLock int

const (
	// lockNone: the worktree has no lock file, so no runner that takes the
	// lock has worked in it. The runner of the record, if there is one, is of
	// an older mudi, and only its pid tells whether it lives.
	lockNone runLock = iota
	// lockHeld: a runner lives.
	lockHeld
	// lockFree: the runner that took the lock is gone.
	lockFree
)

// RunLockPath is the file a runner holds a lock on from before it writes its
// first record until it exits. The pid in the record alone does not tell
// whether the runner lives: after a restart of the machine another process may
// have it, and the session would be shown as running, take a slot and refuse a
// retry for as long as that process lives.
func RunLockPath(worktree string) string { return filepath.Join(Dir(worktree), "run.lock") }

// ErrRunLocked is returned by LockRun when another runner holds the lock.
var ErrRunLocked = errors.New("session: a runner holds the lock of this worktree")

// LockRun takes the runner's lock of a worktree; unlock, or the end of the
// process, lets go of it. Whoever asks whether a runner lives holds the lock
// for a moment to look, so a lock that is taken is tried again for a while.
func LockRun(worktree string) (unlock func(), err error) {
	if err := MakeDir(worktree); err != nil {
		return nil, err
	}
	// os opens with O_CLOEXEC, so claude and what it starts do not hold the
	// lock after the runner is gone.
	f, err := os.OpenFile(RunLockPath(worktree), os.O_CREATE|os.O_RDWR, FileMode)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil // closing releases the lock
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			f.Close()
			return nil, err
		}
		if time.Now().After(end) {
			f.Close()
			return nil, ErrRunLocked
		}
	}
}

// lockOf asks the lock of a worktree. A lock that can not be asked counts as
// none, so the pid decides, as it did before there was a lock.
func lockOf(worktree string) runLock {
	f, err := os.Open(RunLockPath(worktree))
	if err != nil {
		return lockNone
	}
	defer f.Close()
	for {
		switch err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); {
		case err == nil:
			return lockFree
		case errors.Is(err, syscall.EWOULDBLOCK):
			return lockHeld
		case !errors.Is(err, syscall.EINTR):
			return lockNone
		}
	}
}

// NewQueued is a session that waits for a free slot. A run that resumes needs
// the session id to resume.
func NewQueued(sessionID, outputFile string, q QueuedRun) (Record, error) {
	return checked(Record{state: Queued, sessionID: sessionID, outputFile: outputFile, queued: &q})
}

// AnswerRun is the user's answer a run is started for: its number (1 or more) in
// the answers file and its words. The zero value is no answer. Both parts
// exist or neither does, which NewAnswerRun sees to.
type AnswerRun struct {
	seq  int
	text string
}

// NewAnswerRun is answer number seq of the answers file, with its words.
func NewAnswerRun(seq int, text string) (AnswerRun, error) {
	if seq < 1 || text == "" {
		return AnswerRun{}, errors.New("session: an answer has a number (1 or more) and words")
	}
	return AnswerRun{seq: seq, text: text}, nil
}

// Seq is the answer's number; 0 for no answer.
func (a AnswerRun) Seq() int { return a.seq }

// Text is the answer's words.
func (a AnswerRun) Text() string { return a.text }

// NewRunning is a session whose runner, process pid, started claude. The
// session id may be empty until claude prints one.
func NewRunning(pid int, sessionID, outputFile string) (Record, error) {
	return checked(Record{state: Running, pid: pid, sessionID: sessionID, outputFile: outputFile})
}

// NewFinished is a session that ended with res, which the runner with this pid
// is writing to GitHub.
func NewFinished(pid int, sessionID, outputFile string, res result.Result) (Record, error) {
	return checked(Record{state: Finished, pid: pid, sessionID: sessionID, outputFile: outputFile, result: res})
}

// NewWriteFailed is a session that ended with res which could not be written
// to GitHub, for the reason in msg. No runner works on it, so a retry writes
// it again.
func NewWriteFailed(sessionID, outputFile string, res result.Result, msg string) (Record, error) {
	if msg == "" {
		return Record{}, errors.New("session: a result that was not written needs the reason")
	}
	return checked(Record{state: Finished, sessionID: sessionID, outputFile: outputFile, result: res, err: msg, endedAt: time.Now().UTC()})
}

// NewWritten is a session whose result is written to GitHub.
func NewWritten(sessionID, outputFile string, res result.Result) (Record, error) {
	return checked(Record{state: Written, sessionID: sessionID, outputFile: outputFile, result: res})
}

// NewFailed is a session that did not produce a valid final result.
func NewFailed(sessionID, outputFile, msg string) (Record, error) {
	return checked(Record{state: Failed, sessionID: sessionID, outputFile: outputFile, err: msg, endedAt: time.Now().UTC()})
}

// NewRejected is a session the user ended by rejecting its plan. It has no
// result: claude's last answer was the plan, which is not written anywhere.
func NewRejected(sessionID, outputFile string) (Record, error) {
	return checked(Record{state: Rejected, sessionID: sessionID, outputFile: outputFile})
}

// NewStopped is a session the user stopped. sessionID is empty when claude
// had not printed one yet (or the session never left the queue).
func NewStopped(sessionID, outputFile string) (Record, error) {
	return checked(Record{state: Stopped, sessionID: sessionID, outputFile: outputFile})
}

// NewRunningForAnswer is NewRunning for a run started for a, so a retry can
// tell whether that answer is already recorded.
func NewRunningForAnswer(pid int, sessionID, outputFile string, a AnswerRun) (Record, error) {
	return checked(Record{state: Running, pid: pid, sessionID: sessionID, outputFile: outputFile, answerSeq: a.seq, answerText: a.text})
}

// NewFailedForAnswer is NewFailed for a run started for a. Only Running and
// Failed records say which answer they are for.
func NewFailedForAnswer(sessionID, outputFile, msg string, a AnswerRun) (Record, error) {
	return checked(Record{state: Failed, sessionID: sessionID, outputFile: outputFile, err: msg, endedAt: time.Now().UTC(), answerSeq: a.seq, answerText: a.text})
}

func checked(r Record) (Record, error) {
	if err := r.validate(); err != nil {
		return Record{}, err
	}
	return r, nil
}

// State is where the session is in its life.
func (r Record) State() State { return r.state }

// PID is the runner process that owns the record (Running, or Finished while
// a runner writes the result); 0 otherwise.
func (r Record) PID() int { return r.pid }

// SessionID is claude's session id; it may be empty.
func (r Record) SessionID() string { return r.sessionID }

// OutputFile is the file the stream-json output is appended to.
func (r Record) OutputFile() string { return r.outputFile }

// Queued is how to start a Queued session; ok is false for any other state.
func (r Record) Queued() (q QueuedRun, ok bool) {
	if r.queued == nil {
		return QueuedRun{}, false
	}
	return *r.queued, true
}

// Result is the final answer of a Finished or Written session, nil otherwise.
func (r Record) Result() result.Result { return r.result }

// Error says why the session failed, or why writing its result failed; empty
// otherwise.
func (r Record) Error() string { return r.err }

// EndedAt is when Error was recorded (the end of a failed session, or of a
// failed write); the zero time when there is no error.
func (r Record) EndedAt() time.Time { return r.endedAt }

// Answer is the answer the run this record is about was started for: the
// answer of a Running or Failed record, or the one a queued retry keeps. The
// zero AnswerRun when there is none.
func (r Record) Answer() AnswerRun {
	if r.queued != nil {
		return r.queued.Answer
	}
	return AnswerRun{seq: r.answerSeq, text: r.answerText}
}

// Dir is the directory holding the records of a worktree.
func Dir(worktree string) string { return filepath.Join(worktree, ".mudi") }

// FileMode is the mode of the files in Dir: they are the user's alone, like
// the directory (see MakeDir).
const FileMode = 0o600

// MakeDir makes Dir(worktree), for the user alone. It holds what claude wrote
// of a session (the files it read, the commands it ran and what they
// printed), the user's answers and the result, which may be of a private
// repository: another user of the machine has no business in it. A directory
// that an earlier mudi left open to others is closed too. The worktree itself
// is made as any directory is: what is in it is up to the session.
func MakeDir(worktree string) error {
	if err := os.MkdirAll(worktree, 0o755); err != nil {
		return err
	}
	dir := Dir(worktree)
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("session: %s is not a directory", dir)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return os.Chmod(dir, 0o700)
	}
	return nil
}

// SystemPromptPath is the file claude reads the system prompt from.
func SystemPromptPath(worktree string) string {
	return filepath.Join(Dir(worktree), "system-prompt.md")
}

// TempFile makes a file in Dir that only its handle leads to: it is removed at
// once, so nothing is left whatever happens to mudi. What a process is given
// to read this way is not in its arguments, which every user of the machine
// can see, and has no limit on its size.
func TempFile(worktree, text string) (*os.File, error) {
	f, err := os.CreateTemp(Dir(worktree), "io-*")
	if err != nil {
		return nil, err
	}
	err = os.Remove(f.Name())
	if err == nil {
		_, err = f.WriteString(text)
	}
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// StopPath is the file whose presence asks the runner of a worktree to stop
// its session (see RequestStop).
func StopPath(worktree string) string { return filepath.Join(Dir(worktree), "stop") }

// RequestStop asks the runner of worktree to stop its session: the runner
// looks for the file while claude runs, stops claude's process group and
// records the session as Stopped. A file is used, not a signal to the
// runner's pid, so a pid that was recycled by an unrelated process is never
// signalled.
func RequestStop(worktree string) error {
	if err := MakeDir(worktree); err != nil {
		return err
	}
	return os.WriteFile(StopPath(worktree), nil, FileMode)
}

// StopRequested reports whether a stop of the session of worktree is asked
// for.
func StopRequested(worktree string) bool {
	_, err := os.Stat(StopPath(worktree))
	return err == nil
}

// ClearStop drops a request to stop: a start does this, so a request left
// from before (a session that ended on its own just as it was asked to stop)
// does not stop the new one.
func ClearStop(worktree string) error {
	if err := os.Remove(StopPath(worktree)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Path is the record file of a worktree.
func Path(worktree string) string { return filepath.Join(Dir(worktree), "session.json") }

// OutputPath is the stream-json output file of a worktree.
func OutputPath(worktree string) string { return filepath.Join(Dir(worktree), "output.jsonl") }

type stored struct {
	State      State           `json:"state"`
	PID        int             `json:"pid,omitempty"`
	SessionID  string          `json:"session_id,omitempty"`
	OutputFile string          `json:"output_file"`
	Result     json.RawMessage `json:"result,omitempty"`
	Error      string          `json:"error,omitempty"`
	EndedAt    *time.Time      `json:"ended_at,omitempty"`
	AnswerSeq  int             `json:"answer_seq,omitempty"`
	AnswerText string          `json:"answer_text,omitempty"`
	Queued     *storedQueued   `json:"queued,omitempty"`
}

type storedQueued struct {
	At                time.Time `json:"at"`
	Prompt            string    `json:"prompt"`
	SystemPrompt      string    `json:"system_prompt"`
	Model             string    `json:"model,omitempty"`
	SubIssueLabels    []string  `json:"sub_issue_labels,omitempty"`
	SubIssueAssignees []string  `json:"sub_issue_assignees,omitempty"`
	Resume            bool      `json:"resume,omitempty"`
	Answer            bool      `json:"answer,omitempty"`
	AnswerSeq         int       `json:"answer_seq,omitempty"`
	AnswerText        string    `json:"answer_text,omitempty"`
}

func (r Record) validate() error {
	if (r.state == Queued) != (r.queued != nil) {
		return errors.New("session: a queued record, and only it, has queue data")
	}
	switch r.state {
	case Queued:
		q := r.queued
		if r.pid != 0 || r.result != nil || r.err != "" || q.At.IsZero() || q.Prompt == "" || (q.Mode.Resumes() && r.sessionID == "") || (q.Answer.seq > 0 && !q.Mode.Answers()) {
			return errors.New("session: a queued record needs a time and a prompt (and a session id to resume, for a run that resumes), only a run that answers has an answer, and no pid, result or error")
		}
	case Running:
		if r.result != nil || r.err != "" || r.pid <= 0 {
			return errors.New("session: a running record has a pid and no result or error")
		}
	case Finished:
		if r.result == nil || r.sessionID == "" || r.pid < 0 || (r.pid > 0 && r.err != "") {
			return errors.New("session: a finished record needs a result and a session id, and has an error only when no runner works on it")
		}
	case Written:
		if _, sub := r.result.(result.SubIssues); r.pid != 0 || r.result == nil || sub || r.err != "" || r.sessionID == "" {
			return errors.New("session: a written record needs a session id and a result other than sub_issues, and no pid or error")
		}
	case Failed:
		if r.pid != 0 || r.result != nil || r.err == "" {
			return errors.New("session: a failed record needs an error and no result")
		}
	case Rejected:
		if r.pid != 0 || r.result != nil || r.err != "" || r.sessionID == "" {
			return errors.New("session: a rejected record needs a session id and no pid, result or error")
		}
	case Stopped:
		if r.pid != 0 || r.result != nil || r.err != "" {
			return errors.New("session: a stopped record has no pid, result or error")
		}
	default:
		return fmt.Errorf("session: unknown state %q", r.state)
	}
	if r.err == "" && !r.endedAt.IsZero() {
		return errors.New("session: only a record with an error has an end time")
	}
	if r.answerSeq < 0 || (r.answerSeq > 0 && r.state != Running && r.state != Failed) {
		return errors.New("session: only a running or failed record says which answer it is for")
	}
	if (r.answerSeq > 0) != (r.answerText != "") {
		return errors.New("session: a record has the words of its answer exactly when it has an answer number")
	}
	if r.outputFile == "" {
		return errors.New("session: record has no output file")
	}
	return nil
}

// Save writes the record atomically: a reader sees the old or the new record,
// never a partial one, even if the writer dies midway.
func Save(worktree string, r Record) error {
	if err := r.validate(); err != nil {
		return err
	}
	s := stored{State: r.state, PID: r.pid, SessionID: r.sessionID, OutputFile: r.outputFile, Error: r.err, AnswerSeq: r.answerSeq, AnswerText: r.answerText}
	if !r.endedAt.IsZero() {
		at := r.endedAt.UTC()
		s.EndedAt = &at
	}
	if q := r.queued; q != nil {
		s.Queued = &storedQueued{At: q.At.UTC(), Prompt: q.Prompt, SystemPrompt: q.SystemPrompt, Model: q.Model, SubIssueLabels: q.SubIssueLabels, SubIssueAssignees: q.SubIssueAssignees, Resume: q.Mode.Resumes(), Answer: q.Mode.Answers(), AnswerSeq: q.Answer.seq, AnswerText: q.Answer.text}
	}
	if r.result != nil {
		b, err := encodeResult(r.result)
		if err != nil {
			return err
		}
		s.Result = b
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := MakeDir(worktree); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(Dir(worktree), ".session-*.tmp") // made with FileMode
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), Path(worktree))
}

// Load reads the record of a worktree. ok is false when there is none yet.
func Load(worktree string) (r Record, ok bool, err error) {
	data, err := os.ReadFile(Path(worktree))
	if errors.Is(err, fs.ErrNotExist) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	var s stored
	if err := json.Unmarshal(data, &s); err != nil {
		return Record{}, false, fmt.Errorf("session: corrupt record %s: %w", Path(worktree), err)
	}
	r = Record{state: s.State, pid: s.PID, sessionID: s.SessionID, outputFile: s.OutputFile, err: s.Error, answerSeq: s.AnswerSeq, answerText: s.AnswerText}
	if s.EndedAt != nil {
		r.endedAt = s.EndedAt.UTC()
	}
	if q := s.Queued; q != nil {
		mode, err := NewMode(q.Resume, q.Answer)
		if err != nil {
			return Record{}, false, fmt.Errorf("session: corrupt record %s: %w", Path(worktree), err)
		}
		var ans AnswerRun
		if q.AnswerSeq != 0 || q.AnswerText != "" {
			if ans, err = NewAnswerRun(q.AnswerSeq, q.AnswerText); err != nil {
				return Record{}, false, fmt.Errorf("session: corrupt record %s: %w", Path(worktree), err)
			}
		}
		r.queued = &QueuedRun{At: q.At.UTC(), Prompt: q.Prompt, SystemPrompt: q.SystemPrompt, Model: q.Model, SubIssueLabels: q.SubIssueLabels, SubIssueAssignees: q.SubIssueAssignees, Mode: mode, Answer: ans}
	}
	if len(s.Result) > 0 {
		res, err := decodeResult(s.Result)
		if err != nil {
			return Record{}, false, fmt.Errorf("session: corrupt record %s: %w", Path(worktree), err)
		}
		r.result = res
	}
	if err := r.validate(); err != nil {
		return Record{}, false, fmt.Errorf("%w (%s)", err, Path(worktree))
	}
	if r.state == Running || r.state == Finished {
		r.lock = lockOf(worktree)
	}
	return r, true, nil
}

// decodeResult reads what encodeResult wrote.
func decodeResult(b json.RawMessage) (result.Result, error) {
	var head struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(b, &head) == nil && head.Status == "draft" {
		return result.ParseDraft(b)
	}
	return result.Parse(b)
}

// encodeResult writes a validated result in the shape result.Parse (or
// result.ParseDraft, for a draft) reads.
func encodeResult(res result.Result) (json.RawMessage, error) {
	type subIssue struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	var v any
	switch x := res.(type) {
	case result.Question:
		v = struct {
			Status   string `json:"status"`
			Question string `json:"question"`
			Plan     *bool  `json:"plan,omitempty"`
		}{"question", x.Text, planFlag(x.Plan)}
	case result.SubIssues:
		subs := make([]subIssue, 0, len(x.Issues))
		for _, s := range x.Issues {
			subs = append(subs, subIssue{s.Title, s.Body})
		}
		v = struct {
			Status    string     `json:"status"`
			SubIssues []subIssue `json:"sub_issues"`
		}{"sub_issues", subs}
	case result.Draft:
		v = struct {
			Status      string   `json:"status"`
			Title       string   `json:"title"`
			Body        string   `json:"body"`
			Assumptions []string `json:"assumptions"`
		}{"draft", x.Title, x.Body, nonNil(x.Assumptions)}
	case result.Done:
		v = struct {
			Status     string   `json:"status"`
			Outcome    string   `json:"outcome"`
			Labels     []string `json:"labels"`
			Comment    string   `json:"comment"`
			PRURLs     []string `json:"pr_urls"`
			WaitingFor string   `json:"waiting_for,omitempty"`
		}{"done", string(x.Outcome), nonNil(x.Labels), x.Comment, nonNil(x.PRURLs), x.WaitingFor}
	default:
		return nil, fmt.Errorf("session: unknown result type %T", res)
	}
	return json.Marshal(v)
}

// planFlag is nil unless the question is a plan, so ordinary questions keep
// their stored shape.
func planFlag(plan bool) *bool {
	if !plan {
		return nil
	}
	return &plan
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Busy reports whether a live runner works on the record: it runs claude, or
// writes the result of a finished session. It is the one place that tells a
// record that is being worked on from one whose runner died.
//
// A record that Load read knows the runner's lock (RunLockPath), and the lock
// decides. Only where there is no lock file does the pid decide: the runner is
// then of a mudi from before the lock, or the record was not loaded.
func (r Record) Busy() bool {
	if r.state != Running && r.state != Finished {
		return false
	}
	switch r.lock {
	case lockHeld:
		return true
	case lockFree:
		return false
	}
	return Alive(r.pid)
}

// RunnerLives reports whether a runner holds the lock of worktree, for a
// caller that can not read the record.
func RunnerLives(worktree string) bool { return lockOf(worktree) == lockHeld }

// Alive reports whether a process with this pid exists. A pid that was
// recycled by an unrelated process counts as alive, which is why Busy asks the
// runner's lock first.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
