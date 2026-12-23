package github_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github/githubtest"
)

// none puts no labels and no assignees on a sub-issue.
var none = config.IssueFields{}

func TestAddLabelsTwiceIsOnce(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	c := client(t, fake)
	for range 2 {
		if err := c.AddLabels(context.Background(), repo, 1, []string{"mudi", "plan"}); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := fake.Labels(1), []string{"mudi", "plan"}; !reflect.DeepEqual(got, want) {
		t.Errorf("labels = %q, want %q", got, want)
	}
	// A later, overlapping call adds to the set.
	if err := c.AddLabels(context.Background(), repo, 1, []string{"plan", "done"}); err != nil {
		t.Fatal(err)
	}
	if got, want := fake.Labels(1), []string{"done", "mudi", "plan"}; !reflect.DeepEqual(got, want) {
		t.Errorf("labels = %q, want %q", got, want)
	}
}

func TestAddLabelsUnknownIssueIsError(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	if err := client(t, fake).AddLabels(context.Background(), repo, 9, []string{"x"}); err == nil {
		t.Error("want an error")
	}
}

func TestAddLabelsBrokenResponse(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	fake.SetRawREST("POST", "/issues/1/labels", `[{"id":1}]`)
	if err := client(t, fake).AddLabels(context.Background(), repo, 1, []string{"x"}); err == nil {
		t.Error("want an error for a label with no name")
	}
	fake.SetRawREST("POST", "/issues/1/labels", `[{"name":"other"}]`)
	if err := client(t, fake).AddLabels(context.Background(), repo, 1, []string{"x"}); err == nil {
		t.Error("want an error for a response without the label")
	}
}

func TestAddCommentOncePerKey(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	c := client(t, fake)
	ctx := context.Background()
	for i, wantWrote := range []bool{true, false} {
		wrote, err := c.AddComment(ctx, repo, 1, "s1", "hello")
		if err != nil {
			t.Fatal(err)
		}
		if wrote != wantWrote {
			t.Errorf("call %d: wrote = %v", i, wrote)
		}
	}
	if got, want := fake.Comments(1), []string{"hello\n\n<!-- mudi:s1 -->"}; !reflect.DeepEqual(got, want) {
		t.Errorf("comments = %q, want %q", got, want)
	}
	if _, err := c.AddComment(ctx, repo, 1, "s2", "hello"); err != nil {
		t.Fatal(err)
	}
	if n := len(fake.Comments(1)); n != 2 {
		t.Errorf("a different key gave %d comments, want 2", n)
	}
}

func TestAddCommentFindsMarkOnLaterPage(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	var bodies []string
	for i := range 250 {
		bodies = append(bodies, fmt.Sprintf("c%d", i))
	}
	bodies[230] = "mine\n\n<!-- mudi:late -->"
	fake.SetComments(1, bodies...)
	wrote, err := client(t, fake).AddComment(context.Background(), repo, 1, "late", "mine")
	if err != nil {
		t.Fatal(err)
	}
	if wrote || len(fake.Comments(1)) != 250 {
		t.Errorf("wrote = %v, comments = %d", wrote, len(fake.Comments(1)))
	}
}

func TestAddCommentRejectsBadKey(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	for _, key := range []string{"", "a b", "a-->b", "a--b"} {
		if _, err := client(t, fake).AddComment(context.Background(), repo, 1, key, "x"); err == nil {
			t.Errorf("key %q: want an error", key)
		}
	}
	if n := len(fake.Comments(1)); n != 0 {
		t.Errorf("%d comments written", n)
	}
}

func TestAddCommentBrokenResponses(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	c := client(t, fake)
	fake.SetRawREST("GET", "/issues/1/comments", `[{"id":1}]`)
	if _, err := c.AddComment(context.Background(), repo, 1, "k", "x"); err == nil || !strings.Contains(err.Error(), "no body") {
		t.Errorf("list without body: err = %v", err)
	}
	fake.SetRawREST("GET", "/issues/1/comments", `{}`)
	if _, err := c.AddComment(context.Background(), repo, 1, "k", "x"); err == nil {
		t.Error("list that is not an array: want an error")
	}
}

func TestCreateSubIssueTwiceIsOne(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, Title: "p", URL: "https://github.com/o/r/issues/1"})
	c := client(t, fake)
	var urls []string
	for range 2 {
		u, err := c.CreateSubIssue(context.Background(), repo, 1, "s1", "child", "do it", none)
		if err != nil {
			t.Fatal(err)
		}
		urls = append(urls, u)
	}
	if urls[0] != urls[1] || urls[0] == "" {
		t.Errorf("urls = %q", urls)
	}
	created := fake.Created()
	if len(created) != 1 || created[0].Body != "do it\n\n<!-- mudi:s1 -->" || fake.Parent(created[0].Number) != 1 {
		t.Fatalf("created = %+v", created)
	}
	if want := fmt.Sprintf("https://github.com/o/r/issues/%d", created[0].Number); urls[0] != want {
		t.Errorf("url = %q, want %q", urls[0], want)
	}
	// A different key is a different issue.
	if _, err := c.CreateSubIssue(context.Background(), repo, 1, "s2", "other", "x", none); err != nil {
		t.Fatal(err)
	}
	if n := len(fake.Created()); n != 2 {
		t.Errorf("%d issues, want 2", n)
	}
}

func TestCreateSubIssueRetryAfterLinkFails(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, Title: "p", URL: "https://github.com/o/r/issues/1"})
	c := client(t, fake)
	fake.FailNext("POST", "/issues/1/sub_issues", 500)
	if _, err := c.CreateSubIssue(context.Background(), repo, 1, "s1", "child", "x", none); err == nil {
		t.Fatal("want the injected failure")
	}
	if len(fake.Created()) != 1 || fake.Parent(fake.Created()[0].Number) != 0 {
		t.Fatalf("after the failure: created = %+v", fake.Created())
	}
	u, err := c.CreateSubIssue(context.Background(), repo, 1, "s1", "child", "x", none)
	if err != nil {
		t.Fatal(err)
	}
	created := fake.Created()
	if len(created) != 1 || fake.Parent(created[0].Number) != 1 || !strings.HasSuffix(u, fmt.Sprint("/", created[0].Number)) {
		t.Errorf("created = %+v, url = %q", created, u)
	}
}

func TestCreateSubIssueShowsInIssueList(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, Title: "p", Body: "b", URL: "https://github.com/o/r/issues/1"})
	c := client(t, fake)
	if _, err := c.CreateSubIssue(context.Background(), repo, 1, "s1", "child", "x", none); err != nil {
		t.Fatal(err)
	}
	issues, err := c.ListIssues(context.Background(), repo, "is:open")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 1 || len(issues[0].SubIssues) != 1 || issues[0].SubIssues[0].Title != "child" || issues[0].SubIssues[0].Closed {
		t.Errorf("issues = %+v", issues)
	}
}

func TestCreateSubIssueBrokenResponses(t *testing.T) {
	for name, body := range map[string]string{
		"no url":    `{"id":5,"number":2}`,
		"no id":     `{"number":2,"html_url":"u"}`,
		"no number": `{"id":5,"html_url":"u"}`,
	} {
		t.Run(name, func(t *testing.T) {
			fake := githubtest.New(t, "o/r")
			fake.SetIssues(githubtest.Issue{Number: 1})
			fake.SetRawREST("POST", "/repos/o/r/issues", body)
			if _, err := client(t, fake).CreateSubIssue(context.Background(), repo, 1, "k", "t", "b", none); err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestCreateSubIssueFindsMarkOnLaterPage(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	c := client(t, fake)
	// 130 unlinked issues by the same user push the marked one to page 2.
	for i := range 130 {
		if _, err := c.CreateSubIssue(context.Background(), repo, 1, fmt.Sprintf("k%d", i), "t", "b", none); err != nil {
			t.Fatal(err)
		}
	}
	fake.FailNext("POST", "/issues/1/sub_issues", 500)
	_, _ = c.CreateSubIssue(context.Background(), repo, 1, "late", "t", "b", none)
	if _, err := c.CreateSubIssue(context.Background(), repo, 1, "late", "t", "b", none); err != nil {
		t.Fatal(err)
	}
	if n := len(fake.Created()); n != 131 {
		t.Errorf("%d issues, want 131", n)
	}
}

func TestAddLabelsIgnoresCase(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	c := client(t, fake)
	for _, names := range [][]string{{"Plan"}, {"plan"}, {"PLAN", "Mudi"}} {
		if err := c.AddLabels(context.Background(), repo, 1, names); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := fake.Labels(1), []string{"Mudi", "Plan"}; !reflect.DeepEqual(got, want) {
		t.Errorf("labels = %q, want %q", got, want)
	}
}

func TestAddCommentIgnoresMarkFromOthers(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	fake.SetCommentsBy(1, "someone-else", "fake\n\n<!-- mudi:s1 -->")
	c := client(t, fake)
	for i, wantWrote := range []bool{true, false} {
		wrote, err := c.AddComment(context.Background(), repo, 1, "s1", "hello")
		if err != nil || wrote != wantWrote {
			t.Fatalf("call %d: wrote = %v, err = %v", i, wrote, err)
		}
	}
	if n := len(fake.Comments(1)); n != 2 {
		t.Errorf("%d comments, want 2 (theirs and one of ours)", n)
	}
}

func TestCreateSubIssueSkipsIssueLinkedElsewhere(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1}, githubtest.Issue{Number: 2})
	c := client(t, fake)
	ctx := context.Background()
	// Created, but not linked to parent 1 ...
	fake.FailNext("POST", "/issues/1/sub_issues", 500)
	if _, err := c.CreateSubIssue(ctx, repo, 1, "k", "t", "b", none); err == nil {
		t.Fatal("want the injected failure")
	}
	// ... and then linked to parent 2 by someone else.
	stray := fake.Created()[0].Number
	fake.SetParent(2, stray)
	// The REST list does not tell parents (the fake sends no parent_issue_url).
	var urls []string
	for range 2 {
		u, err := c.CreateSubIssue(ctx, repo, 1, "k", "t", "b", none)
		if err != nil {
			t.Fatal(err)
		}
		urls = append(urls, u)
	}
	created := fake.Created()
	if len(created) != 2 || urls[0] != urls[1] {
		t.Fatalf("created = %+v, urls = %q", created, urls)
	}
	if fake.Parent(stray) != 2 || fake.Parent(created[1].Number) != 1 {
		t.Errorf("parents: stray %d, new %d", fake.Parent(stray), fake.Parent(created[1].Number))
	}
}

func TestCreateSubIssueSendsLabelsAndAssigneesWithTheIssue(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	fake.SetAssignable(githubtest.Login, "octocat")
	c := client(t, fake)
	extra := config.IssueFields{Labels: []string{"mudi", "good first issue"}, Assignees: []string{config.Me, "octocat", githubtest.Login}}
	if _, err := c.CreateSubIssue(context.Background(), repo, 1, "k", "t", "b", extra); err != nil {
		t.Fatal(err)
	}
	created := fake.Created()
	if len(created) != 1 {
		t.Fatalf("created = %+v", created)
	}
	labels, assignees := fake.CreatedWith(created[0].Number)
	if want := []string{"mudi", "good first issue"}; !reflect.DeepEqual(labels, want) {
		t.Errorf("labels = %q, want %q", labels, want)
	}
	// @me is the token's user, listed once.
	if want := []string{githubtest.Login, "octocat"}; !reflect.DeepEqual(assignees, want) {
		t.Errorf("assignees = %q, want %q", assignees, want)
	}
}

func TestCreateSubIssueWithoutLabelsOrAssigneesSendsNone(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	if _, err := client(t, fake).CreateSubIssue(context.Background(), repo, 1, "k", "t", "b", none); err != nil {
		t.Fatal(err)
	}
	if labels, assignees := fake.CreatedWith(fake.Created()[0].Number); labels != nil || assignees != nil {
		t.Errorf("labels = %q, assignees = %q, want none sent", labels, assignees)
	}
}

func TestCreateSubIssueDoesNotPutLabelsOnAnUnlinkedIssueAgain(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	c := client(t, fake)
	ctx := context.Background()
	fake.FailNext("POST", "/issues/1/sub_issues", 500)
	if _, err := c.CreateSubIssue(ctx, repo, 1, "k", "t", "b", config.IssueFields{Labels: []string{"a"}}); err == nil {
		t.Fatal("want the injected failure")
	}
	// The repeat finds the unlinked issue and links it; the new settings are
	// not put on it, and it is not created again.
	fake.SetAssignable() // an assignee would now fail the request
	if _, err := c.CreateSubIssue(ctx, repo, 1, "k", "t", "b", config.IssueFields{Labels: []string{"b"}, Assignees: []string{config.Me}}); err != nil {
		t.Fatal(err)
	}
	created := fake.Created()
	if len(created) != 1 || fake.Parent(created[0].Number) != 1 {
		t.Fatalf("created = %+v", created)
	}
	if labels, assignees := fake.CreatedWith(created[0].Number); !reflect.DeepEqual(labels, []string{"a"}) || assignees != nil {
		t.Errorf("labels = %q, assignees = %q", labels, assignees)
	}
	if got := fake.Labels(created[0].Number); len(got) != 0 {
		t.Errorf("labels added later = %q", got)
	}
}

func TestCreateSubIssueWithAnAssigneeThatCannotBeAssigned(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	_, err := client(t, fake).CreateSubIssue(context.Background(), repo, 1, "k", "t", "b", config.IssueFields{Assignees: []string{"no-such-user"}})
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"422", "no-such-user", "sub_issue_assignees"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err %q lacks %q", err, want)
		}
	}
	if n := len(fake.Created()); n != 0 {
		t.Errorf("%d issues created, want none", n)
	}
	// A 422 when no assignee was asked for gets no hint about them.
	fake.FailNext("POST", "/repos/o/r/issues", 422)
	_, err = client(t, fake).CreateSubIssue(context.Background(), repo, 1, "k", "t", "b", none)
	if err == nil || strings.Contains(err.Error(), "sub_issue_assignees") {
		t.Errorf("err = %v, want one without the assignee hint", err)
	}
}

func TestFailNextCodeReachesTheCaller(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	fake.FailNext("POST", "/issues/1/labels", 422)
	err := client(t, fake).AddLabels(context.Background(), repo, 1, []string{"x"})
	if err == nil || !strings.Contains(err.Error(), "422") {
		t.Errorf("err = %v, want status 422", err)
	}
}
