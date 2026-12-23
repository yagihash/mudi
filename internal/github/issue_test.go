package github_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
)

func createIssue(c *github.Client, id, title, body string, extra config.IssueFields) (int, error) {
	return c.CreateIssue(context.Background(), repo, id, time.Now(), title, body, extra)
}

func TestCreateIssueSendsItsTextLabelsAndAssignees(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 4})
	n, err := createIssue(client(t, fake), "ID1", "a title", "the body\n", config.IssueFields{Labels: []string{"todo"}, Assignees: []string{config.Me}})
	if err != nil || n != 5 {
		t.Fatalf("CreateIssue = %d, %v; want 5", n, err)
	}
	got := fake.Created()[0]
	if got.Title != "a title" || !strings.HasPrefix(got.Body, "the body\n\n<!-- mudi:draft:ID1:") {
		t.Errorf("created %+v", got)
	}
	if l, a := fake.CreatedWith(5); !reflect.DeepEqual(l, []string{"todo"}) || !reflect.DeepEqual(a, []string{githubtest.Login}) {
		t.Errorf("labels = %q, assignees = %q", l, a)
	}
	if fake.Parent(5) != 0 {
		t.Error("the issue was linked to a parent")
	}
}

func TestCreateIssueAfterALostAnswerFindsTheIssue(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	c := client(t, fake)
	fake.LoseNext("POST", "/repos/o/r/issues", 502)
	if _, err := createIssue(c, "ID1", "t", "b", none); err == nil {
		t.Fatal("the lost answer was not reported")
	}
	for range 2 {
		if n, err := createIssue(c, "ID1", "t", "b", none); err != nil || n != 1 {
			t.Fatalf("repeat = %d, %v; want 1", n, err)
		}
	}
	// The same draft with another text is not made into a second issue, nor
	// reported as if the new text was on GitHub.
	_, err := createIssue(c, "ID1", "t", "b2", none)
	var earlier *github.CreatedEarlierError
	if !errors.As(err, &earlier) || earlier.Number != 1 {
		t.Errorf("err = %v, want CreatedEarlierError for #1", err)
	}
	if got := len(fake.Created()); got != 1 {
		t.Errorf("%d issues created, want 1", got)
	}
	// Another draft with the same text is an issue of its own.
	if n, err := createIssue(c, "ID2", "t", "b", none); err != nil || n != 2 {
		t.Errorf("other draft = %d, %v; want 2", n, err)
	}
}

func TestCreateIssueErrorNamesItsOwnConfigKey(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	_, err := createIssue(client(t, fake), "ID1", "t", "b", config.IssueFields{Assignees: []string{"nobody"}})
	if err == nil || !strings.Contains(err.Error(), "change issue_assignees in") {
		t.Errorf("err = %v, want one that names issue_assignees", err)
	}
}

func TestReadRefusesPathsOutsideItsList(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	c := client(t, fake)
	for _, p := range []string{
		"", "user", "graphql", "gists", "repos", "repos/o", "https://example.com/repos/o/r", "//example.com/repos/o/r",
		"repos/o/r/../../../user", "repos/o/r/%2e%2e/%2e%2e/%2e%2e/user", "repos/o/r/./x", "user/repos/x", "user/keys", "orgs/o/members", "repos/o/r#x", `repos/o/r\..\x`,
	} {
		if got, err := c.Read(context.Background(), p); err == nil {
			t.Errorf("Read(%q) = %q, want an error", p, got)
		}
	}
	if a := fake.Authorizations(); len(a) != 0 {
		t.Errorf("%d requests were sent", len(a))
	}
}

func TestReadReturnsSlimJSON(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetRawREST("GET", "/repos/o/r/issues/1", `{"number":1,"url":"https://api","html_url":"https://h","body":"a <b> & c","node_id":"x","milestone":null,"user":{"login":"u","avatar_url":"a"},"id":12345678901234567}`)
	got, err := client(t, fake).Read(context.Background(), "/repos/o/r/issues/1?x=1")
	want := `{"body":"a <b> & c","html_url":"https://h","id":12345678901234567,"number":1,"user":{"login":"u"}}` + "\n"
	if err != nil || got != want {
		t.Errorf("Read = %q, %v; want %q", got, err, want)
	}
	fake.FailNext("GET", "/repos/o/r/issues/1", 404)
	if _, err := client(t, fake).Read(context.Background(), "repos/o/r/issues/1"); err == nil {
		t.Error("a 404 is not an error")
	}
}
