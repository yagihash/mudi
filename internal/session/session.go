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
)

// QueuedRun is what a queued session needs to be started later, and when it
// was queued (the order slots are given out in).
type QueuedRun struct {
	At           time.Time
	Prompt       string
	SystemPrompt string
	Model        string
	// Resume continues the record's SessionID; Prompt is then the user's
	// answer.
	Resume bool
	// AnswersPlan is the text of the plan the answer is for, or empty when
	// it answers an ordinary question (or nothing). A queued record no
	// longer holds the result that was waiting for the answer, so it keeps
	// the plan here. Only a resume has one.
	AnswersPlan string
}

// Record is what mudi remembers about the session of one worktree.
type Record struct {
	State State
	// PID is the runner process that owns the record: set when State is
	// Running, and when it is Finished while a runner writes the result.
	PID int
	// SessionID is claude's session id, used to resume. It may be empty
	// while Running (claude has not printed one yet) or when Failed.
	SessionID string
	// OutputFile is the file the stream-json output is appended to.
	OutputFile string
	// Queued is set exactly when State is Queued.
	Queued *QueuedRun
	// Result is the validated final answer; set exactly when State is
	// Finished or Written.
	Result result.Result
	// Error says why the session failed (Failed), or why writing the result
	// failed (Finished with no runner).
	Error string
}

// Dir is the directory holding the records of a worktree.
func Dir(worktree string) string { return filepath.Join(worktree, ".mudi") }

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
	Queued     *storedQueued   `json:"queued,omitempty"`
}

type storedQueued struct {
	At           time.Time `json:"at"`
	Prompt       string    `json:"prompt"`
	SystemPrompt string    `json:"system_prompt"`
	Model        string    `json:"model,omitempty"`
	Resume       bool      `json:"resume,omitempty"`
	AnswersPlan  string    `json:"answers_plan,omitempty"`
}

func (r Record) validate() error {
	if (r.State == Queued) != (r.Queued != nil) {
		return errors.New("session: a queued record, and only it, has queue data")
	}
	switch r.State {
	case Queued:
		q := r.Queued
		if r.PID != 0 || r.Result != nil || r.Error != "" || q.At.IsZero() || q.Prompt == "" || (q.Resume && r.SessionID == "") || (q.AnswersPlan != "" && !q.Resume) {
			return errors.New("session: a queued record needs a time and a prompt (and a session id to resume; a plan answered only by a resume), and no pid, result or error")
		}
	case Running:
		if r.Result != nil || r.Error != "" || r.PID <= 0 {
			return errors.New("session: a running record has a pid and no result or error")
		}
	case Finished:
		if r.Result == nil || r.SessionID == "" || r.PID < 0 || (r.PID > 0 && r.Error != "") {
			return errors.New("session: a finished record needs a result and a session id, and has an error only when no runner works on it")
		}
	case Written:
		if _, sub := r.Result.(result.SubIssues); r.PID != 0 || r.Result == nil || sub || r.Error != "" || r.SessionID == "" {
			return errors.New("session: a written record needs a session id and a result other than sub_issues, and no pid or error")
		}
	case Failed:
		if r.PID != 0 || r.Result != nil || r.Error == "" {
			return errors.New("session: a failed record needs an error and no result")
		}
	default:
		return fmt.Errorf("session: unknown state %q", r.State)
	}
	if r.OutputFile == "" {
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
	s := stored{State: r.State, PID: r.PID, SessionID: r.SessionID, OutputFile: r.OutputFile, Error: r.Error}
	if q := r.Queued; q != nil {
		s.Queued = &storedQueued{At: q.At.UTC(), Prompt: q.Prompt, SystemPrompt: q.SystemPrompt, Model: q.Model, Resume: q.Resume, AnswersPlan: q.AnswersPlan}
	}
	if r.Result != nil {
		b, err := encodeResult(r.Result)
		if err != nil {
			return err
		}
		s.Result = b
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(Dir(worktree), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(Dir(worktree), ".session-*.tmp")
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
	r = Record{State: s.State, PID: s.PID, SessionID: s.SessionID, OutputFile: s.OutputFile, Error: s.Error}
	if q := s.Queued; q != nil {
		r.Queued = &QueuedRun{At: q.At.UTC(), Prompt: q.Prompt, SystemPrompt: q.SystemPrompt, Model: q.Model, Resume: q.Resume, AnswersPlan: q.AnswersPlan}
	}
	if len(s.Result) > 0 {
		res, err := result.Parse(s.Result)
		if err != nil {
			return Record{}, false, fmt.Errorf("session: corrupt record %s: %w", Path(worktree), err)
		}
		r.Result = res
	}
	if err := r.validate(); err != nil {
		return Record{}, false, fmt.Errorf("%w (%s)", err, Path(worktree))
	}
	return r, true, nil
}

// encodeResult writes a validated result in the shape result.Parse reads.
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
	case result.Done:
		v = struct {
			Status  string   `json:"status"`
			Outcome string   `json:"outcome"`
			Labels  []string `json:"labels"`
			Comment string   `json:"comment"`
			PRURLs  []string `json:"pr_urls"`
		}{"done", string(x.Outcome), nonNil(x.Labels), x.Comment, nonNil(x.PRURLs)}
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

// PendingPlan returns the text of the plan that the next resume of this
// session answers: the plan a written record ended with, or the one a queued
// answer was recorded for. It is the one place that decides whether an answer
// is the answer to a plan (which mudi records on the issue) or to an ordinary
// question (which it does not).
func (r Record) PendingPlan() (string, bool) {
	switch r.State {
	case Written:
		if q, ok := r.Result.(result.Question); ok && q.Plan {
			return q.Text, true
		}
	case Queued:
		if r.Queued.AnswersPlan != "" {
			return r.Queued.AnswersPlan, true
		}
	}
	return "", false
}

// Busy reports whether a live runner works on the record: it runs claude, or
// writes the result of a finished session. It is the one place that tells a
// record that is being worked on from one whose runner died.
func (r Record) Busy() bool {
	return (r.State == Running || r.State == Finished) && Alive(r.PID)
}

// Alive reports whether a process with this pid exists. A pid that was
// recycled by an unrelated process counts as alive; the window is small and
// the cost is a session shown as running until that process ends.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
