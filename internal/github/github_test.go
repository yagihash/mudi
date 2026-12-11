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
	"github.com/yagihash/mudi/internal/textsafe"
)

var repo = config.Repo{Owner: "o", Name: "r"}

func client(t *testing.T, fake *githubtest.Server) *github.Client {
	t.Helper()
	c, err := github.NewClient(github.Options{Host: "github.com", AuthToken: "x", Transport: fake.Transport()})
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
			[]githubtest.Issue{{Number: 1, Title: "t", Body: "b", URL: "https://github.com/o/r/issues/1"}},
			[]state.Issue{{Number: 1, Title: "t", Body: "b", URL: "https://github.com/o/r/issues/1"}},
		},
		{
			"partly closed, with closing PRs open, merged and closed",
			[]githubtest.Issue{{Number: 1, Title: "t", Body: "b", URL: "https://github.com/o/r/issues/1", SubIssues: []githubtest.SubIssue{
				{Number: 2, Title: "a", State: githubtest.IssueClosed, ClosedBy: []githubtest.PR{{URL: "https://github.com/o/r/pull/2", State: githubtest.PRMerged, Merged: true}}},
				{Number: 3, Title: "b", State: githubtest.IssueOpen, ClosedBy: []githubtest.PR{{URL: "https://github.com/o/r/pull/3", State: githubtest.PROpen}}},
				{Number: 4, Title: "c", State: githubtest.IssueOpen, ClosedBy: []githubtest.PR{{URL: "https://github.com/o/r/pull/4", State: githubtest.PRClosed}}},
				{Number: 5, Title: "d", State: githubtest.IssueOpen},
			}}},
			[]state.Issue{{Number: 1, Title: "t", Body: "b", URL: "https://github.com/o/r/issues/1", SubIssues: []state.SubIssue{
				{Number: 2, Title: "a", Closed: true, ClosedBy: pr("https://github.com/o/r/pull/2", state.PRMerged)},
				{Number: 3, Title: "b", ClosedBy: pr("https://github.com/o/r/pull/3", state.PROpen)},
				{Number: 4, Title: "c", ClosedBy: pr("https://github.com/o/r/pull/4", state.PRClosed)},
				{Number: 5, Title: "d"},
			}}},
		},
		{
			"merged wins over open and closed",
			[]githubtest.Issue{{Number: 1, Title: "t", URL: "https://github.com/o/r/issues/1", SubIssues: []githubtest.SubIssue{
				{Number: 2, Title: "a", State: githubtest.IssueOpen, ClosedBy: []githubtest.PR{
					{URL: "https://github.com/o/r/pull/closed", State: githubtest.PRClosed},
					{URL: "https://github.com/o/r/pull/open", State: githubtest.PROpen},
					{URL: "https://github.com/o/r/pull/merged", State: githubtest.PRMerged, Merged: true},
				}},
			}}},
			[]state.Issue{{Number: 1, Title: "t", URL: "https://github.com/o/r/issues/1", SubIssues: []state.SubIssue{
				{Number: 2, Title: "a", ClosedBy: pr("https://github.com/o/r/pull/merged", state.PRMerged)},
			}}},
		},
		{
			// The title of a pull request is read, and cleaned like any title:
			// control characters and direction-changing ones are removed.
			"pull request title is read and cleaned",
			[]githubtest.Issue{{Number: 1, Title: "t", URL: "https://github.com/o/r/issues/1", SubIssues: []githubtest.SubIssue{
				{Number: 2, Title: "a", State: githubtest.IssueOpen, ClosedBy: []githubtest.PR{
					{URL: "https://github.com/o/r/pull/2", Title: "fix: a\nb‮c\vd", State: githubtest.PROpen},
				}},
				{Number: 3, Title: "b", State: githubtest.IssueOpen, ClosedBy: []githubtest.PR{
					{URL: "https://github.com/o/r/pull/3", Title: "feat: plain", State: githubtest.PRMerged, Merged: true},
				}},
			}}},
			[]state.Issue{{Number: 1, Title: "t", URL: "https://github.com/o/r/issues/1", SubIssues: []state.SubIssue{
				{Number: 2, Title: "a", ClosedBy: &state.PR{URL: "https://github.com/o/r/pull/2", Title: "fix: a bcd", State: state.PROpen}},
				{Number: 3, Title: "b", ClosedBy: &state.PR{URL: "https://github.com/o/r/pull/3", Title: "feat: plain", State: state.PRMerged}},
			}}},
		},
		{
			// go-gh already turns escapes and the like into inert text such as
			// "^[" and "^G"; what it leaves (newline, tab, CR, VT) is removed
			// here; newline and tab stay in the body and become a space in a title.
			"control characters are removed; newline and tab stay in the body",
			[]githubtest.Issue{{Number: 1, Title: "a\x1b[31mb\nc\rd\ve", Body: "x\x07y\nz\tw\r\v", URL: "https://github.com/o/r/issues/1", SubIssues: []githubtest.SubIssue{
				{Number: 2, Title: "s\nt\x1b", State: githubtest.IssueOpen},
			}}},
			[]state.Issue{{Number: 1, Title: "a^[[31mb cde", Body: "x^Gy\nz\tw", URL: "https://github.com/o/r/issues/1", SubIssues: []state.SubIssue{
				{Number: 2, Title: "s t^["},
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
	fake.SetIssues(githubtest.Issue{Number: 1, Title: "t", URL: "https://github.com/o/r/issues/1"})
	c := client(t, fake)
	for range 2 { // reading twice gives the same answer
		got, err := c.ListIssues(context.Background(), repo, "is:open assignee:@me label:x")
		if err != nil || len(got) != 1 {
			t.Fatalf("got %v, %v", got, err)
		}
	}
	want := "repo:o/r (is:open assignee:@me label:x)"
	for _, s := range fake.Searches() {
		if s != want {
			t.Errorf("search = %q, want %q", s, want)
		}
	}
	if len(fake.Searches()) != 2 {
		t.Errorf("searches = %q", fake.Searches())
	}
}

func TestListIssuesDefaultQueryExcludesSubIssues(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	c := client(t, fake)
	// The fake fails the test unless the search type is ISSUE_ADVANCED.
	if _, err := c.ListIssues(context.Background(), repo, config.DefaultQuery); err != nil {
		t.Fatal(err)
	}
	ss := fake.Searches()
	if len(ss) != 1 || !strings.Contains(ss[0], "no:parent-issue") {
		t.Errorf("searches = %q, want one with no:parent-issue", ss)
	}
}

func TestListIssuesGroupsOrQueryInsideRepo(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	c := client(t, fake)
	if _, err := c.ListIssues(context.Background(), repo, "label:a OR label:b"); err != nil {
		t.Fatal(err)
	}
	if ss := fake.Searches(); len(ss) != 1 || ss[0] != "repo:o/r (label:a OR label:b)" {
		t.Errorf("searches = %q", ss)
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

func TestListIssuesSearchRecordedForRawResponse(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetRaw(githubtest.OpIssueList, `{"data":{"search":{"nodes":[]}}}`)
	if _, err := client(t, fake).ListIssues(context.Background(), repo, "is:open"); err != nil {
		t.Fatal(err)
	}
	if ss := fake.Searches(); len(ss) != 1 || ss[0] != "repo:o/r (is:open)" {
		t.Errorf("searches = %q", ss)
	}
}

func TestListIssuesBrokenResponse(t *testing.T) {
	const sub = `"subIssuesSummary":{"total":1,"completed":0},"subIssues":{"nodes":[%s]}`
	issue := func(fields, subs string) string {
		return `{"data":{"search":{"nodes":[{"__typename":"Issue",` + fields + `,` +
			strings.Replace(sub, "%s", subs, 1) + `}]}}}`
	}
	ok := `"number":7,"title":"t","body":"b","url":"https://github.com/o/r/issues/7"`
	subOK := `"number":8,"title":"s","state":"OPEN","closedByPullRequestsReferences":{"totalCount":1,"nodes":[%s]}`
	withPR := func(p string) string { return strings.Replace(subOK, "%s", p, 1) }
	tests := []struct {
		name, body, want string
	}{
		{"unknown pr state", issue(ok, "{"+withPR(`{"url":"https://github.com/o/r/pull/9","state":"DRAFT","merged":false}`)+"}"), `pull request https://github.com/o/r/pull/9: unknown state "DRAFT"`},
		{"pr without state and a control character in the url", issue(ok, "{"+withPR(`{"url":"https://github.com/o/r/pull/9\u000b"}`)+"}"), "has control or direction-changing characters"},
		{"pr without state", issue(ok, "{"+withPR(`{"url":"https://github.com/o/r/pull/9"}`)+"}"), "pull request https://github.com/o/r/pull/9: no state"},
		{"unknown sub-issue state", issue(ok, `{"number":8,"title":"s","state":"X","closedByPullRequestsReferences":{"totalCount":0,"nodes":[]}}`), `sub-issue #8: unknown state "X"`},
		{"issue without title", issue(`"number":7,"body":"b","url":"https://github.com/o/r/issues/7"`, ""), "issue #7: no title"},
		{"issue without url", issue(`"number":7,"title":"t","body":"b"`, ""), "issue #7: no url"},
		{"issue without number", issue(`"title":"t","body":"b","url":"https://github.com/o/r/issues/7"`, ""), "an issue has no number"},
		{"sub-issue without number", issue(ok, `{"title":"s"}`), "a sub-issue has no number"},
		{"too many sub-issues", `{"data":{"search":{"nodes":[{"__typename":"Issue",` + ok + `,"subIssuesSummary":{"total":51,"completed":0},"subIssues":{"nodes":[]}}]}}}`, "issue #7: 51 sub-issues"},
		{"issue url not on github.com", issue(`"number":7,"title":"t","body":"b","url":"https://evil.example/x"`, ""), "is not under https://github.com/"},
		{"issue url with a control character", issue(`"number":7,"title":"t","body":"b","url":"https://github.com/o/r/issues/7\u000b"`, ""), "has control or direction-changing characters"},
		{"pr url not on github.com", issue(ok, "{"+withPR(`{"url":"javascript:1","state":"OPEN","merged":false}`)+"}"), "is not under https://github.com/"},
		{"hidden sub-issue", issue(ok, "null"), "read 0 of 1 sub-issues"},
		{"more sub-issues than read", `{"data":{"search":{"nodes":[{"__typename":"Issue",` + ok + `,"subIssuesSummary":{"total":2,"completed":0},"subIssues":{"nodes":[{` + strings.Replace(withPR(""), `"totalCount":1`, `"totalCount":0`, 1) + `}]}}]}}}`, "read 1 of 2 sub-issues"},
		{"more closing PRs than read", issue(ok, "{"+strings.Replace(withPR(`{"url":"https://github.com/o/r/pull/9","state":"OPEN","merged":false}`), `"totalCount":1`, `"totalCount":11`, 1)+"}"), "11 closing pull requests, more than the 10"},
		{"hidden closing PR", issue(ok, "{"+withPR("null")+"}"), "read 0 of 1 closing pull requests"},
		{"unknown node type", `{"data":{"search":{"nodes":[{"__typename":"Discussion"}]}}}`, `unexpected type "Discussion"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := githubtest.New(t, "o/r")
			fake.SetRaw(githubtest.OpIssueList, tt.body)
			_, err := client(t, fake).ListIssues(context.Background(), repo, "")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %q, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestErrorTextHasNoDirectionCharacters(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetRaw(githubtest.OpIssueList, `{"data":{"search":{"nodes":[{"__typename":"Issue","number":7,"title":"t","body":"b","url":"https://evil.example/\u202ex\u001b[31m"}]}}}`)
	_, err := client(t, fake).ListIssues(context.Background(), repo, "")
	if err == nil {
		t.Fatal("no error")
	}
	for _, r := range err.Error() {
		if textsafe.IsUnsafe(r) {
			t.Errorf("error %q has %U", err, r)
		}
	}
}
