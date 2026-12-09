package sessionlog

import (
	"fmt"
	"time"

	"github.com/yagihash/mudi/internal/state"
)

// Status is the one line shown above the log: what the session is doing.
// started is when the session began; it is used for a running one.
func Status(s state.Session, started, now time.Time) string {
	switch s.Kind() {
	case state.KindRunning:
		return "Session running for " + duration(now.Sub(started)) + "."
	case state.KindQueued:
		return "Session queued, waiting for a free slot."
	case state.KindNeedsInput:
		return "Session needs your input."
	case state.KindEnded:
		if o, ok := state.OutcomeOf(s); ok {
			return "Session ended: " + o.String() + "."
		}
		return "Session ended."
	}
	return "No session yet."
}

func duration(d time.Duration) string {
	m := int(d / time.Minute)
	switch {
	case m < 1:
		return "less than a minute"
	case m < 60:
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}
