package github_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
)

func newClient(t *testing.T) (*github.Client, *githubtest.Fake) {
	t.Helper()
	fake := githubtest.New(t)
	return github.New(fake.Client(), "test-token"), fake
}

func TestGetIssue(t *testing.T) {
	c, fake := newClient(t)
	added := fake.AddIssue("octo", "repo", githubtest.Issue{
		Title:  "Broken thing",
		Body:   "It is broken.",
		Labels: []string{"bug", "needs_human"},
	})

	got, err := c.GetIssue(context.Background(), "octo", "repo", added.Number)
	if err != nil {
		t.Fatal(err)
	}
	want := github.Issue{
		ID:     added.ID,
		Number: added.Number,
		Title:  "Broken thing",
		Body:   "It is broken.",
		State:  "open",
		Labels: []string{"bug", "needs_human"},
		URL:    "https://github.com/octo/repo/issues/1",
		Repo:   github.Repo{Owner: "octo", Name: "repo"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("GetIssue = %+v, want %+v", got, want)
	}
}

func TestGetIssueNotFound(t *testing.T) {
	c, fake := newClient(t)
	fake.AddIssue("octo", "repo", githubtest.Issue{Title: "x"})

	for _, tc := range []struct {
		owner, repo string
		number      int
	}{
		{"octo", "repo", 99},
		{"octo", "other", 1},
		{"nobody", "repo", 1},
	} {
		_, err := c.GetIssue(context.Background(), tc.owner, tc.repo, tc.number)
		if err == nil {
			t.Fatalf("GetIssue(%v) succeeded, want error", tc)
		}
		if !github.IsNotFound(err) {
			t.Errorf("GetIssue(%v) error = %v, want not found", tc, err)
		}
		if msg := err.Error(); !strings.Contains(msg, "404") || !strings.Contains(msg, "Not Found") {
			t.Errorf("error %q lacks status and message", msg)
		}
	}
}

func TestRequestHeaders(t *testing.T) {
	c, fake := newClient(t)
	fake.AddIssue("octo", "repo", githubtest.Issue{Title: "x"})
	if _, err := c.GetIssue(context.Background(), "octo", "repo", 1); err != nil {
		t.Fatal(err)
	}
	reqs := fake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	h := reqs[0]
	if got, want := h.Get("Authorization"), "Bearer test-token"; got != want {
		t.Errorf("Authorization = %q, want %q", got, want)
	}
	if got, want := h.Get("Accept"), "application/vnd.github+json"; got != want {
		t.Errorf("Accept = %q, want %q", got, want)
	}
	if h.Get("X-GitHub-Api-Version") == "" {
		t.Error("X-GitHub-Api-Version not set")
	}
}

func titles(issues []github.Issue) []string {
	var out []string
	for _, is := range issues {
		out = append(out, is.Title)
	}
	return out
}

func TestSearchIssues(t *testing.T) {
	c, fake := newClient(t)
	fake.AddIssue("octo", "a", githubtest.Issue{Title: "plain"})
	fake.AddIssue("octo", "a", githubtest.Issue{Title: "needs human", Labels: []string{"needs_human"}})
	fake.AddIssue("octo", "a", githubtest.Issue{Title: "closed", State: "closed"})
	fake.AddIssue("octo", "a", githubtest.Issue{Title: "a pull request", PullRequest: true})
	fake.AddIssue("octo", "b", githubtest.Issue{Title: "other repo", Labels: []string{"bug"}})
	fake.AddIssue("someone", "c", githubtest.Issue{Title: "other owner"})

	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"open issues of a user", "is:open user:octo", []string{"plain", "needs human", "other repo"}},
		{"exclude label", "is:open user:octo -label:needs_human", []string{"plain", "other repo"}},
		{"include label", "is:open org:octo label:needs_human", []string{"needs human"}},
		{"one repo", "is:open repo:octo/b", []string{"other repo"}},
		{"closed", "is:closed repo:octo/a", []string{"closed"}},
		{"quoted label", `repo:octo/a label:"needs_human"`, []string{"needs human"}},
		{"no match", "repo:octo/a label:nothing", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := c.SearchIssues(context.Background(), tc.query)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(titles(got), tc.want) {
				t.Errorf("SearchIssues(%q) = %v, want %v", tc.query, titles(got), tc.want)
			}
		})
	}
}

func TestSearchIssuesFields(t *testing.T) {
	c, fake := newClient(t)
	added := fake.AddIssue("octo", "a", githubtest.Issue{Title: "t", Body: "b", Labels: []string{"x"}})
	got, err := c.SearchIssues(context.Background(), "repo:octo/a")
	if err != nil {
		t.Fatal(err)
	}
	want := []github.Issue{{
		ID: added.ID, Number: 1, Title: "t", Body: "b", State: "open", Labels: []string{"x"},
		URL: "https://github.com/octo/a/issues/1", Repo: github.Repo{Owner: "octo", Name: "a"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestSearchIssuesPaging(t *testing.T) {
	c, fake := newClient(t)
	const n = 250
	for i := 1; i <= n; i++ {
		fake.AddIssue("octo", "a", githubtest.Issue{Title: fmt.Sprintf("issue %d", i)})
	}
	got, err := c.SearchIssues(context.Background(), "repo:octo/a")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != n {
		t.Fatalf("got %d issues, want %d", len(got), n)
	}
	for i, is := range got {
		if is.Number != i+1 {
			t.Fatalf("issue %d has number %d", i, is.Number)
		}
	}
	if reqs := fake.Requests(); len(reqs) != 3 {
		t.Errorf("got %d requests, want 3 pages", len(reqs))
	}
}

func TestAddAndRemoveLabels(t *testing.T) {
	c, fake := newClient(t)
	ctx := context.Background()
	is := fake.AddIssue("octo", "repo", githubtest.Issue{Title: "x", Labels: []string{"bug"}})

	if err := c.AddLabels(ctx, "octo", "repo", is.Number, []string{"needs_human", "unclear_description", "bug"}); err != nil {
		t.Fatal(err)
	}
	got, _ := fake.GetIssue("octo", "repo", is.Number)
	if want := []string{"bug", "needs_human", "unclear_description"}; !reflect.DeepEqual(got.Labels, want) {
		t.Errorf("labels after add = %v, want %v", got.Labels, want)
	}

	if err := c.RemoveLabel(ctx, "octo", "repo", is.Number, "needs_human"); err != nil {
		t.Fatal(err)
	}
	got, _ = fake.GetIssue("octo", "repo", is.Number)
	if want := []string{"bug", "unclear_description"}; !reflect.DeepEqual(got.Labels, want) {
		t.Errorf("labels after remove = %v, want %v", got.Labels, want)
	}

	// Removing a label that is not on the issue is not an error.
	if err := c.RemoveLabel(ctx, "octo", "repo", is.Number, "needs_human"); err != nil {
		t.Errorf("RemoveLabel of absent label: %v", err)
	}

	if err := c.AddLabels(ctx, "octo", "repo", 99, []string{"x"}); !github.IsNotFound(err) {
		t.Errorf("AddLabels on missing issue: err = %v, want not found", err)
	}
}

func TestLabelNamesNeedingEscaping(t *testing.T) {
	c, fake := newClient(t)
	ctx := context.Background()
	is := fake.AddIssue("octo", "repo", githubtest.Issue{Title: "x"})
	name := "needs human: a/b ?#"

	if err := c.AddLabels(ctx, "octo", "repo", is.Number, []string{name, "keep"}); err != nil {
		t.Fatal(err)
	}
	got, _ := fake.GetIssue("octo", "repo", is.Number)
	if want := []string{name, "keep"}; !reflect.DeepEqual(got.Labels, want) {
		t.Fatalf("labels after add = %q, want %q", got.Labels, want)
	}
	if err := c.RemoveLabel(ctx, "octo", "repo", is.Number, name); err != nil {
		t.Fatal(err)
	}
	got, _ = fake.GetIssue("octo", "repo", is.Number)
	if want := []string{"keep"}; !reflect.DeepEqual(got.Labels, want) {
		t.Errorf("labels after remove = %q, want %q", got.Labels, want)
	}
}

func TestComments(t *testing.T) {
	c, fake := newClient(t)
	ctx := context.Background()
	is := fake.AddIssue("octo", "repo", githubtest.Issue{Title: "x"})

	for _, body := range []string{"first", "second\nline"} {
		if err := c.CreateComment(ctx, "octo", "repo", is.Number, body); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := fake.GetIssue("octo", "repo", is.Number)
	if len(got.Comments) != 2 || got.Comments[0].Body != "first" || got.Comments[1].Body != "second\nline" {
		t.Errorf("fake comments = %+v", got.Comments)
	}

	listed, err := c.ListComments(ctx, "octo", "repo", is.Number)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 2 || listed[0].Body != "first" || listed[1].Body != "second\nline" || listed[0].ID == listed[1].ID {
		t.Errorf("ListComments = %+v", listed)
	}

	if err := c.CreateComment(ctx, "octo", "repo", 99, "x"); !github.IsNotFound(err) {
		t.Errorf("CreateComment on missing issue: err = %v, want not found", err)
	}
}

func TestSearchReportsTruncation(t *testing.T) {
	c, fake := newClient(t)
	for i := 1; i <= 1001; i++ {
		fake.AddIssue("octo", "a", githubtest.Issue{Title: fmt.Sprintf("issue %d", i)})
	}
	res, err := c.Search(context.Background(), "repo:octo/a")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Issues) != 1000 || res.Total != 1001 || !res.Truncated {
		t.Errorf("got %d issues, total %d, truncated %v; want 1000, 1001, true", len(res.Issues), res.Total, res.Truncated)
	}

	res, err = c.Search(context.Background(), "repo:octo/none")
	if err != nil {
		t.Fatal(err)
	}
	if res.Truncated || res.Incomplete {
		t.Errorf("empty search: %+v", res)
	}
}
