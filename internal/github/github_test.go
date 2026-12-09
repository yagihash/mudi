package github_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/state"
)

var repo = config.Repo{Owner: "o", Name: "r"}

func client(t *testing.T, fake *githubtest.Server) *github.Client {
	t.Helper()
	c, err := github.NewClient(github.Options{Host: "github.test", AuthToken: "x", Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func pr(url string, st state.PRState) *state.PR { return &state.PR{URL: url, State: st} }

func TestListIssues(t *testing.T) {
	tests := []struct {
		name string
		in   []githubtest.Issue
		want []state.Issue
	}{
		{"empty", nil, []state.Issue{}},
		{
			"no sub-issues",
			[]githubtest.Issue{{Number: 1, Title: "t", Body: "b", URL: "u1"}},
			[]state.Issue{{Number: 1, Title: "t", Body: "b", URL: "u1"}},
		},
		{
			"partly closed, with closing PRs open, merged and closed",
			[]githubtest.Issue{{Number: 1, Title: "t", Body: "b", URL: "u1", SubIssues: []githubtest.SubIssue{
				{Number: 2, Title: "a", State: githubtest.IssueClosed, ClosedBy: []githubtest.PR{{URL: "p2", State: githubtest.PRMerged, Merged: true}}},
				{Number: 3, Title: "b", State: githubtest.IssueOpen, ClosedBy: []githubtest.PR{{URL: "p3", State: githubtest.PROpen}}},
				{Number: 4, Title: "c", State: githubtest.IssueOpen, ClosedBy: []githubtest.PR{{URL: "p4", State: githubtest.PRClosed}}},
				{Number: 5, Title: "d", State: githubtest.IssueOpen},
			}}},
			[]state.Issue{{Number: 1, Title: "t", Body: "b", URL: "u1", SubIssues: []state.SubIssue{
				{Number: 2, Title: "a", Closed: true, ClosedBy: pr("p2", state.PRMerged)},
				{Number: 3, Title: "b", ClosedBy: pr("p3", state.PROpen)},
				{Number: 4, Title: "c", ClosedBy: pr("p4", state.PRClosed)},
				{Number: 5, Title: "d"},
			}}},
		},
		{
			"merged wins over open and closed",
			[]githubtest.Issue{{Number: 1, Title: "t", URL: "u", SubIssues: []githubtest.SubIssue{
				{Number: 2, Title: "a", State: githubtest.IssueOpen, ClosedBy: []githubtest.PR{
					{URL: "closed", State: githubtest.PRClosed},
					{URL: "open", State: githubtest.PROpen},
					{URL: "merged", State: githubtest.PRMerged, Merged: true},
				}},
			}}},
			[]state.Issue{{Number: 1, Title: "t", URL: "u", SubIssues: []state.SubIssue{
				{Number: 2, Title: "a", ClosedBy: pr("merged", state.PRMerged)},
			}}},
		},
		{
			// go-gh already turns escapes and the like into inert text such as
			// "^[" and "^G"; what it leaves (newline, tab, CR, VT) is removed
			// here, except newline and tab in the body.
			"control characters are removed; newline and tab stay in the body",
			[]githubtest.Issue{{Number: 1, Title: "a\x1b[31mb\nc\rd\ve", Body: "x\x07y\nz\tw\r\v", URL: "u", SubIssues: []githubtest.SubIssue{
				{Number: 2, Title: "s\nt\x1b", State: githubtest.IssueOpen},
			}}},
			[]state.Issue{{Number: 1, Title: "a^[[31mbcde", Body: "x^Gy\nz\tw", URL: "u", SubIssues: []state.SubIssue{
				{Number: 2, Title: "st^["},
			}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := githubtest.New(t, "o/r")
			fake.SetIssues(tt.in...)
			got, err := client(t, fake).ListIssues(context.Background(), repo, "is:open")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
			for _, is := range got {
				if is.Session != nil {
					t.Errorf("issue #%d has a session", is.Number)
				}
			}
		})
	}
}

func TestListIssuesSendsRepoAndQuery(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, Title: "t", URL: "u"})
	c := client(t, fake)
	for range 2 { // reading twice gives the same answer
		got, err := c.ListIssues(context.Background(), repo, "is:open assignee:@me label:x")
		if err != nil || len(got) != 1 {
			t.Fatalf("got %v, %v", got, err)
		}
	}
	want := "repo:o/r is:open assignee:@me label:x"
	for _, s := range fake.Searches() {
		if s != want {
			t.Errorf("search = %q, want %q", s, want)
		}
	}
	if len(fake.Searches()) != 2 {
		t.Errorf("searches = %q", fake.Searches())
	}
}

func TestListIssuesSkipsPullRequests(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetRaw(githubtest.OpIssueList, `{"data":{"search":{"nodes":[null,{"__typename":"PullRequest"}]}}}`)
	got, err := client(t, fake).ListIssues(context.Background(), repo, "")
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestListIssuesBrokenResponse(t *testing.T) {
	const sub = `"subIssuesSummary":{"total":1,"completed":0},"subIssues":{"nodes":[%s]}`
	issue := func(fields, subs string) string {
		return `{"data":{"search":{"nodes":[{"__typename":"Issue",` + fields + `,` +
			strings.Replace(sub, "%s", subs, 1) + `}]}}}`
	}
	ok := `"number":7,"title":"t","body":"b","url":"u"`
	subOK := `"number":8,"title":"s","state":"OPEN","closedByPullRequestsReferences":{"nodes":[%s]}`
	withPR := func(p string) string { return strings.Replace(subOK, "%s", p, 1) }
	tests := []struct {
		name, body, want string
	}{
		{"unknown pr state", issue(ok, "{"+withPR(`{"url":"p","state":"DRAFT","merged":false}`)+"}"), `pull request p: unknown state "DRAFT"`},
		{"pr without state", issue(ok, "{"+withPR(`{"url":"p"}`)+"}"), "pull request p: no state"},
		{"unknown sub-issue state", issue(ok, `{"number":8,"title":"s","state":"X","closedByPullRequestsReferences":{"nodes":[]}}`), `sub-issue #8: unknown state "X"`},
		{"issue without title", issue(`"number":7,"body":"b","url":"u"`, ""), "issue #7: no title"},
		{"issue without url", issue(`"number":7,"title":"t","body":"b"`, ""), "issue #7: no url"},
		{"issue without number", issue(`"title":"t","body":"b","url":"u"`, ""), "an issue has no number"},
		{"sub-issue without number", issue(ok, `{"title":"s"}`), "a sub-issue has no number"},
		{"too many sub-issues", `{"data":{"search":{"nodes":[{"__typename":"Issue",` + ok + `,"subIssuesSummary":{"total":51,"completed":0},"subIssues":{"nodes":[]}}]}}}`, "issue #7: 51 sub-issues"},
		{"unknown node type", `{"data":{"search":{"nodes":[{"__typename":"Discussion"}]}}}`, `unexpected type "Discussion"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := githubtest.New(t, "o/r")
			fake.SetRaw(githubtest.OpIssueList, tt.body)
			_, err := client(t, fake).ListIssues(context.Background(), repo, "")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}
