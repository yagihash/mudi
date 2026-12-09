// Package done keeps the small record of an issue that is Done, outside its
// worktree, so the issue stays Done after the worktree is removed.
package done

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yagihash/mudi/internal/textsafe"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/workspace"
)

// Record is what a Done issue keeps: the session and how it ended. It can not
// hold a Failed outcome, which is not Done.
type Record struct {
	sessionID string
	outcome   state.Outcome
	at        time.Time
}

// New makes a record. outcome must be one a Done issue can have (not Failed).
func New(sessionID string, outcome state.Outcome, at time.Time) (Record, error) {
	if err := checkSessionID(sessionID); err != nil {
		return Record{}, err
	}
	if _, ok := names[outcome]; !ok {
		return Record{}, fmt.Errorf("done: outcome %v can not be recorded", outcome)
	}
	return Record{sessionID: sessionID, outcome: outcome, at: at.UTC()}, nil
}

func (r Record) SessionID() string      { return r.sessionID }
func (r Record) Outcome() state.Outcome { return r.outcome }
func (r Record) At() time.Time          { return r.at }

var names = map[state.Outcome]string{
	state.PRsOpened:  "prs_opened",
	state.Commented:  "commented",
	state.NeedsHuman: "needs_human",
	state.Unclear:    "unclear",
	state.Rejected:   "rejected",
}

func checkSessionID(id string) error {
	if id == "" {
		return errors.New("done: empty session id")
	}
	if strings.ContainsFunc(id, textsafe.IsUnsafe) {
		return errors.New("done: session id has control characters")
	}
	return nil
}

type stored struct {
	SessionID string    `json:"session_id"`
	Outcome   string    `json:"outcome"`
	At        time.Time `json:"at"`
}

// Save writes the record of issue n atomically. Writing it again replaces it
// with the same file.
func Save(dataDir string, repo config.Repo, n int, r Record) error {
	if _, err := New(r.sessionID, r.outcome, r.at); err != nil {
		return err
	}
	data, err := json.MarshalIndent(stored{SessionID: r.sessionID, Outcome: names[r.outcome], At: r.at}, "", "  ")
	if err != nil {
		return err
	}
	path := workspace.DonePath(dataDir, repo, n)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".done-*.tmp")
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
	return os.Rename(tmp.Name(), path)
}

// Load reads the record of issue n. ok is false when there is none.
func Load(dataDir string, repo config.Repo, n int) (r Record, ok bool, err error) {
	path := workspace.DonePath(dataDir, repo, n)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	var s stored
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Record{}, false, fmt.Errorf("done: corrupt record %s: %w", path, err)
	}
	var out state.Outcome
	for o, name := range names {
		if name == s.Outcome {
			out = o
		}
	}
	if out == 0 {
		return Record{}, false, fmt.Errorf("done: corrupt record %s: unknown outcome %q", path, s.Outcome)
	}
	r, err = New(s.SessionID, out, s.At)
	if err != nil {
		return Record{}, false, fmt.Errorf("%w (%s)", err, path)
	}
	return r, true, nil
}
