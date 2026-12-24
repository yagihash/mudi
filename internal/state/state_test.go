package state

import "testing"

func endedSession(t *testing.T, o Outcome) Session {
	t.Helper()
	s, err := Ended(o)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSectionAndEnterAction(t *testing.T) {
	ni, err := NeedsInput("which repo?")
	if err != nil {
		t.Fatal(err)
	}
	subs := map[string][]SubIssue{
		"none":      nil,
		"someOpen":  {{Number: 1, Closed: true}, {Number: 2}},
		"allClosed": {{Number: 1, Closed: true}, {Number: 2, Closed: true}},
	}
	type c struct {
		name    string
		session Session
		section map[string]Section // by sub-issue case
		action  map[string]Action
	}
	all := func(s Section, a Action) (map[string]Section, map[string]Action) {
		return map[string]Section{"none": s, "someOpen": s, "allClosed": s},
			map[string]Action{"none": a, "someOpen": a, "allClosed": a}
	}
	var cases []c
	add := func(name string, s Session, sec Section, act Action) {
		a, b := all(sec, act)
		cases = append(cases, c{name, s, a, b})
	}
	add("not started", NotStarted(), NotStartedSection, ActionStart)
	add("running", Running(), InProgress, ActionNone)
	add("queued", Queued(), InProgress, ActionNone)
	add("needs input", ni, InProgress, ActionAnswer)
	for _, o := range []Outcome{Commented, NeedsHuman, Unclear} {
		add("ended "+o.String(), endedSession(t, o), Done, ActionRestart)
	}
	add("ended Failed", endedSession(t, Failed), InProgress, ActionRetry)
	add("ended Rejected", endedSession(t, Rejected), Done, ActionNone)
	// A session the user stopped stays in progress, and enter gives it the
	// next instruction.
	add("ended Stopped", endedSession(t, Stopped), InProgress, ActionContinue)
	pl, err := NeedsPlanApproval("the plan")
	if err != nil {
		t.Fatal(err)
	}
	add("plan", pl, InProgress, ActionOpenPlan)
	cases = append(cases, c{
		name:    "ended PRs opened",
		session: endedSession(t, PRsOpened),
		section: map[string]Section{"none": Done, "someOpen": OnHold, "allClosed": Done},
		action:  map[string]Action{"none": ActionRestart, "someOpen": ActionRequestFix, "allClosed": ActionRestart},
	})

	for _, tc := range cases {
		for k, ss := range subs {
			i := Issue{Number: 1, SubIssues: ss, Session: tc.session}
			if got := SectionOf(i); got != tc.section[k] {
				t.Errorf("%s/%s: section = %v, want %v", tc.name, k, got, tc.section[k])
			}
			if got := EnterAction(i); got != tc.action[k] {
				t.Errorf("%s/%s: action = %v, want %v", tc.name, k, got, tc.action[k])
			}
		}
	}
}

func TestNilSessionIsNotStarted(t *testing.T) {
	if got := SectionOf(Issue{}); got != NotStartedSection {
		t.Errorf("section = %v", got)
	}
}

func TestConstructorsRejectMissingValues(t *testing.T) {
	if _, err := NeedsInput(""); err == nil {
		t.Error("NeedsInput accepted an empty question")
	}
	if _, err := Ended(0); err == nil {
		t.Error("Ended accepted an unknown outcome")
	}
}

func TestAccessors(t *testing.T) {
	ni, _ := NeedsInput("q?")
	if q, ok := Question(ni); !ok || q != "q?" {
		t.Errorf("Question = %q, %v", q, ok)
	}
	if _, ok := Question(Running()); ok {
		t.Error("running has a question")
	}
	if o, ok := OutcomeOf(endedSession(t, Unclear)); !ok || o != Unclear {
		t.Errorf("OutcomeOf = %v, %v", o, ok)
	}
	if _, ok := OutcomeOf(Running()); ok {
		t.Error("running has an outcome")
	}
}

func TestSectionOrderAndCounts(t *testing.T) {
	want := []string{"In review", "On hold", "Not started", "In progress", "Done"}
	if got := len(Sections()); got != len(want) {
		t.Fatalf("len(Sections) = %d, want %d", got, len(want))
	}
	for n, s := range Sections() {
		if s.String() != want[n] {
			t.Errorf("Sections[%d] = %v", n, s)
		}
	}
	i := Issue{SubIssues: []SubIssue{
		{Closed: true, ClosedBy: &PR{URL: "u1", State: PRMerged}},
		{ClosedBy: &PR{URL: "u2", State: PROpen}},
		{},
	}}
	if c, n := i.SubCounts(); c != 1 || n != 3 {
		t.Errorf("SubCounts = %d/%d", c, n)
	}
	if m, n, _ := i.PRProgress(); m != 1 || n != 3 { // done/total
		t.Errorf("PRProgress = %d/%d", m, n)
	}
}

func TestPRProgress(t *testing.T) {
	merged := &PR{URL: "m", State: PRMerged}
	merged2 := &PR{URL: "m2", State: PRMerged}
	open := &PR{URL: "o", State: PROpen}
	open2 := &PR{URL: "o2", State: PROpen}
	closedPR := &PR{URL: "c", State: PRClosed}
	for _, c := range []struct {
		name string
		subs []SubIssue
		m, n int
		any  bool
	}{
		{"none", nil, 0, 0, false},
		{"only an open sub without a PR", []SubIssue{{}}, 0, 1, false},
		{"merged and a sub without a PR", []SubIssue{{Closed: true, ClosedBy: merged}, {}}, 1, 2, true},
		{"all merged", []SubIssue{{Closed: true, ClosedBy: merged}, {Closed: true, ClosedBy: merged2}}, 2, 2, true},
		{"closed sub without a PR is not counted", []SubIssue{{Closed: true, ClosedBy: merged}, {Closed: true}}, 1, 1, true},
		{"open PR", []SubIssue{{ClosedBy: open}}, 0, 1, true},
		{"one merged PR closing two subs", []SubIssue{{Closed: true, ClosedBy: merged}, {Closed: true, ClosedBy: merged}}, 1, 1, true},
		{"one open PR closing two subs and a sub without a PR", []SubIssue{{ClosedBy: open}, {ClosedBy: open}, {}}, 0, 2, true},
		// A sub-issue closed without its pull request being merged (by hand,
		// as not planned or a duplicate) is finished: its pull request stays
		// in the total and counts as done.
		{"open PR of a sub closed by hand", []SubIssue{{Closed: true, ClosedBy: open}}, 1, 1, true},
		{"closed PR of a sub closed by hand", []SubIssue{{Closed: true, ClosedBy: closedPR}}, 1, 1, true},
		{"merged, and an open PR of a sub closed by hand", []SubIssue{{Closed: true, ClosedBy: merged}, {Closed: true, ClosedBy: open}}, 2, 2, true},
		{"open PR of a sub closed by hand, and a sub without a PR", []SubIssue{{Closed: true, ClosedBy: open}, {}}, 1, 2, true},
		{"open PR of a sub closed by hand, and another open PR", []SubIssue{{Closed: true, ClosedBy: open}, {ClosedBy: open2}}, 1, 2, true},
		{"closed PR of an open sub", []SubIssue{{ClosedBy: closedPR}}, 0, 1, true},
		{"one open PR closing a closed and an open sub", []SubIssue{{Closed: true, ClosedBy: open}, {ClosedBy: open}}, 0, 1, true},
		{"one open PR closing two closed subs", []SubIssue{{Closed: true, ClosedBy: open}, {Closed: true, ClosedBy: open}}, 1, 1, true},
	} {
		m, n, any := (Issue{SubIssues: c.subs}).PRProgress()
		if m != c.m || n != c.n || any != c.any {
			t.Errorf("%s: PRProgress = %d/%d %v, want %d/%d %v", c.name, m, n, any, c.m, c.n, c.any)
		}
	}
}

func TestPRDone(t *testing.T) {
	for _, c := range []struct {
		name string
		subs []SubIssue
		pr   PR
		want bool
	}{
		{"merged, sub open", []SubIssue{{ClosedBy: &PR{URL: "u", State: PRMerged}}}, PR{URL: "u", State: PRMerged}, true},
		{"open, sub open", []SubIssue{{ClosedBy: &PR{URL: "u", State: PROpen}}}, PR{URL: "u", State: PROpen}, false},
		{"open, sub closed", []SubIssue{{Closed: true, ClosedBy: &PR{URL: "u", State: PROpen}}}, PR{URL: "u", State: PROpen}, true},
		{"closed, sub closed", []SubIssue{{Closed: true, ClosedBy: &PR{URL: "u", State: PRClosed}}}, PR{URL: "u", State: PRClosed}, true},
		{"closed, sub open", []SubIssue{{ClosedBy: &PR{URL: "u", State: PRClosed}}}, PR{URL: "u", State: PRClosed}, false},
		{"open, one of two subs open", []SubIssue{
			{Closed: true, ClosedBy: &PR{URL: "u", State: PROpen}},
			{ClosedBy: &PR{URL: "u", State: PROpen}},
		}, PR{URL: "u", State: PROpen}, false},
		{"open, the open sub is another PR's", []SubIssue{
			{Closed: true, ClosedBy: &PR{URL: "u", State: PROpen}},
			{ClosedBy: &PR{URL: "v", State: PROpen}},
		}, PR{URL: "u", State: PROpen}, true},
		{"open, closes no sub", []SubIssue{{Closed: true}}, PR{URL: "u", State: PROpen}, false},
	} {
		if got := (Issue{SubIssues: c.subs}).PRDone(c.pr); got != c.want {
			t.Errorf("%s: PRDone = %v, want %v", c.name, got, c.want)
		}
	}
}

// A sub-issue closed without its pull request being merged is finished: the
// issue goes from In review to Done when every sub-issue is closed, whatever
// its pull requests are.
func TestSubIssuesClosedWithoutMergeAreDone(t *testing.T) {
	for _, c := range []struct {
		name string
		subs []SubIssue
		want Section
	}{
		{"open PR, sub closed", []SubIssue{{Number: 2, Closed: true, ClosedBy: &PR{URL: "o", State: PROpen}}}, Done},
		{"closed PR, sub closed", []SubIssue{{Number: 2, Closed: true, ClosedBy: &PR{URL: "c", State: PRClosed}}}, Done},
		{"no PR, sub closed", []SubIssue{{Number: 2, Closed: true}}, Done},
		{"merged and open PR, subs closed", []SubIssue{
			{Number: 2, Closed: true, ClosedBy: &PR{URL: "m", State: PRMerged}},
			{Number: 3, Closed: true, ClosedBy: &PR{URL: "o", State: PROpen}},
		}, Done},
		{"open PR, sub closed, another sub open (no PR)", []SubIssue{
			{Number: 2, Closed: true, ClosedBy: &PR{URL: "o", State: PROpen}},
			{Number: 3},
		}, OnHold},
		{"merged PR, its sub still open", []SubIssue{
			{Number: 2, ClosedBy: &PR{URL: "m", State: PRMerged}},
		}, InReview},
	} {
		i := Issue{Number: 1, Session: endedSession(t, PRsOpened), SubIssues: c.subs}
		sec := SectionOf(i)
		if sec != c.want {
			t.Errorf("%s: section = %v, want %v", c.name, sec, c.want)
		}
		// The columns agree with the section: all done exactly when Done.
		done, total, _ := i.PRProgress()
		closed, subs := i.SubCounts()
		if (sec == Done) != (done == total && closed == subs) {
			t.Errorf("%s: section %v but PRs %d/%d, subs %d/%d", c.name, sec, done, total, closed, subs)
		}
	}
}

func TestPlanActions(t *testing.T) {
	plan, err := NeedsPlanApproval("p")
	if err != nil {
		t.Fatal(err)
	}
	ni, err := NeedsInput("q?")
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		s    Session
		want bool
	}{
		"plan":        {plan, true},
		"needs input": {ni, false},
		"running":     {Running(), false},
		"queued":      {Queued(), false},
		"not started": {NotStarted(), false},
		"nil":         {nil, false},
		"ended":       {endedSession(t, Commented), false},
		"rejected":    {endedSession(t, Rejected), false},
	}
	for name, c := range cases {
		if got := PlanActions(Issue{Session: c.s}); got != c.want {
			t.Errorf("%s: PlanActions = %v, want %v", name, got, c.want)
		}
	}
	if q, ok := Question(plan); !ok || q != "p" {
		t.Errorf("Question(plan) = %q, %v", q, ok)
	}
	if _, err := NeedsPlanApproval(""); err == nil {
		t.Error("NeedsPlanApproval accepted an empty plan")
	}
	if got := Rejected.String(); got != "Rejected" {
		t.Errorf("Rejected.String() = %q", got)
	}
}

func TestStoppable(t *testing.T) {
	ni, err := NeedsInput("q?")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := NeedsPlanApproval("p")
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		s    Session
		want bool
	}{
		"running":     {Running(), true},
		"queued":      {Queued(), true},
		"not started": {NotStarted(), false},
		"nil":         {nil, false},
		"needs input": {ni, false},
		"plan":        {plan, false},
		"failed":      {endedSession(t, Failed), false},
		"stopped":     {endedSession(t, Stopped), false},
		"commented":   {endedSession(t, Commented), false},
	}
	for name, c := range cases {
		if got := Stoppable(Issue{Session: c.s}); got != c.want {
			t.Errorf("%s: Stoppable = %v, want %v", name, got, c.want)
		}
	}
	if got := Stopped.String(); got != "Stopped" {
		t.Errorf("Stopped.String() = %q", got)
	}
}

// An ordered job whose first stage is merged and whose second has no PR yet
// is On hold, and enter sends a rework ("go on to the next step").
func TestMergedFirstStageWithWaitingSecondStageIsOnHoldAndReworkable(t *testing.T) {
	i := Issue{Number: 1, Session: endedSession(t, PRsOpened), SubIssues: []SubIssue{
		{Number: 2, Closed: true, ClosedBy: &PR{State: PRMerged}},
		{Number: 3},
	}}
	if got := SectionOf(i); got != OnHold {
		t.Errorf("section = %v, want On hold", got)
	}
	if got := EnterAction(i); got != ActionRequestFix {
		t.Errorf("action = %v, want request fix", got)
	}
}

// A sub-issue added after the first pull request was merged (by a later
// follow-up) counts like the others: with its own open pull request the issue
// is In review again, at 1/2, and without one yet it is On hold.
func TestSubIssueAddedAfterAMergeIsCounted(t *testing.T) {
	merged := SubIssue{Number: 2, Closed: true, ClosedBy: &PR{URL: "m", State: PRMerged}}
	withPR := Issue{Number: 1, Session: endedSession(t, PRsOpened), SubIssues: []SubIssue{
		merged, {Number: 3, ClosedBy: &PR{URL: "o", State: PROpen}},
	}}
	if got := SectionOf(withPR); got != InReview {
		t.Errorf("with its PR: section = %v, want In review", got)
	}
	if m, n, _ := withPR.PRProgress(); m != 1 || n != 2 {
		t.Errorf("with its PR: PRProgress = %d/%d, want 1/2", m, n)
	}
	if got := IssueStatusOf(withPR.Session); got != StatusInReview {
		t.Errorf("with its PR: status = %v, want In review", got)
	}
	noPR := Issue{Number: 1, Session: endedSession(t, PRsOpened), SubIssues: []SubIssue{merged, {Number: 3}}}
	if got := SectionOf(noPR); got != OnHold {
		t.Errorf("without a PR: section = %v, want On hold", got)
	}
	if m, n, _ := noPR.PRProgress(); m != 1 || n != 2 {
		t.Errorf("without a PR: PRProgress = %d/%d, want 1/2", m, n)
	}
}

// An ended session is In review while a pull request of the issue is not done
// (PRDone), whatever it ended with, and enter requests a fix. Failed and
// Stopped stay In progress, and a rejected plan stays Done, since a fix could
// not be started over its record.
func TestOpenPRIsInReviewWhateverTheOutcome(t *testing.T) {
	prs := map[string][]SubIssue{
		"open PR":             {{Number: 2, ClosedBy: &PR{URL: "o", State: PROpen}}},
		"closed PR, sub open": {{Number: 2, ClosedBy: &PR{URL: "c", State: PRClosed}}},
		"merged and open PR, subs closed but one": {
			{Number: 2, Closed: true, ClosedBy: &PR{URL: "m", State: PRMerged}},
			{Number: 3, ClosedBy: &PR{URL: "o", State: PROpen}},
		},
	}
	done := map[string][]SubIssue{
		"merged PR":           {{Number: 2, Closed: true, ClosedBy: &PR{URL: "m", State: PRMerged}}},
		"open PR, sub closed": {{Number: 2, Closed: true, ClosedBy: &PR{URL: "o", State: PROpen}}},
		"no PR":               nil,
	}
	for _, c := range []struct {
		o          Outcome
		sec        Section
		act        Action
		doneSec    Section
		doneAction Action
	}{
		{PRsOpened, InReview, ActionRequestFix, Done, ActionRestart},
		{Commented, InReview, ActionRequestFix, Done, ActionRestart},
		{NeedsHuman, InReview, ActionRequestFix, Done, ActionRestart},
		{Unclear, InReview, ActionRequestFix, Done, ActionRestart},
		{Failed, InProgress, ActionRetry, InProgress, ActionRetry},
		{Stopped, InProgress, ActionContinue, InProgress, ActionContinue},
		{Rejected, Done, ActionNone, Done, ActionNone},
	} {
		for name, subs := range prs {
			i := Issue{Number: 1, Session: endedSession(t, c.o), SubIssues: subs}
			if got := SectionOf(i); got != c.sec {
				t.Errorf("%v/%s: section = %v, want %v", c.o, name, got, c.sec)
			}
			if got := EnterAction(i); got != c.act {
				t.Errorf("%v/%s: action = %v, want %v", c.o, name, got, c.act)
			}
		}
		for name, subs := range done {
			i := Issue{Number: 1, Session: endedSession(t, c.o), SubIssues: subs}
			if got := SectionOf(i); got != c.doneSec {
				t.Errorf("%v/%s: section = %v, want %v", c.o, name, got, c.doneSec)
			}
			if got := EnterAction(i); got != c.doneAction {
				t.Errorf("%v/%s: action = %v, want %v", c.o, name, got, c.doneAction)
			}
		}
	}
}

func TestOutcomeStringsAreCapitalized(t *testing.T) {
	for o := PRsOpened; o <= Stopped; o++ {
		s := o.String()
		if s == "" || s[0] < 'A' || s[0] > 'Z' {
			t.Errorf("%d: %q does not start with a capital letter", int(o), s)
		}
	}
}

func waitingSession(t *testing.T, o Outcome, what string) Session {
	t.Helper()
	s, err := EndedWaiting(o, what)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// An ended session is On hold when it has no unfinished pull request and it
// waits for something: what it said (WaitingFor), or an open sub-issue that
// has no pull request. An unfinished pull request keeps it In review, and
// Failed, Stopped and Rejected keep their sections. Enter requests a fix.
func TestOnHold(t *testing.T) {
	openPR := []SubIssue{{Number: 2, ClosedBy: &PR{URL: "o", State: PROpen}}}
	merged := []SubIssue{{Number: 2, Closed: true, ClosedBy: &PR{URL: "m", State: PRMerged}}}
	waitingSub := []SubIssue{
		{Number: 2, Closed: true, ClosedBy: &PR{URL: "m", State: PRMerged}},
		{Number: 3},
	}
	openPRAndWaitingSub := []SubIssue{
		{Number: 2, ClosedBy: &PR{URL: "o", State: PROpen}},
		{Number: 3},
	}
	for _, c := range []struct {
		name string
		s    Session
		subs []SubIssue
		sec  Section
		act  Action
	}{
		{"waiting, no subs", waitingSession(t, Commented, "the release"), nil, OnHold, ActionRequestFix},
		{"waiting, merged PR", waitingSession(t, PRsOpened, "#12"), merged, OnHold, ActionRequestFix},
		// NeedsHuman and Unclear go back to the user, whatever they wait for.
		{"waiting needs human", waitingSession(t, NeedsHuman, "a deploy"), nil, Done, ActionRestart},
		{"waiting unclear", waitingSession(t, Unclear, "a deploy"), nil, Done, ActionRestart},
		{"needs human, sub without PR", endedSession(t, NeedsHuman), waitingSub, Done, ActionRestart},
		// Only a session that opened pull requests is held by a sub-issue.
		{"commented, sub without PR", endedSession(t, Commented), waitingSub, Done, ActionRestart},
		{"waiting, open PR", waitingSession(t, PRsOpened, "#12"), openPR, InReview, ActionRequestFix},
		{"sub without PR", endedSession(t, PRsOpened), waitingSub, OnHold, ActionRequestFix},
		{"sub without PR, open PR", endedSession(t, PRsOpened), openPRAndWaitingSub, InReview, ActionRequestFix},
		{"empty waiting is not waiting", waitingSession(t, Commented, ""), nil, Done, ActionRestart},
		{"waiting failed", waitingSession(t, Failed, "x"), nil, InProgress, ActionRetry},
		{"waiting stopped", waitingSession(t, Stopped, "x"), waitingSub, InProgress, ActionContinue},
		{"waiting rejected", waitingSession(t, Rejected, "x"), waitingSub, Done, ActionNone},
	} {
		i := Issue{Number: 1, Session: c.s, SubIssues: c.subs}
		if got := SectionOf(i); got != c.sec {
			t.Errorf("%s: section = %v, want %v", c.name, got, c.sec)
		}
		if got := EnterAction(i); got != c.act {
			t.Errorf("%s: action = %v, want %v", c.name, got, c.act)
		}
	}
}

func TestWaitingFor(t *testing.T) {
	if got := WaitingFor(waitingSession(t, PRsOpened, "#12")); got != "#12" {
		t.Errorf("WaitingFor = %q", got)
	}
	for name, s := range map[string]Session{
		"ended":   endedSession(t, PRsOpened),
		"running": Running(),
		"nil":     nil,
	} {
		if got := WaitingFor(s); got != "" {
			t.Errorf("%s: WaitingFor = %q, want empty", name, got)
		}
	}
	if _, err := EndedWaiting(0, "x"); err == nil {
		t.Error("EndedWaiting accepted an unknown outcome")
	}
}

func reportingSession(t *testing.T, o Outcome, what string, urls ...string) Session {
	t.Helper()
	s, err := EndedReporting(o, what, urls)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A session that ended with pull requests the issue has no sub-issue for is
// In review, not Done: mudi sees a pull request only through a sub-issue, so
// it can not know that these are merged, and Done would remove the worktree.
// With a sub-issue the issue is judged by its sub-issues, as before, and any
// other outcome does not count the URLs.
func TestReportedPullRequestsWithoutSubIssueKeepTheIssueInReview(t *testing.T) {
	const u = "https://github.com/o/app/pull/7"
	merged := []SubIssue{{Number: 2, Closed: true, ClosedBy: &PR{URL: "m", State: PRMerged}}}
	closedByHand := []SubIssue{{Number: 2, Closed: true}}
	for _, c := range []struct {
		name string
		s    Session
		subs []SubIssue
		sec  Section
		act  Action
		n    int
	}{
		{"reported, no sub-issue", reportingSession(t, PRsOpened, "", u, u+"0"), nil, InReview, ActionRequestFix, 2},
		{"reported and waiting, no sub-issue", reportingSession(t, PRsOpened, "a release", u), nil, OnHold, ActionRequestFix, 1},
		{"reported nothing, no sub-issue", reportingSession(t, PRsOpened, ""), nil, Done, ActionRestart, 0},
		{"reported, the sub-issue's pull request is merged", reportingSession(t, PRsOpened, "", u), merged, Done, ActionRestart, 0},
		{"reported, the sub-issue was closed by hand", reportingSession(t, PRsOpened, "", u), closedByHand, Done, ActionRestart, 0},
		{"commented with URLs", reportingSession(t, Commented, "", u), nil, Done, ActionRestart, 0},
	} {
		i := Issue{Number: 1, Session: c.s, SubIssues: c.subs}
		if got := SectionOf(i); got != c.sec {
			t.Errorf("%s: section = %v, want %v", c.name, got, c.sec)
		}
		if got := EnterAction(i); got != c.act {
			t.Errorf("%s: action = %v, want %v", c.name, got, c.act)
		}
		if got := UntrackedPRs(i); len(got) != c.n {
			t.Errorf("%s: untracked = %q, want %d", c.name, got, c.n)
		}
	}
	if got := UntrackedPRs(Issue{Number: 1}); got != nil {
		t.Errorf("not started: untracked = %q", got)
	}
}
