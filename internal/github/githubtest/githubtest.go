// Package githubtest is a fake GitHub for tests. It keeps issues, sub-issues
// and pull requests as in-memory state and answers the GraphQL operations
// mudi sends, by operation name, from that state. It runs on the in-memory
// network of httptest.NewTestServer, so it needs no port.
//
// The REST writes are added to the same state later.
package githubtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// Operation names the fake answers.
const OpIssueList = "MudiIssueList"

// Pull request states, as GitHub names them.
const (
	PROpen   = "OPEN"
	PRMerged = "MERGED"
	PRClosed = "CLOSED"
)

// Sub-issue states, as GitHub names them.
const (
	IssueOpen   = "OPEN"
	IssueClosed = "CLOSED"
)

// PR is a pull request that closes a sub-issue. State is kept as a string so
// a test can put a value GitHub never sends.
type PR struct {
	URL    string
	State  string
	Merged bool
}

// SubIssue is a sub-issue of an Issue.
type SubIssue struct {
	Number   int
	Title    string
	State    string
	ClosedBy []PR
}

// Issue is an issue of the management repository.
type Issue struct {
	Number    int
	Title     string
	Body      string
	URL       string
	SubIssues []SubIssue
}

// Server is the fake GitHub.
type Server struct {
	t    testing.TB
	srv  *httptest.Server
	repo string

	mu       sync.Mutex
	issues   []Issue
	searches []string
	raw      map[string]string
}

// New starts a fake GitHub that holds the issues of repo ("owner/name").
func New(t testing.TB, repo string) *Server {
	s := &Server{t: t, repo: repo, raw: map[string]string{}}
	s.srv = httptest.NewTestServer(t, http.HandlerFunc(s.serve))
	return s
}

// Transport sends every request to the fake, whatever its host.
func (s *Server) Transport() http.RoundTripper { return s.srv.Client().Transport }

// SetIssues replaces the issues of the repository.
func (s *Server) SetIssues(issues ...Issue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.issues = append([]Issue(nil), issues...)
}

// SetRaw makes the fake answer the operation with body, verbatim, instead of
// answering from its state. It is how a test sends a broken response.
func (s *Server) SetRaw(operation, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.raw[operation] = body
}

// Searches returns the search strings the fake received, in order.
func (s *Server) Searches() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.searches...)
}

var operationName = regexp.MustCompile(`^\s*query\s+(\w+)`)

type graphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/graphql") {
		s.fail(w, http.StatusNotFound, "githubtest: unknown endpoint %s %s", r.Method, r.URL.Path)
		return
	}
	if r.Header.Get("GraphQL-Features") != "sub_issues" {
		s.fail(w, http.StatusBadRequest, "githubtest: sub-issues need the GraphQL-Features: sub_issues header")
		return
	}
	var req graphQLRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.fail(w, http.StatusBadRequest, "githubtest: bad request body: %v", err)
		return
	}
	m := operationName.FindStringSubmatch(req.Query)
	if m == nil {
		s.fail(w, http.StatusBadRequest, "githubtest: the query has no operation name: %q", req.Query)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if body, ok := s.raw[m[1]]; ok {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
		return
	}
	switch m[1] {
	case OpIssueList:
		q, _ := req.Variables["q"].(string)
		s.searches = append(s.searches, q)
		s.writeJSON(w, s.issueList(q))
	default:
		s.fail(w, http.StatusBadRequest, "githubtest: unknown operation %q", m[1])
	}
}

func (s *Server) fail(w http.ResponseWriter, code int, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	s.t.Errorf("%s", msg)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]string{{"message": msg}}})
}

func (s *Server) writeJSON(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

// The response shapes below are what GitHub's GraphQL API sends for the
// MudiIssueList query.
type (
	prNode struct {
		URL    string `json:"url"`
		State  string `json:"state"`
		Merged bool   `json:"merged"`
	}
	subNode struct {
		Number                         int    `json:"number"`
		Title                          string `json:"title"`
		State                          string `json:"state"`
		ClosedByPullRequestsReferences struct {
			Nodes []prNode `json:"nodes"`
		} `json:"closedByPullRequestsReferences"`
	}
	issueNode struct {
		Typename         string `json:"__typename"`
		Number           int    `json:"number"`
		Title            string `json:"title"`
		Body             string `json:"body"`
		URL              string `json:"url"`
		SubIssuesSummary struct {
			Total     int `json:"total"`
			Completed int `json:"completed"`
		} `json:"subIssuesSummary"`
		SubIssues struct {
			Nodes []subNode `json:"nodes"`
		} `json:"subIssues"`
	}
)

// issueList answers a search. The fake does not parse search syntax: it
// returns the issues of its repository when the search names it with
// repo:owner/name, and nothing otherwise.
func (s *Server) issueList(q string) any {
	nodes := []issueNode{}
	if hasToken(q, "repo:"+s.repo) {
		for _, is := range s.issues {
			n := issueNode{Typename: "Issue", Number: is.Number, Title: is.Title, Body: is.Body, URL: is.URL}
			n.SubIssues.Nodes = []subNode{}
			for _, sub := range is.SubIssues {
				sn := subNode{Number: sub.Number, Title: sub.Title, State: sub.State}
				sn.ClosedByPullRequestsReferences.Nodes = []prNode{}
				for _, pr := range sub.ClosedBy {
					sn.ClosedByPullRequestsReferences.Nodes = append(sn.ClosedByPullRequestsReferences.Nodes,
						prNode{URL: pr.URL, State: pr.State, Merged: pr.Merged})
				}
				n.SubIssues.Nodes = append(n.SubIssues.Nodes, sn)
				n.SubIssuesSummary.Total++
				if sub.State == IssueClosed {
					n.SubIssuesSummary.Completed++
				}
			}
			nodes = append(nodes, n)
		}
	}
	return map[string]any{"search": map[string]any{"issueCount": len(nodes), "nodes": nodes}}
}

func hasToken(q, tok string) bool {
	for _, f := range strings.Fields(q) {
		if f == tok {
			return true
		}
	}
	return false
}
