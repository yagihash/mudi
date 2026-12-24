package github_test

import (
	"context"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/github/githubtest"
)

// GitHub takes a comment or an issue body of 65,536 characters and a title of
// 256, and answers 422 to a longer one, every time. The fake does the same,
// and what it says reaches the caller, who can show it.
func TestTextLongerThanGitHubTakesIsRefused(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1})
	c := client(t, fake)
	ctx := context.Background()
	// Characters of several bytes: the sizes are in characters. The mark of
	// key "k" and the blank line before it are 17 of them.
	text := func(n int) string { return strings.Repeat("あ", n) }
	room := githubtest.MaxBodyChars - len("\n\n<!-- mudi:k -->")

	refused := func(what string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("want an error for a %s", what)
		}
		for _, want := range []string{"422", what + " is too long"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err %q lacks %q", err, want)
			}
		}
	}
	_, err := c.AddComment(ctx, repo, 1, "k", text(room+1))
	refused("body", err)
	_, err = c.CreateSubIssue(ctx, repo, 1, "k", text(githubtest.MaxTitleChars+1), "b", none)
	refused("title", err)
	_, err = c.CreateSubIssue(ctx, repo, 1, "k", "t", text(room+1), none)
	refused("body", err)
	if nc, ni := len(fake.Comments(1)), len(fake.Created()); nc != 0 || ni != 0 {
		t.Fatalf("%d comment(s) and %d issue(s) written of refused texts", nc, ni)
	}

	// One character less is written.
	if _, err := c.AddComment(ctx, repo, 1, "k", text(room)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateSubIssue(ctx, repo, 1, "k", text(githubtest.MaxTitleChars), text(room), none); err != nil {
		t.Fatal(err)
	}
	if nc, ni := len(fake.Comments(1)), len(fake.Created()); nc != 1 || ni != 1 {
		t.Errorf("%d comment(s) and %d issue(s) written, want one of each", nc, ni)
	}
}
