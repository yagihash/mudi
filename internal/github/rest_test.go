package github_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/github/githubtest"
)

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
