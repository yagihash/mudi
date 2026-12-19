package state

import "testing"

func TestIssueStatusOf(t *testing.T) {
	ni, err := NeedsInput("which repo?")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := NeedsPlanApproval("1. do it")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		s    Session
		want IssueStatus
	}{
		{"nil", nil, StatusUnchanged},
		{"not started", NotStarted(), StatusUnchanged},
		{"queued", Queued(), StatusInProgress},
		{"running", Running(), StatusInProgress},
		{"question", ni, StatusInProgress},
		{"plan", plan, StatusInProgress},
		{"failed", endedSession(t, Failed), StatusInProgress},
		{"rejected", endedSession(t, Rejected), StatusUnchanged},
		{"stopped", endedSession(t, Stopped), StatusInProgress},
		{"prs opened", endedSession(t, PRsOpened), StatusInReview},
		{"commented", endedSession(t, Commented), StatusInReview},
		{"needs human", endedSession(t, NeedsHuman), StatusBacklog},
		{"unclear", endedSession(t, Unclear), StatusBacklog},
	}
	for _, c := range cases {
		if got := IssueStatusOf(c.s); got != c.want {
			t.Errorf("%s: IssueStatusOf = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestIssueStatusNames(t *testing.T) {
	if StatusInProgress.Name() != "In progress" || StatusInReview.Name() != "In review" || StatusBacklog.Name() != "Backlog" || StatusUnchanged.Name() != "" {
		t.Errorf("names: %q %q %q %q", StatusInProgress.Name(), StatusInReview.Name(), StatusBacklog.Name(), StatusUnchanged.Name())
	}
}
