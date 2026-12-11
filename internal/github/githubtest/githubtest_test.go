package githubtest_test

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/yagihash/mudi/internal/github/githubtest"
)

func post(t *testing.T, s *githubtest.Server, query string, vars map[string]any) (int, map[string]any) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	req, _ := http.NewRequest("POST", "https://api.github.test/graphql", strings.NewReader(string(body)))
	req.Header.Set("GraphQL-Features", "sub_issues")
	resp, err := (&http.Client{Transport: s.Transport()}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("not JSON: %s", b)
	}
	return resp.StatusCode, out
}

func TestIssueListFromState(t *testing.T) {
	s := githubtest.New(t, "o/r")
	s.SetIssues(githubtest.Issue{
		Number: 1, Title: "t", Body: "b", URL: "u1",
		SubIssues: []githubtest.SubIssue{
			{Number: 2, Title: "a", State: githubtest.IssueClosed, ClosedBy: []githubtest.PR{{URL: "p", State: githubtest.PRMerged, Merged: true}}},
			{Number: 3, Title: "b", State: githubtest.IssueOpen},
		},
	})
	code, out := post(t, s, "query MudiIssueList($q: String!) { search(type: ISSUE_ADVANCED, query: $q) }", map[string]any{"q": "repo:o/r is:open"})
	if code != 200 {
		t.Fatalf("status %d: %v", code, out)
	}
	var want map[string]any
	wantJSON := `{"data":{"search":{"issueCount":1,"nodes":[{"__typename":"Issue","number":1,"title":"t","body":"b","url":"u1",` +
		`"subIssuesSummary":{"total":2,"completed":1},"subIssues":{"nodes":[` +
		`{"number":2,"title":"a","state":"CLOSED","closedByPullRequestsReferences":{"totalCount":1,"nodes":[{"url":"p","title":"","state":"MERGED","merged":true}]}},` +
		`{"number":3,"title":"b","state":"OPEN","closedByPullRequestsReferences":{"totalCount":0,"nodes":[]}}]}}]}}}`
	if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("got  %v\nwant %v", out, want)
	}
	if ss := s.Searches(); len(ss) != 1 || ss[0] != "repo:o/r is:open" {
		t.Errorf("searches = %q", ss)
	}
}

func TestIssueListOtherRepoIsEmpty(t *testing.T) {
	s := githubtest.New(t, "o/r")
	s.SetIssues(githubtest.Issue{Number: 1})
	_, out := post(t, s, "query MudiIssueList($q: String!) { search(type: ISSUE_ADVANCED, query: $q) }", map[string]any{"q": "repo:o/other"})
	got, _ := json.Marshal(out)
	if string(got) != `{"data":{"search":{"issueCount":0,"nodes":[]}}}` {
		t.Errorf("got %s", got)
	}
}

func TestSetRaw(t *testing.T) {
	s := githubtest.New(t, "o/r")
	s.SetRaw(githubtest.OpIssueList, `{"data":{"search":null}}`)
	_, out := post(t, s, "query MudiIssueList { search(type: ISSUE_ADVANCED, query: $q) }", nil)
	if d := out["data"].(map[string]any); d["search"] != nil {
		t.Errorf("got %v", out)
	}
}

func TestFailNextUsesItsCode(t *testing.T) {
	s := githubtest.New(t, "o/r")
	s.FailNext("GET", "/user", 503)
	resp, err := (&http.Client{Transport: s.Transport()}).Get("https://api.github.com/user")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 503 {
		t.Errorf("status = %d, want 503", resp.StatusCode)
	}
}
