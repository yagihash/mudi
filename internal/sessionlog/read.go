package sessionlog

import (
	"errors"
	"io/fs"
	"os"
	"sort"
	"time"

	"github.com/yagihash/mudi/internal/session"
)

// Load returns the Session log of the session in worktree, oldest first.
//
// It joins four sources: the lines of the output file (FromStream, with the
// times the runner recorded), the user's answers (you; the automatic
// continuation after sub-issues is not an answer and is not recorded), a
// queued record (wait, at the time it was queued), and a failure (end). The
// failure is the record's own error, shown once, at the time the record was
// last written: a failed result line in the output is not shown by FromStream,
// so the same failure does not appear twice.
//
// A missing output file is an empty log. Lines are ordered by time; lines with
// the same time keep the order of the output.
func Load(worktree string) ([]Entry, error) {
	var out []Entry
	if f, err := os.Open(session.OutputPath(worktree)); err == nil {
		times, terr := session.LoadLineTimes(worktree)
		if terr != nil {
			times = nil // the times are a help; the log is still worth showing
		}
		out = FromStream(f, times)
		f.Close()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	answers, err := session.LoadAnswers(worktree)
	if err != nil {
		return nil, err
	}
	for _, a := range answers {
		if t := oneLine(a.Text); t != "" {
			out = append(out, Entry{At: a.At, Kind: You, Text: t})
		}
	}

	rec, ok, err := session.Load(worktree)
	if err != nil {
		return nil, err
	}
	if ok {
		if q, isQueued := rec.Queued(); isQueued {
			out = append(out, Entry{At: q.At, Kind: Wait, Text: "Waiting for a free slot."})
		}
		if msg := rec.Error(); msg != "" {
			text := "Session failed: " + oneLine(msg)
			if rec.State() == session.Finished {
				text = "Writing the result failed: " + oneLine(msg)
			}
			out = append(out, Entry{At: recordTime(worktree), Kind: End, Text: text})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}

// recordTime is when the session record was last written, which is when a
// failure was recorded; the zero time when it can not be told.
func recordTime(worktree string) time.Time {
	if fi, err := os.Stat(session.Path(worktree)); err == nil {
		return fi.ModTime().UTC()
	}
	return time.Time{}
}
