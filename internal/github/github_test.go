package github_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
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

func TestListIssuesReadsSubIssuesOnlyWhereThereAreSome(t *testing.T) {
	is := func(n int, subs ...githubtest.SubIssue) githubtest.Issue {
		return githubtest.Issue{Number: n, Title: "t", URL: "https://github.com/o/r/issues/1", SubIssues: subs}
	}
	sub := func(n int) githubtest.SubIssue {
		return githubtest.SubIssue{Number: n, Title: "s", State: githubtest.IssueOpen}
	}
	tests := []struct {
		name  string
		in    []githubtest.Issue
		reads [][]int
		want  map[int][]int // issue -> its sub-issues
		order []int
	}{
		{"no issues", nil, [][]int{}, map[int][]int{}, nil},
		{"none has sub-issues", []githubtest.Issue{is(1), is(2)}, [][]int{}, map[int][]int{}, []int{1, 2}},
		{"some have", []githubtest.Issue{is(5), is(4, sub(40), sub(41)), is(3), is(2, sub(20)), is(1)},
			[][]int{{4, 2}}, map[int][]int{4: {40, 41}, 2: {20}}, []int{5, 4, 3, 2, 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := githubtest.New(t, "o/r")
			fake.SetIssues(tt.in...)
			got, err := client(t, fake).ListIssues(context.Background(), repo, "is:open")
			if err != nil {
				t.Fatal(err)
			}
			if r := fake.SubIssueReads(); len(r) != len(tt.reads) || len(r) > 0 && !reflect.DeepEqual(r, tt.reads) {
				t.Errorf("sub-issue reads = %v, want %v", r, tt.reads)
			}
			var order []int
			subs := map[int][]int{}
			for _, g := range got {
				order = append(order, g.Number)
				for _, s := range g.SubIssues {
					subs[g.Number] = append(subs[g.Number], s.Number)
				}
			}
			if !reflect.DeepEqual(order, tt.order) || !reflect.DeepEqual(subs, tt.want) {
				t.Errorf("got %v with sub-issues %v, want %v with %v", order, subs, tt.order, tt.want)
			}
		})
	}
}

// The state changes between the two queries: the sub-issues are the ones of
// the second, checked against the total of the second.
func TestListIssuesSubIssuesChangeBetweenQueries(t *testing.T) {
	with := func(subs ...int) githubtest.Issue {
		is := githubtest.Issue{Number: 1, Title: "t", URL: "https://github.com/o/r/issues/1"}
		for _, n := range subs {
			is.SubIssues = append(is.SubIssues, githubtest.SubIssue{Number: n, Title: "s", State: githubtest.IssueOpen})
		}
		return is
	}
	tests := []struct {
		name          string
		before, after []githubtest.Issue
		want          int
		err           string
	}{
		{"one is added", []githubtest.Issue{with(2)}, []githubtest.Issue{with(2, 3)}, 2, ""},
		{"one is removed", []githubtest.Issue{with(2, 3)}, []githubtest.Issue{with(2)}, 1, ""},
		{"the last is removed", []githubtest.Issue{with(2)}, []githubtest.Issue{with()}, 0, ""},
		{"the issue is gone", []githubtest.Issue{with(2)}, nil, 0, "Could not resolve to a node"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := githubtest.New(t, "o/r")
			fake.SetIssues(tt.before...)
			fake.AfterIssueList(func() { fake.SetIssues(tt.after...) })
			got, err := client(t, fake).ListIssues(context.Background(), repo, "is:open")
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) || got != nil {
					t.Errorf("got %v, %v, want an error with %q", got, err, tt.err)
				}
				return
			}
			if err != nil || len(got) != 1 || len(got[0].SubIssues) != tt.want {
				t.Errorf("got %+v, %v, want %d sub-issues", got, err, tt.want)
			}
		})
	}
}

func TestListIssuesFailsWhenSubIssuesCanNotBeRead(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, Title: "t", URL: "https://github.com/o/r/issues/1",
		SubIssues: []githubtest.SubIssue{{Number: 2, Title: "s", State: githubtest.IssueOpen}}})
	fake.AfterIssueList(func() { fake.FailNext("POST", "/graphql", 502) })
	got, err := client(t, fake).ListIssues(context.Background(), repo, "is:open")
	if err == nil || !strings.Contains(err.Error(), "list sub-issues of o/r") || got != nil {
		t.Errorf("got %v, %v, want an error", got, err)
	}
}

func TestListIssuesBrokenResponse(t *testing.T) {
	list := func(fields, counts string) string {
		return `{"data":{"search":{"nodes":[{"__typename":"Issue",` + fields + `,` + counts + `}]}}}`
	}
	const (
		ok    = `"id":"I_7","number":7,"title":"t","body":"b","url":"https://github.com/o/r/issues/7"`
		some  = `"subIssuesSummary":{"total":1},"subIssues":{"totalCount":1}`
		noPRs = `{"number":8,"title":"s","state":"OPEN","closedByPullRequestsReferences":{"totalCount":0,"nodes":[]}}`
	)
	issue := func(fields string) string { return list(fields, some) }
	// subs is the answer to the second query.
	subs := func(total int, nodes string) string {
		return fmt.Sprintf(`{"data":{"nodes":[{"id":"I_7","subIssuesSummary":{"total":%d},"subIssues":{"nodes":[%s]}}]}}`, total, nodes)
	}
	withPR := func(count int, p string) string {
		return subs(1, fmt.Sprintf(`{"number":8,"title":"s","state":"OPEN","closedByPullRequestsReferences":{"totalCount":%d,"nodes":[%s]}}`, count, p))
	}
	tests := []struct {
		name, list, subs, want string
	}{
		{"unknown pr state", issue(ok), withPR(1, `{"url":"https://github.com/o/r/pull/9","state":"DRAFT","merged":false}`), `pull request https://github.com/o/r/pull/9: unknown state "DRAFT"`},
		{"pr without state and a control character in the url", issue(ok), withPR(1, `{"url":"https://github.com/o/r/pull/9\u000b"}`), "has control or direction-changing characters"},
		{"pr without state", issue(ok), withPR(1, `{"url":"https://github.com/o/r/pull/9"}`), "pull request https://github.com/o/r/pull/9: no state"},
		{"unknown sub-issue state", issue(ok), subs(1, `{"number":8,"title":"s","state":"X","closedByPullRequestsReferences":{"totalCount":0,"nodes":[]}}`), `issue #7: sub-issue #8: unknown state "X"`},
		{"issue without title", issue(`"id":"I_7","number":7,"body":"b","url":"https://github.com/o/r/issues/7"`), "", "issue #7: no title"},
		{"issue without url", issue(`"id":"I_7","number":7,"title":"t","body":"b"`), "", "issue #7: no url"},
		{"issue without number", issue(`"id":"I_7","title":"t","body":"b","url":"https://github.com/o/r/issues/7"`), "", "an issue has no number"},
		{"issue without id", issue(`"number":7,"title":"t","body":"b","url":"https://github.com/o/r/issues/7"`), "", "issue #7: no id"},
		{"issue without a summary", list(ok, `"subIssues":{"totalCount":0}`), "", "issue #7: no number of sub-issues"},
		{"issue without a total", list(ok, `"subIssuesSummary":{},"subIssues":{"totalCount":0}`), "", "issue #7: no number of sub-issues"},
		{"issue without a count", list(ok, `"subIssuesSummary":{"total":0},"subIssues":{}`), "", "issue #7: no number of sub-issues"},
		{"sub-issue without number", issue(ok), subs(1, `{"title":"s"}`), "a sub-issue has no number"},
		{"too many sub-issues", issue(ok), subs(51, ""), "issue #7: 51 sub-issues"},
		{"issue url not on github.com", issue(`"id":"I_7","number":7,"title":"t","body":"b","url":"https://evil.example/x"`), "", "is not under https://github.com/"},
		{"issue url with a control character", issue(`"id":"I_7","number":7,"title":"t","body":"b","url":"https://github.com/o/r/issues/7\u000b"`), "", "has control or direction-changing characters"},
		{"pr url not on github.com", issue(ok), withPR(1, `{"url":"javascript:1","state":"OPEN","merged":false}`), "is not under https://github.com/"},
		{"hidden sub-issue", issue(ok), subs(1, "null"), "read 0 of 1 sub-issues"},
		{"more sub-issues than read", issue(ok), subs(2, noPRs), "read 1 of 2 sub-issues"},
		{"summary of 0 but a sub-issue is there", list(ok, `"subIssuesSummary":{"total":0},"subIssues":{"totalCount":1}`), subs(0, noPRs), "read 1 of 0 sub-issues"},
		{"summary of 1 but no sub-issue is there", list(ok, `"subIssuesSummary":{"total":1},"subIssues":{"totalCount":0}`), subs(1, ""), "read 0 of 1 sub-issues"},
		{"more closing PRs than read", issue(ok), withPR(11, `{"url":"https://github.com/o/r/pull/9","state":"OPEN","merged":false}`), "11 closing pull requests, more than the 10"},
		{"hidden closing PR", issue(ok), withPR(1, "null"), "read 0 of 1 closing pull requests"},
		{"unknown node type", `{"data":{"search":{"nodes":[{"__typename":"Discussion"}]}}}`, "", `unexpected type "Discussion"`},
		{"null in the second answer", issue(ok), `{"data":{"nodes":[null]}}`, "issue #7: not in the response"},
		{"not an issue in the second answer", issue(ok), `{"data":{"nodes":[{}]}}`, "issue #7: not in the response"},
		{"another issue in the second answer", issue(ok), `{"data":{"nodes":[{"id":"I_9","subIssuesSummary":{"total":0},"subIssues":{"nodes":[]}}]}}`, "issue #7: not in the response"},
		{"too few in the second answer", issue(ok), `{"data":{"nodes":[]}}`, "asked for 1 issues, got 0"},
		{"no nodes in the second answer", issue(ok), `{"data":{}}`, "asked for 1 issues, got 0"},
		{"no sub-issues in the second answer", issue(ok), `{"data":{"nodes":[{"id":"I_7","subIssuesSummary":{"total":0}}]}}`, "issue #7: no sub-issues"},
		{"no total in the second answer", issue(ok), `{"data":{"nodes":[{"id":"I_7","subIssuesSummary":{},"subIssues":{"nodes":[]}}]}}`, "issue #7: no sub-issues"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := githubtest.New(t, "o/r")
			fake.SetRaw(githubtest.OpIssueList, tt.list)
			if tt.subs != "" {
				fake.SetRaw(githubtest.OpSubIssues, tt.subs)
			}
			got, err := client(t, fake).ListIssues(context.Background(), repo, "")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %q, want it to contain %q", err, tt.want)
			}
			// The one issue of the answer is never returned. When the answer
			// to the second query does not fit the question as a whole there
			// is no list; otherwise the issue is left out of a list.
			var leftOut *github.LeftOutError
			whole := strings.HasPrefix(tt.want, "asked for")
			if len(got) != 0 || (got == nil) != whole || errors.As(err, &leftOut) == whole {
				t.Errorf("got %v, %T; a failed read = %v", got, err, whole)
			}
			if n := len(fake.SubIssueReads()); (n > 0) != (tt.subs != "") {
				t.Errorf("%d reads of sub-issues", n)
			}
		})
	}
}

// One issue that can not be read whole does not take the others with it: they
// are returned, in their order, with an error that names the one left out.
func TestListIssuesLeavesOutWhatItCanNotReadAndKeepsTheRest(t *testing.T) {
	many := githubtest.Issue{Number: 2, Title: "many", URL: "https://github.com/o/r/issues/2"}
	for n := 100; n <= 150; n++ { // one more than mudi reads
		many.SubIssues = append(many.SubIssues, githubtest.SubIssue{Number: n, Title: "s", State: githubtest.IssueOpen})
	}
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(
		githubtest.Issue{Number: 1, Title: "one", URL: "https://github.com/o/r/issues/1",
			SubIssues: []githubtest.SubIssue{{Number: 9, Title: "s", State: githubtest.IssueOpen}}},
		many,
		githubtest.Issue{Number: 3, Title: "three", URL: "https://github.com/o/r/issues/3"},
	)
	got, err := client(t, fake).ListIssues(context.Background(), repo, "is:open")
	var leftOut *github.LeftOutError
	if !errors.As(err, &leftOut) || len(leftOut.Unwrap()) != 1 {
		t.Fatalf("err = %v, want one issue left out", err)
	}
	if want := "left out of the list: issue #2: 51 sub-issues, more than the 50 mudi reads"; err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
	if len(got) != 2 || got[0].Number != 1 || len(got[0].SubIssues) != 1 || got[1].Number != 3 {
		t.Errorf("got %+v, want issues 1 (with its sub-issue) and 3", got)
	}
}

// One read can both leave an issue out and be cut: the two errors come
// together, each found with errors.As, with the issues that were read.
func TestListIssuesCutAndLeftOutAtOnce(t *testing.T) {
	issues := many(101)
	for n := 200; n <= 250; n++ { // one more than mudi reads
		issues[4].SubIssues = append(issues[4].SubIssues, githubtest.SubIssue{Number: n, Title: "s", State: githubtest.IssueOpen})
	}
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(issues...)
	got, err := client(t, fake).ListIssues(context.Background(), repo, "is:open")
	var leftOut *github.LeftOutError
	var more *github.MoreMatchesError
	if !errors.As(err, &leftOut) || !errors.As(err, &more) {
		t.Fatalf("err = %v, want a LeftOutError and a MoreMatchesError", err)
	}
	if len(got) != 99 {
		t.Errorf("got %d issues, want the first 100 without the one left out", len(got))
	}
}

// GitHub charges the read of the sub-issues for how many it asks for of each
// issue, not for what comes back. So it asks for as many as the search just
// counted for the issue that has the most, not for the most mudi reads.
func TestListIssuesAsksForAsManySubIssuesAsThereAre(t *testing.T) {
	with := func(num, subs int) githubtest.Issue {
		is := githubtest.Issue{Number: num, Title: "t", URL: "https://github.com/o/r/issues/" + strconv.Itoa(num)}
		for n := 0; n < subs; n++ {
			is.SubIssues = append(is.SubIssues, githubtest.SubIssue{Number: 100*num + n, Title: "s", State: githubtest.IssueOpen})
		}
		return is
	}
	for _, tt := range []struct {
		name   string
		issues []githubtest.Issue
		after  []githubtest.Issue // what GitHub has once the search is answered; nil: the same
		firsts []int
		subs   []int // of each issue returned
	}{
		{"the most of the issues", []githubtest.Issue{with(1, 1), with(2, 3), with(3, 0)}, nil, []int{3}, []int{1, 3, 0}},
		{"none has any: no read", []githubtest.Issue{with(1, 0)}, nil, nil, []int{0}},
		{"as many as mudi reads", []githubtest.Issue{with(1, 50)}, nil, []int{50}, []int{50}},
		{"more than mudi reads is not asked for", []githubtest.Issue{with(1, 51), with(2, 1)}, nil, []int{50}, []int{1}},
		{"one got more since the search: read again with the most",
			[]githubtest.Issue{with(1, 1), with(2, 2)}, []githubtest.Issue{with(1, 4), with(2, 2)}, []int{2, 50}, []int{4, 2}},
		{"one got fewer: no second read", []githubtest.Issue{with(1, 3)}, []githubtest.Issue{with(1, 1)}, []int{3}, []int{1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake := githubtest.New(t, "o/r")
			fake.SetIssues(tt.issues...)
			if tt.after != nil {
				fake.AfterIssueList(func() { fake.SetIssues(tt.after...) })
			}
			got, err := client(t, fake).ListIssues(context.Background(), repo, "is:open")
			var leftOut *github.LeftOutError
			if err != nil && !errors.As(err, &leftOut) {
				t.Fatal(err)
			}
			if firsts := fake.SubIssueFirsts(); !reflect.DeepEqual(firsts, tt.firsts) {
				t.Errorf("asked for %v sub-issues of an issue, want %v", firsts, tt.firsts)
			}
			var subs []int
			for _, is := range got {
				subs = append(subs, len(is.SubIssues))
			}
			if !reflect.DeepEqual(subs, tt.subs) {
				t.Errorf("sub-issues of the issues = %v, want %v", subs, tt.subs)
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

// many returns n issues without sub-issues.
func many(n int) []githubtest.Issue {
	var in []githubtest.Issue
	for i := 1; i <= n; i++ {
		in = append(in, githubtest.Issue{Number: i, Title: "t", URL: "https://github.com/o/r/issues/1"})
	}
	return in
}

func TestListIssuesSaysWhenTheQueryMatchesMoreThanItReads(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(many(101)...)
	got, err := client(t, fake).ListIssues(context.Background(), repo, "is:open")
	var more *github.MoreMatchesError
	if !errors.As(err, &more) {
		t.Fatalf("err = %v, want a *github.MoreMatchesError", err)
	}
	if len(got) != 100 || got[0].Number != 1 || got[99].Number != 100 {
		t.Errorf("got %d issues, want the first 100 with the error", len(got))
	}
	if more.Matches != 101 || more.Read != 100 || !strings.Contains(err.Error(), "101") || !strings.Contains(err.Error(), "100") {
		t.Errorf("err = %v (%+v)", err, more)
	}
}

func TestListIssuesAHundredMatchesAreAllOfThem(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(many(100)...)
	got, err := client(t, fake).ListIssues(context.Background(), repo, "is:open")
	if err != nil || len(got) != 100 {
		t.Fatalf("got %d issues, %v", len(got), err)
	}
}

// Either sign of a cut list is enough, and the sub-issues of the issues read
// are still read.
func TestListIssuesMoreMatchesBySignAlone(t *testing.T) {
	node := `{"__typename":"Issue","id":"I_1","number":1,"title":"t","body":"","url":"https://github.com/o/r/issues/1","subIssuesSummary":{"total":1},"subIssues":{"totalCount":1}}`
	for name, search := range map[string]string{
		"next page": `"pageInfo":{"hasNextPage":true},"nodes":[` + node + `]`,
		"count":     `"issueCount":250,"nodes":[` + node + `]`,
	} {
		t.Run(name, func(t *testing.T) {
			fake := githubtest.New(t, "o/r")
			fake.SetIssues(githubtest.Issue{Number: 1, SubIssues: []githubtest.SubIssue{{Number: 2, Title: "s", State: githubtest.IssueOpen}}})
			fake.SetRaw(githubtest.OpIssueList, `{"data":{"search":{`+search+`}}}`)
			got, err := client(t, fake).ListIssues(context.Background(), repo, "")
			var more *github.MoreMatchesError
			if !errors.As(err, &more) || len(got) != 1 || len(got[0].SubIssues) != 1 {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

// Changed asks GitHub for the most recently updated issue with the ETag of
// the answer before: 304 means that no issue changed.
func TestChangedIsFalseOnlyWhileGitHubAnswersNotModified(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, Title: "t", URL: "https://github.com/o/r/issues/1"})
	c := client(t, fake)
	ctx := context.Background()
	etag, changed, err := c.Changed(ctx, repo, "")
	if err != nil || !changed || etag == "" {
		t.Fatalf("the first answer = %q, %v, %v; want an ETag and changed", etag, changed, err)
	}
	for i := 0; i < 2; i++ {
		next, changed, err := c.Changed(ctx, repo, etag)
		if err != nil || changed || next != etag {
			t.Fatalf("unchanged: %q, %v, %v; want %q and not changed", next, changed, err, etag)
		}
	}
	fake.Touch()
	next, changed, err := c.Changed(ctx, repo, etag)
	if err != nil || !changed || next == etag || next == "" {
		t.Fatalf("after a change: %q, %v, %v; want a new ETag and changed", next, changed, err)
	}
	if got := fake.Watches(); !reflect.DeepEqual(got, []bool{false, true, true, false}) {
		t.Errorf("answered 304: %v", got)
	}
	fake.FailNext("GET", "/issues", 500)
	if again, changed, err := c.Changed(ctx, repo, next); err == nil || !changed || again != next {
		t.Errorf("a failed request = %q, %v, %v; want the old ETag, changed and an error", again, changed, err)
	}
}
