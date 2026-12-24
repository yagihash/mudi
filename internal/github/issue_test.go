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

// Under a repository, Read serves what a draft is written from and nothing
// else: not what only its owner should see, and not what GitHub adds later.
func TestReadServesOnlyWhatADraftNeeds(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	c := client(t, fake)
	for _, p := range []string{
		"repos/o/r/actions/runs/1/logs", "repos/o/r/actions/runs/1/attempts/1/logs", "repos/o/r/actions/jobs/1/logs",
		"repos/o/r/actions/artifacts", "repos/o/r/actions/artifacts/1/zip", "repos/o/r/actions/runs/1/artifacts",
		"repos/o/r/actions/secrets", "repos/o/r/actions/secrets/public-key", "repos/o/r/actions/organization-secrets",
		"repos/o/r/actions/variables", "repos/o/r/actions/caches", "repos/o/r/actions/runners", "repos/o/r/actions/runners/downloads",
		"repos/o/r/actions/permissions", "repos/o/r/actions/oidc/customization/sub", "repos/o/r/actions",
		"repos/o/r/environments", "repos/o/r/environments/prod/secrets", "repos/o/r/environments/prod/variables",
		"repos/o/r/dependabot/secrets", "repos/o/r/dependabot/alerts", "repos/o/r/codespaces", "repos/o/r/codespaces/secrets",
		"repos/o/r/secret-scanning/alerts", "repos/o/r/secret-scanning/alerts/1/locations", "repos/o/r/code-scanning/alerts",
		"repos/o/r/code-scanning/analyses", "repos/o/r/security-advisories", "repos/o/r/private-vulnerability-reporting",
		"repos/o/r/vulnerability-alerts", "repos/o/r/keys", "repos/o/r/keys/1", "repos/o/r/hooks", "repos/o/r/hooks/1/config",
		"repos/o/r/hooks/1/deliveries", "repos/o/r/invitations", "repos/o/r/collaborators", "repos/o/r/collaborators/u/permission",
		"repos/o/r/teams", "repos/o/r/traffic/clones", "repos/o/r/traffic/popular/referrers", "repos/o/r/autolinks",
		"repos/o/r/rulesets", "repos/o/r/rules/branches/main", "repos/o/r/branches/main/protection",
		"repos/o/r/branches/main/protection/required_status_checks", "repos/o/r/branches/a/b/protection",
		"repos/o/r/tarball", "repos/o/r/tarball/main", "repos/o/r/zipball/main", "repos/o/r/pages", "repos/o/r/pages/builds",
		"repos/o/r/import", "repos/o/r/stats/contributors", "repos/o/r/interaction-limits", "repos/o/r/installation",
		"repos/o/r/deployments", "repos/o/r/notifications", "repos/o/r/events", "repos/o/r/something-new",
		"repos/o/r/tags/protection", "repos/o/r/languages/x", "repos/o/r/git", "repos/o/r/git/trees", "repos/o/r/git/other/x",
		"repos/o/r/Hooks", "repos/o/r/ISSUES/1", "repos/o/r/check-runs/1/rerequest", "repos/o/r/check-suites/1",
		"repos/o/r/actions/runs/x", "repos/o/r/actions/jobs",
		"repos//r/issues", "repos/o//issues", "repos/o/r//hooks",
		"repos/o/r/issues%2F..%2Fhooks", "repos/o/r%2Fhooks", "repos/o/r/contents%2Fa", "repos/o%2fr/x/issues",
		"search/users", "search/topics", "search/labels", "search", "search/code/x", "orgs//repos", "users/u/repos/x",
	} {
		if got, err := c.Read(context.Background(), p); err == nil {
			t.Errorf("Read(%q) = %q, want an error", p, got)
		} else if !strings.Contains(err.Error(), "repos/OWNER/NAME") || !strings.Contains(err.Error(), "issues") {
			t.Errorf("Read(%q): the error does not say what is served: %v", p, err)
		}
	}
	if a := fake.Authorizations(); len(a) != 0 {
		t.Fatalf("%d requests were sent", len(a))
	}
	// What is served gets as far as GitHub.
	served := []string{
		"repos/o/r", "/repos/o/r", "repos/o/r/", "repos/o/r/contents/", "repos/o/r/contents/README.md?ref=main", "repos/o/r/contents/a%20b/c.go",
		"repos/o/r/readme", "repos/o/r/readme/docs", "repos/o/r/git/trees/main?recursive=1", "repos/o/r/git/blobs/abc",
		"repos/o/r/git/refs/heads/main", "repos/o/r/git/ref/heads/main", "repos/o/r/git/matching-refs/heads/f",
		"repos/o/r/git/commits/abc", "repos/o/r/git/tags/abc", "repos/o/r/commits", "repos/o/r/commits/main",
		"repos/o/r/commits/abc/pulls", "repos/o/r/commits/abc/check-runs", "repos/o/r/commits/abc/status",
		"repos/o/r/compare/main...feature/x", "repos/o/r/branches", "repos/o/r/branches/main", "repos/o/r/branches/feature/x",
		"repos/o/r/branches/protection", "repos/o/r/tags", "repos/o/r/issues?state=open&per_page=100", "repos/o/r/issues/12",
		"repos/o/r/issues/12/comments", "repos/o/r/issues/12/timeline", "repos/o/r/issues/12/sub_issues", "repos/o/r/issues/comments/5",
		"repos/o/r/pulls", "repos/o/r/pulls/34", "repos/o/r/pulls/34/files", "repos/o/r/pulls/34/commits", "repos/o/r/pulls/34/reviews",
		"repos/o/r/pulls/comments/5", "repos/o/r/releases", "repos/o/r/releases/latest", "repos/o/r/releases/tags/v1.0.0",
		"repos/o/r/labels", "repos/o/r/labels/bug", "repos/o/r/milestones", "repos/o/r/milestones/1/labels",
		"repos/o/r/languages", "repos/o/r/topics", "repos/o/r/license", "repos/o/r/contributors",
		"repos/o/r/actions/workflows", "repos/o/r/actions/workflows/ci.yml", "repos/o/r/actions/workflows/ci.yml/runs",
		"repos/o/r/actions/runs?status=failure", "repos/o/r/actions/runs/1", "repos/o/r/actions/runs/1/jobs",
		"repos/o/r/actions/runs/1/attempts/2", "repos/o/r/actions/runs/1/attempts/2/jobs", "repos/o/r/actions/jobs/1",
		"repos/o/r/check-runs/1", "repos/o/r/check-runs/1/annotations",
		"search/repositories?q=x", "search/code?q=NewClient+repo:o/r", "search/issues?q=x", "search/commits?q=x",
		"user/repos", "orgs/o/repos", "users/u/repos?per_page=100",
	}
	for _, p := range served {
		path, _, _ := strings.Cut(strings.TrimPrefix(p, "/"), "?")
		fake.SetRawREST("GET", "/"+strings.ReplaceAll(path, "%20", " "), `{"ok":true}`)
		if got, err := c.Read(context.Background(), p); err != nil || got != "{\"ok\":true}\n" {
			t.Errorf("Read(%q) = %q, %v", p, got, err)
		}
	}
	if a := fake.Authorizations(); len(a) != len(served) {
		t.Errorf("%d requests were sent for %d paths that are served", len(a), len(served))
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
