package state

// Section is a group of issues on the screen.
type Section int

const (
	InReview Section = iota + 1
	NotStartedSection
	InProgress
	Done
)

// Sections is the order the sections are shown in. It returns a new slice
// each time, so a caller can not change the order for everyone else.
func Sections() []Section {
	return []Section{InReview, NotStartedSection, InProgress, Done}
}

func (s Section) String() string {
	switch s {
	case InReview:
		return "In review"
	case NotStartedSection:
		return "Not started"
	case InProgress:
		return "In progress"
	case Done:
		return "Done"
	}
	return "Unknown"
}

// SectionOf decides the section of an issue. It is the only place that does.
//
// An ended session is In review when a pull request of the issue is not done
// yet (Issue.PRDone), whatever it ended with, or when it opened pull requests
// and a sub-issue is still open. Failed and Stopped stay In progress, and a
// rejected plan is Done.
func SectionOf(i Issue) Section {
	switch s := i.session(); s.Kind() {
	case KindNotStarted:
		return NotStartedSection
	case KindRunning, KindQueued, KindNeedsInput:
		return InProgress
	default: // KindEnded
		o, _ := OutcomeOf(s)
		if o == Failed || o == Stopped {
			return InProgress
		}
		// A rejected plan stays Done even with an open pull request from an
		// earlier session: launch refuses any start over its record
		// (launch.ErrRejected), so a fix could not be requested.
		if o == Rejected {
			return Done
		}
		if i.openPR() {
			return InReview
		}
		if o == PRsOpened {
			if closed, total := i.SubCounts(); closed < total {
				return InReview
			}
		}
		return Done
	}
}

// PlanActions reports whether the plan keys (approve, reject) work on an
// issue: only when its session stopped with a plan. It is the only place that
// decides this.
func PlanActions(i Issue) bool {
	n, ok := i.session().(needsInput)
	return ok && n.plan
}

// Stoppable reports whether the user can stop the session of an issue: only
// while it runs or waits in the queue. It is the only place that decides this.
func Stoppable(i Issue) bool {
	k := i.session().Kind()
	return k == KindRunning || k == KindQueued
}

// Action is what enter does on an issue.
type Action int

const (
	ActionNone Action = iota
	ActionStart
	ActionAnswer
	ActionRequestFix
	// ActionRetry runs a failed session again: resume it when it has a
	// session id, otherwise start over.
	ActionRetry
	// ActionOpenPlan opens the plan screen of a session that stopped with a
	// plan; the plan is answered there, not on the list.
	ActionOpenPlan
	// ActionRestart starts a new session for an issue whose session ended
	// (Done), with the user's request added like a start. The old session is
	// not resumed.
	ActionRestart
	// ActionContinue gives a session the user stopped its next instruction:
	// it resumes the same session when it has a session id, otherwise it
	// starts over with the instruction added like a start.
	ActionContinue
)

// EnterAction decides what enter does on an issue.
func EnterAction(i Issue) Action {
	switch SectionOf(i) {
	case NotStartedSection:
		return ActionStart
	case InReview:
		return ActionRequestFix
	case InProgress:
		if PlanActions(i) {
			return ActionOpenPlan
		}
		if i.session().Kind() == KindNeedsInput {
			return ActionAnswer
		}
		switch o, _ := OutcomeOf(i.session()); o {
		case Failed:
			return ActionRetry
		case Stopped:
			return ActionContinue
		}
	case Done:
		// A rejected plan is not started again: launch refuses any start over
		// its record (launch.ErrRejected).
		if o, _ := OutcomeOf(i.session()); o != Rejected {
			return ActionRestart
		}
	}
	return ActionNone
}
