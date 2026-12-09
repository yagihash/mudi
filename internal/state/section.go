package state

// Section is a group of issues on the screen.
type Section int

const (
	InReview Section = iota + 1
	NotStartedSection
	InProgress
	Done
)

// Sections is the order the sections are shown in.
var Sections = []Section{InReview, NotStartedSection, InProgress, Done}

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
func SectionOf(i Issue) Section {
	switch s := i.session(); s.Kind() {
	case KindNotStarted:
		return NotStartedSection
	case KindRunning, KindQueued, KindNeedsInput:
		return InProgress
	default: // KindEnded
		if o, _ := OutcomeOf(s); o == PRsOpened {
			if closed, total := i.SubCounts(); closed < total {
				return InReview
			}
		}
		return Done
	}
}

// Action is what enter does on an issue.
type Action int

const (
	ActionNone Action = iota
	ActionStart
	ActionAnswer
	ActionRequestFix
)

// EnterAction decides what enter does on an issue.
func EnterAction(i Issue) Action {
	switch SectionOf(i) {
	case NotStartedSection:
		return ActionStart
	case InReview:
		return ActionRequestFix
	case InProgress:
		if i.session().Kind() == KindNeedsInput {
			return ActionAnswer
		}
	}
	return ActionNone
}
