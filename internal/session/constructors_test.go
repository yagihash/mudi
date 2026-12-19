package session_test

import (
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/result"
	"github.com/yagihash/mudi/internal/session"
)

// Record has private fields, so outside the package the constructors are the
// only way to make one (a struct literal does not compile). These check that
// each of them refuses the combinations a state rules out.
func TestConstructorsRefuseImpossibleRecords(t *testing.T) {
	q := result.Question{Text: "q"}
	run := session.QueuedRun{At: time.Now(), Prompt: "go"}
	for name, err := range map[string]error{
		"running without pid":           second(session.NewRunning(0, "s", "out")),
		"running without output":        second(session.NewRunning(1, "s", "")),
		"finished without result":       second(session.NewFinished(1, "s", "out", nil)),
		"finished without session id":   second(session.NewFinished(1, "", "out", q)),
		"finished with negative pid":    second(session.NewFinished(-1, "s", "out", q)),
		"write failed without a reason": second(session.NewWriteFailed("s", "out", q, "")),
		"write failed without result":   second(session.NewWriteFailed("s", "out", nil, "e")),
		"written without result":        second(session.NewWritten("s", "out", nil)),
		"written sub_issues":            second(session.NewWritten("s", "out", result.SubIssues{Issues: []result.SubIssue{{Title: "a"}}})),
		"written without session id":    second(session.NewWritten("", "out", q)),
		"failed without error":          second(session.NewFailed("s", "out", "")),
		"rejected without session id":   second(session.NewRejected("", "out")),
		"rejected without output":       second(session.NewRejected("s", "")),
		"stopped without output":        second(session.NewStopped("s", "")),
		"queued without time":           second(session.NewQueued("", "out", session.QueuedRun{Prompt: "go"})),
		"queued without prompt":         second(session.NewQueued("", "out", session.QueuedRun{At: run.At})),
		"queued resume without id":      second(session.NewQueued("", "out", session.QueuedRun{At: run.At, Prompt: "go", Mode: session.ModeResume})),
		"queued without output":         second(session.NewQueued("", "", run)),
	} {
		if err == nil {
			t.Errorf("%s: constructor accepted it", name)
		}
	}
}

func TestZeroRecordCannotBeSaved(t *testing.T) {
	if err := session.Save(t.TempDir(), session.Record{}); err == nil {
		t.Error("Save accepted the zero Record")
	}
}

func second(_ session.Record, err error) error { return err }

func TestAnswerNeedsResume(t *testing.T) {
	if _, err := session.NewMode(false, true); err == nil {
		t.Error("an answer that does not continue a session was made")
	}
	for _, c := range []struct {
		resume, answer bool
		want           session.Mode
	}{{false, false, session.ModeFresh}, {true, false, session.ModeResume}, {true, true, session.ModeAnswer}} {
		got, err := session.NewMode(c.resume, c.answer)
		if err != nil || got != c.want {
			t.Errorf("NewMode(%v, %v) = %v, %v", c.resume, c.answer, got, err)
		}
	}
}
