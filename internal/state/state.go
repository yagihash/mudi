// Package state holds the domain types of an issue and its session, and the
// single place that decides which section an issue is shown in and what enter
// does on it.
package state

import "fmt"

// Outcome is how an ended session finished.
type Outcome int

const (
	PRsOpened Outcome = iota + 1
	Commented
	NeedsHuman
	Unclear
	// Failed is a session that crashed or whose claude failed. It is not
	// written to GitHub.
	Failed
	// Rejected is a session the user ended by rejecting its plan. It is
	// decided by mudi, not by claude, and is not written to GitHub.
	Rejected
	// Stopped is a session the user stopped while it ran or waited in the
	// queue. It is decided by mudi, not by claude, and is not written to
	// GitHub. Its worktree is kept, so it can be continued.
	Stopped
)

func (o Outcome) valid() bool { return o >= PRsOpened && o <= Stopped }

func (o Outcome) String() string {
	switch o {
	case PRsOpened:
		return "PRs opened"
	case Commented:
		return "Commented"
	case NeedsHuman:
		return "Needs human"
	case Unclear:
		return "Unclear"
	case Failed:
		return "Failed"
	case Rejected:
		return "Rejected"
	case Stopped:
		return "Stopped"
	}
	return fmt.Sprintf("Outcome(%d)", int(o))
}

// Kind names the shape of a Session.
type Kind int

const (
	KindNotStarted Kind = iota + 1
	KindRunning
	KindNeedsInput
	KindQueued
	KindEnded
)

// Session is the state of the session of an issue. It is sealed: the only
// implementations are the unexported types below, and the only way to get one
// is a constructor, so a state can not carry data that does not belong to it
// (an outcome on a running session, a needs-input without a question).
type Session interface {
	Kind() Kind
	sealed()
}

type (
	notStarted struct{}
	running    struct{}
	queued     struct{}
	needsInput struct {
		question string
		plan     bool
	}
	ended struct {
		outcome    Outcome
		waitingFor string
		prURLs     []string
	}
)

func (notStarted) Kind() Kind { return KindNotStarted }
func (running) Kind() Kind    { return KindRunning }
func (queued) Kind() Kind     { return KindQueued }
func (needsInput) Kind() Kind { return KindNeedsInput }
func (ended) Kind() Kind      { return KindEnded }

func (notStarted) sealed() {}
func (running) sealed()    {}
func (queued) sealed()     {}
func (needsInput) sealed() {}
func (ended) sealed()      {}

// NotStarted is the state of an issue that has no session.
func NotStarted() Session { return notStarted{} }

// Running is a session that is working.
func Running() Session { return running{} }

// Queued is a session that waits for a free slot.
func Queued() Session { return queued{} }

// NeedsInput is a session that waits for the user to answer question.
func NeedsInput(question string) (Session, error) {
	if question == "" {
		return nil, fmt.Errorf("state: needs input requires a question")
	}
	return needsInput{question: question}, nil
}

// NeedsPlanApproval is a session that stopped with a plan, waiting for the
// user to approve it, reject it or say what to change. It is a different
// constructor from NeedsInput so that only a plan can be approved.
func NeedsPlanApproval(plan string) (Session, error) {
	if plan == "" {
		return nil, fmt.Errorf("state: a plan needs its text")
	}
	return needsInput{question: plan, plan: true}, nil
}

// Ended is a session that finished with outcome.
func Ended(outcome Outcome) (Session, error) {
	if !outcome.valid() {
		return nil, fmt.Errorf("state: unknown outcome %d", int(outcome))
	}
	return ended{outcome: outcome}, nil
}

// EndedWaiting is a session that finished with outcome and said what it
// waits for before the work can go on (another piece of work, an outside
// event, a date). An empty waitingFor is the same as Ended.
func EndedWaiting(outcome Outcome, waitingFor string) (Session, error) {
	s, err := Ended(outcome)
	if err != nil {
		return nil, err
	}
	e := s.(ended)
	e.waitingFor = waitingFor
	return e, nil
}

// EndedReporting is EndedWaiting for a session that also reported the pull
// requests it opened or fixed (UntrackedPRs).
func EndedReporting(outcome Outcome, waitingFor string, prURLs []string) (Session, error) {
	s, err := EndedWaiting(outcome, waitingFor)
	if err != nil {
		return nil, err
	}
	e := s.(ended)
	e.prURLs = append([]string(nil), prURLs...)
	return e, nil
}

// WaitingFor returns what an ended session said it waits for; empty when it
// is not ended or said nothing.
func WaitingFor(s Session) string {
	e, _ := s.(ended)
	return e.waitingFor
}

// UntrackedPRs returns the pull requests the ended session of the issue
// reported when mudi can not follow any of them: it ended with PRsOpened and
// said which pull requests, and the issue has no sub-issue. mudi knows a pull
// request, and whether it is merged, only as what closes a sub-issue, so these
// are neither shown nor counted, and without this the issue would be Done the
// moment its session ends. It is nil in every other case.
//
// It is all or nothing on purpose. With sub-issues, a reported pull request
// that is not among PRs can still be a second one that closes the same
// sub-issue (only one is kept for each), and closed sub-issues are the user's
// word that the work is over.
func UntrackedPRs(i Issue) []string {
	e, ok := i.session().(ended)
	if !ok || e.outcome != PRsOpened || len(i.SubIssues) > 0 {
		return nil
	}
	return e.prURLs
}

// Question returns the question of a needs-input session; for a plan it is
// the text of the plan.
func Question(s Session) (string, bool) {
	n, ok := s.(needsInput)
	return n.question, ok
}

// OutcomeOf returns the outcome of an ended session.
func OutcomeOf(s Session) (Outcome, bool) {
	e, ok := s.(ended)
	return e.outcome, ok
}

// PRState is the state of a pull request.
type PRState int

const (
	PROpen PRState = iota + 1
	PRMerged
	PRClosed
)

// PR is a pull request.
type PR struct {
	URL   string
	Title string
	State PRState
}

// SubIssue is a sub-issue of an issue. ClosedBy is the pull request that
// closes it, if there is one.
type SubIssue struct {
	Number   int
	Title    string
	Closed   bool
	ClosedBy *PR
}

// Issue is an issue of the management repository with its session.
type Issue struct {
	Number    int
	Title     string
	Body      string
	URL       string
	SubIssues []SubIssue
	Session   Session // nil means NotStarted
}

func (i Issue) session() Session {
	if i.Session == nil {
		return NotStarted()
	}
	return i.Session
}

// SubCounts returns how many sub-issues are closed, and how many there are.
func (i Issue) SubCounts() (closed, total int) {
	for _, s := range i.SubIssues {
		if s.Closed {
			closed++
		}
	}
	return closed, len(i.SubIssues)
}

// PRDone reports whether the work of pull request pr of the issue is over:
// it is merged, or every sub-issue it closes is closed. A sub-issue is closed
// for any reason (by a pull request, by hand, as not planned or a duplicate),
// so a pull request that was left open or closed without merging does not
// keep a finished sub-issue from counting as done. It is the only place that
// decides this; PRProgress counts with it, and the detail screen says why an
// unmerged pull request is done.
func (i Issue) PRDone(pr PR) bool {
	if pr.State == PRMerged {
		return true
	}
	closes := false
	for _, s := range i.SubIssues {
		if s.ClosedBy == nil || s.ClosedBy.URL != pr.URL {
			continue
		}
		if !s.Closed {
			return false
		}
		closes = true
	}
	return closes
}

// openPR reports whether a pull request of the issue is not done yet
// (PRDone): open, or closed without merging while a sub-issue it closes is
// still open.
func (i Issue) openPR() bool {
	for _, p := range i.PRs() {
		if !i.PRDone(p) {
			return true
		}
	}
	return false
}

// subWithoutPR reports whether an open sub-issue of the issue has no pull
// request yet.
func (i Issue) subWithoutPR() bool {
	for _, s := range i.SubIssues {
		if !s.Closed && s.ClosedBy == nil {
			return true
		}
	}
	return false
}

// PRProgress returns what the pull request column shows: how many pull
// requests are done (PRDone), how many there are, and whether any pull
// request exists. A pull request that closes several sub-issues is counted
// once, as in PRs. The total is the pull requests plus the open sub-issues
// that have no pull request yet; a closed sub-issue with no pull request is
// finished and adds nothing.
func (i Issue) PRProgress() (done, total int, hasPR bool) {
	prs := i.PRs()
	for _, p := range prs {
		if i.PRDone(p) {
			done++
		}
	}
	total = len(prs)
	for _, s := range i.SubIssues {
		if s.ClosedBy == nil && !s.Closed {
			total++
		}
	}
	return done, total, len(prs) > 0
}

// PRs returns the pull requests that close the sub-issues, each once, in the
// order of the sub-issues.
func (i Issue) PRs() []PR {
	var out []PR
	seen := map[string]bool{}
	for _, s := range i.SubIssues {
		if s.ClosedBy == nil || seen[s.ClosedBy.URL] {
			continue
		}
		seen[s.ClosedBy.URL] = true
		out = append(out, *s.ClosedBy)
	}
	return out
}
