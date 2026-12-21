package state

// IssueStatus is the status (GitHub's issue statuses) mudi gives an issue of
// the management repository. mudi only ever sets these three: closing an issue
// (Done, Not planned, Duplicate) is always the user's.
type IssueStatus int

const (
	// StatusUnchanged leaves the issue's status as it is.
	StatusUnchanged IssueStatus = iota
	StatusInProgress
	StatusInReview
	StatusBacklog
)

// Name is the name of the status on GitHub. The status is looked up by it
// in the repository; its id differs from repository to repository.
func (s IssueStatus) Name() string {
	switch s {
	case StatusInProgress:
		return "In progress"
	case StatusInReview:
		return "In review"
	case StatusBacklog:
		return "Backlog"
	}
	return ""
}

func (s IssueStatus) String() string {
	if n := s.Name(); n != "" {
		return n
	}
	return "Unchanged"
}

// IssueStatusOf decides the status of an issue whose session is s. It is the
// only place that does.
//
//   - NotStarted: unchanged
//   - Queued, Running, NeedsInput (a question or a plan), Ended Failed, Ended
//     Stopped (the user stopped it; it is continued from here): In progress
//   - Ended Rejected: unchanged
//   - Ended NeedsHuman or Unclear: Backlog (back to the user before anything
//     is worked on)
//   - Ended PRsOpened (whatever its sub-issues are) or Commented: In review,
//     also when the issue is On hold (state.SectionOf): it waits as much as
//     one waiting for a merge
func IssueStatusOf(s Session) IssueStatus {
	if s == nil {
		return StatusUnchanged
	}
	switch s.Kind() {
	case KindQueued, KindRunning, KindNeedsInput:
		return StatusInProgress
	case KindEnded:
		switch o, _ := OutcomeOf(s); o {
		case Failed, Stopped:
			return StatusInProgress
		case Rejected:
			return StatusUnchanged
		case NeedsHuman, Unclear:
			return StatusBacklog
		}
		return StatusInReview
	}
	return StatusUnchanged
}
