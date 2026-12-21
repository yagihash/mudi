package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The Session log is made from the output file plus two small files the
// runner keeps beside it: when each output line arrived (claude's lines carry
// no time) and the answers the user gave (claude's output does not hold them).

// TimesPath is the file that records when each line of the output file arrived.
func TimesPath(worktree string) string { return filepath.Join(Dir(worktree), "output.times") }

// AnswersPath is the file that records the user's answers to the session.
func AnswersPath(worktree string) string { return filepath.Join(Dir(worktree), "answers.jsonl") }

// AppendLineTime records that the output line starting at byte offset was
// received at at. f is the open times file.
func AppendLineTime(f *os.File, offset int64, at time.Time) error {
	_, err := f.WriteString(strconv.FormatInt(offset, 10) + "\t" + at.UTC().Format(time.RFC3339Nano) + "\n")
	return err
}

// LoadLineTimes reads the times file: byte offset to time. A missing file is
// empty, and a broken line is skipped.
func LoadLineTimes(worktree string) (map[int64]time.Time, error) {
	data, err := os.ReadFile(TimesPath(worktree))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[int64]time.Time{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		off, ts, ok := strings.Cut(sc.Text(), "\t")
		o, err1 := strconv.ParseInt(off, 10, 64)
		t, err2 := time.Parse(time.RFC3339Nano, ts)
		if ok && err1 == nil && err2 == nil {
			out[o] = t
		}
	}
	return out, nil
}

// Answer is something the user told the session when it was resumed.
type Answer struct {
	// Seq numbers the answers of the session from 1, in the order given. It
	// is what makes recording an answer safe to repeat.
	Seq  int       `json:"seq"`
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// FollowUpHeading introduces the user's words when mudi continues a session
// with something the user sent that is not an answer to its question: a
// request for changes in review, or the next instruction to a stopped
// session. The system prompt explains it to claude.
const FollowUpHeading = "The user sends this follow-up (an instruction or a question). If it only needs a reply, answer with status: question."

// FollowUp is what mudi gives claude for the user's follow-up text: text after
// FollowUpHeading. It is recorded as the answer as it is, so a run started
// again for it sends the heading again; Words takes the heading off for the
// Session log.
func FollowUp(text string) string { return FollowUpHeading + "\n" + text }

// Words is what the user typed: Text without the FollowUpHeading mudi put
// before it (Text itself for an answer, which has none).
func (a Answer) Words() string { return strings.TrimPrefix(a.Text, FollowUpHeading+"\n") }

// AppendAnswer records an answer. It appends to the file, so earlier answers
// stay. An answer with a Seq that is already recorded is not recorded again,
// so a run that is started again for the same answer leaves one line.
func AppendAnswer(worktree string, a Answer) error {
	if a.Seq <= 0 {
		return errors.New("session: an answer needs a number")
	}
	have, err := LoadAnswers(worktree)
	if err != nil {
		return err
	}
	for _, h := range have {
		if h.Seq == a.Seq {
			return nil
		}
	}
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(Dir(worktree), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(AnswersPath(worktree), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// LoadAnswers reads the answers in the order they were given. A missing file is
// empty, and a broken line is skipped.
func LoadAnswers(worktree string) ([]Answer, error) {
	data, err := os.ReadFile(AnswersPath(worktree))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Answer
	for _, l := range bytes.Split(data, []byte("\n")) {
		var a Answer
		if json.Unmarshal(l, &a) == nil && !a.At.IsZero() && a.Seq > 0 {
			out = append(out, a)
		}
	}
	return out, nil
}
