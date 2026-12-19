package github_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/state"
)

func TestSetIssueStatusSetsIssueAndOpenSubIssues(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, Status: "Todo", SubIssues: []githubtest.SubIssue{
		{Number: 2, State: githubtest.IssueOpen},
		{Number: 3, State: githubtest.IssueClosed, Status: "Done"},
		{Number: 4, State: githubtest.IssueOpen, Status: "In progress"},
	}})
	c := client(t, fake)
	if err := c.SetIssueStatus(context.Background(), repo, 1, state.StatusInProgress); err != nil {
		t.Fatal(err)
	}
	for n, want := range map[int]string{1: "In progress", 2: "In progress", 3: "Done", 4: "In progress"} {
		if got := fake.Status(n); got != want {
			t.Errorf("status of #%d = %q, want %q", n, got, want)
		}
	}
	// The closed sub-issue is not written (GitHub would reopen it), and an
	// issue that has the status already is not written either.
	if got, want := fake.StatusSets(), []int{1, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("written = %v, want %v", got, want)
	}
	if !fake.Closed(3) {
		t.Error("the closed sub-issue was reopened")
	}

	if err := c.SetIssueStatus(context.Background(), repo, 1, state.StatusInReview); err != nil {
		t.Fatal(err)
	}
	for n, want := range map[int]string{1: "In review", 2: "In review", 3: "Done", 4: "In review"} {
		if got := fake.Status(n); got != want {
			t.Errorf("status of #%d = %q, want %q", n, got, want)
		}
	}
	if err := c.SetIssueStatus(context.Background(), repo, 1, state.StatusBacklog); err != nil {
		t.Fatal(err)
	}
	for n, want := range map[int]string{1: "Backlog", 2: "Backlog", 3: "Done", 4: "Backlog"} {
		if got := fake.Status(n); got != want {
			t.Errorf("status of #%d = %q, want %q", n, got, want)
		}
	}
	if err := c.SetIssueStatus(context.Background(), repo, 1, state.StatusInReview); err != nil {
		t.Fatal(err)
	}
	// Again changes nothing.
	before := len(fake.StatusSets())
	if err := c.SetIssueStatus(context.Background(), repo, 1, state.StatusInReview); err != nil {
		t.Fatal(err)
	}
	if got := len(fake.StatusSets()); got != before {
		t.Errorf("a repeat wrote %d statuses", got-before)
	}
}

func TestSetIssueStatusLeavesClosedIssue(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, State: githubtest.IssueClosed, Status: "Done",
		SubIssues: []githubtest.SubIssue{{Number: 2, State: githubtest.IssueOpen}}})
	if err := client(t, fake).SetIssueStatus(context.Background(), repo, 1, state.StatusInReview); err != nil {
		t.Fatal(err)
	}
	if !fake.Closed(1) || fake.Status(1) != "Done" {
		t.Errorf("the closed issue was changed: closed %v, status %q", fake.Closed(1), fake.Status(1))
	}
	// Its open sub-issue still follows.
	if got := fake.Status(2); got != "In review" {
		t.Errorf("sub-issue status = %q, want In review", got)
	}
}

func TestSetIssueStatusUnchangedWritesNothing(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, Status: "Todo"})
	if err := client(t, fake).SetIssueStatus(context.Background(), repo, 1, state.StatusUnchanged); err != nil {
		t.Fatal(err)
	}
	if got := fake.StatusSets(); len(got) != 0 {
		t.Errorf("written = %v", got)
	}
}

// A repository without issue statuses, or without one of the name, is left
// alone, and that is not an error.
func TestSetIssueStatusWithoutStatusesDoesNothing(t *testing.T) {
	for name, offered := range map[string][]githubtest.Status{
		"none":       nil,
		"other name": {{ID: "IS_x", Name: "Doing"}, {ID: "IS_y", Name: "in progress "}},
	} {
		fake := githubtest.New(t, "o/r")
		fake.SetIssues(githubtest.Issue{Number: 1})
		fake.SetStatuses(offered...)
		if err := client(t, fake).SetIssueStatus(context.Background(), repo, 1, state.StatusInProgress); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if got := fake.StatusSets(); len(got) != 0 {
			t.Errorf("%s: written = %v", name, got)
		}
	}
}

func TestSetIssueStatusErrors(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	c := client(t, fake)
	// An unknown issue comes back null.
	if err := c.SetIssueStatus(context.Background(), repo, 9, state.StatusInProgress); err == nil {
		t.Error("want an error for an unknown issue")
	}
	fake.SetRaw(githubtest.OpIssueStatus, `{"data":{"repository":{"planningStatuses":{"nodes":[{"id":"IS_p","name":"In progress"}]},"issue":{"id":"I_1","status":null,"subIssues":{"nodes":[]}}}}}`)
	if err := c.SetIssueStatus(context.Background(), repo, 1, state.StatusInProgress); err == nil || !strings.Contains(err.Error(), "no state") {
		t.Errorf("want an error for an issue without a state, got %v", err)
	}
	fake.SetRaw(githubtest.OpIssueStatus, `{"errors":[{"message":"Field 'planningStatuses' doesn't exist"}]}`)
	err := c.SetIssueStatus(context.Background(), repo, 1, state.StatusInProgress)
	if err == nil || !strings.Contains(err.Error(), "#1") || !strings.Contains(err.Error(), "In progress") {
		t.Errorf("want an error naming the issue and the status, got %v", err)
	}
}

// A sub-issue that fails does not stop the others.
func TestSetIssueStatusGoesOnAfterAFailure(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, SubIssues: []githubtest.SubIssue{
		{Number: 2, State: githubtest.IssueOpen}, {Number: 3, State: githubtest.IssueOpen},
	}})
	fake.SetRaw(githubtest.OpIssueStatus, `{"data":{"repository":{"planningStatuses":{"nodes":[{"id":"IS_progress","name":"In progress"}]},"issue":{"id":"I_1","state":"OPEN","status":null,"subIssues":{"nodes":[{"id":"I_77","number":77,"state":"OPEN","status":null,"repository":{"nameWithOwner":"o/r"}},{"id":"I_3","number":3,"state":"OPEN","status":null,"repository":{"nameWithOwner":"O/R"}}]}}}}}`)
	err := client(t, fake).SetIssueStatus(context.Background(), repo, 1, state.StatusInProgress)
	if err == nil || !strings.Contains(err.Error(), "sub-issue #77") {
		t.Errorf("want an error for sub-issue #77, got %v", err)
	}
	if got := fake.Status(1) + "/" + fake.Status(3); got != "In progress/In progress" {
		t.Errorf("statuses = %s", got)
	}
}

// A sub-issue of another repository has statuses of its own: it is not
// written with the management repository's.
func TestSetIssueStatusLeavesSubIssuesOfOtherRepositories(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, SubIssues: []githubtest.SubIssue{{Number: 3, State: githubtest.IssueOpen}}})
	fake.SetRaw(githubtest.OpIssueStatus, `{"data":{"repository":{"planningStatuses":{"nodes":[{"id":"IS_progress","name":"In progress"}]},"issue":{"id":"I_1","state":"OPEN","status":null,"subIssues":{"nodes":[{"id":"I_3","number":3,"state":"OPEN","status":null,"repository":{"nameWithOwner":"o/other"}},{"id":"I_9","number":9,"state":"OPEN","status":null,"repository":null}]}}}}}`)
	if err := client(t, fake).SetIssueStatus(context.Background(), repo, 1, state.StatusInProgress); err != nil {
		t.Fatal(err)
	}
	if got, want := fake.StatusSets(), []int{1}; !reflect.DeepEqual(got, want) {
		t.Errorf("written = %v, want %v", got, want)
	}
}
