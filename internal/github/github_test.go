package github_test

import (
	"context"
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
