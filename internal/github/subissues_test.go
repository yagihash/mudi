package github_test

import (
	"context"
	"testing"

	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
)

func TestSubIssueFlow(t *testing.T) {
	c, fake := newClient(t)
	ctx := context.Background()
	parent := fake.AddIssue("octo", "repo", githubtest.Issue{Title: "parent"})

	child, err := c.CreateIssue(ctx, "octo", "repo", "child", "body")
	if err != nil {
		t.Fatal(err)
	}
	if child.Number != 2 || child.ID == 0 || child.URL != "https://github.com/octo/repo/issues/2" || child.Title != "child" || child.Body != "body" {
		t.Errorf("CreateIssue = %+v", child)
	}
	if got, ok := fake.GetIssue("octo", "repo", child.Number); !ok || got.ID != child.ID {
		t.Errorf("fake state = %+v, %v", got, ok)
	}

	subs, err := c.ListSubIssues(ctx, "octo", "repo", parent.Number)
	if err != nil || len(subs) != 0 {
		t.Fatalf("ListSubIssues before = %v, %v", subs, err)
	}
	if err := c.AddSubIssue(ctx, "octo", "repo", parent.Number, github.IssueID(child.ID)); err != nil {
		t.Fatal(err)
	}
	subs, err = c.ListSubIssues(ctx, "octo", "repo", parent.Number)
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 || subs[0].ID != child.ID || subs[0].Number != child.Number || subs[0].Repo != (github.Repo{Owner: "octo", Name: "repo"}) {
		t.Errorf("ListSubIssues = %+v", subs)
	}
}

func TestCreateSubIssueOtherRepo(t *testing.T) {
	c, fake := newClient(t)
	ctx := context.Background()
	parent := fake.AddIssue("octo", "repo", githubtest.Issue{Title: "parent"})
	fake.AddIssue("octo", "work", githubtest.Issue{Title: "unrelated"})

	child, err := c.CreateSubIssue(ctx, github.Repo{Owner: "octo", Name: "repo"}, parent.Number, github.Repo{Owner: "octo", Name: "work"}, "child", "b")
	if err != nil {
		t.Fatal(err)
	}
	if child.Repo.Name != "work" || child.URL != "https://github.com/octo/work/issues/2" {
		t.Errorf("child = %+v", child)
	}
	subs, err := c.ListSubIssues(ctx, "octo", "repo", parent.Number)
	if err != nil {
		t.Fatal(err)
	}
	if len(subs) != 1 || subs[0].Repo.Name != "work" || subs[0].Number != 2 {
		t.Errorf("ListSubIssues = %+v", subs)
	}
	if got := fake.SubIssues("octo", "repo", parent.Number); len(got) != 1 || got[0].ID != child.ID {
		t.Errorf("fake.SubIssues = %+v", got)
	}
}

func TestAddSubIssueRejectsNumber(t *testing.T) {
	c, fake := newClient(t)
	ctx := context.Background()
	parent := fake.AddIssue("octo", "repo", githubtest.Issue{Title: "parent"})
	child := fake.AddIssue("octo", "repo", githubtest.Issue{Title: "child"})

	// Passing the number where the id is expected must fail (ids start at 1001).
	err := c.AddSubIssue(ctx, "octo", "repo", parent.Number, github.IssueID(child.Number))
	if !github.IsNotFound(err) {
		t.Fatalf("err = %v, want not found", err)
	}
	if got := fake.SubIssues("octo", "repo", parent.Number); len(got) != 0 {
		t.Errorf("sub-issues = %+v, want none", got)
	}
	if _, err := c.ListSubIssues(ctx, "octo", "repo", 99); !github.IsNotFound(err) {
		t.Errorf("list missing parent err = %v", err)
	}
	if err := c.AddSubIssue(ctx, "octo", "repo", 99, github.IssueID(child.ID)); !github.IsNotFound(err) {
		t.Errorf("add to missing parent err = %v", err)
	}
}
