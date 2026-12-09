// Package githubtest is a fake GitHub for tests. It keeps issues, sub-issues
// and pull requests as in-memory state and answers the GraphQL operations
// mudi sends, by operation name, from that state. It runs on the in-memory
// network of httptest.NewTestServer, so it needs no port.
//
// The REST writes (labels, comments) change the same state, and a test reads
// the state back to check them.
package githubtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strconv"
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
	labels   map[int]map[string]bool
	comments map[int][]string
	rawREST  map[string]string
}

// New starts a fake GitHub that holds the issues of repo ("owner/name").
func New(t testing.TB, repo string) *Server {
	s := &Server{t: t, repo: repo, raw: map[string]string{}, labels: map[int]map[string]bool{}, comments: map[int][]string{}, rawREST: map[string]string{}}
	// REST routes name the host, as the real API does. GraphQL stays on the
	// catch-all, which does not care about the host.
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.serve)
	mux.HandleFunc("POST api.github.com/repos/{owner}/{repo}/issues/{n}/labels", s.restAddLabels)
	mux.HandleFunc("GET api.github.com/repos/{owner}/{repo}/issues/{n}/comments", s.restListComments)
	mux.HandleFunc("POST api.github.com/repos/{owner}/{repo}/issues/{n}/comments", s.restAddComment)
	s.srv = httptest.NewTestServer(t, mux)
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

// SetRawREST makes the fake answer a REST request with body, verbatim, with
// status 200. The request is named by its method and the end of its path
// (for example "POST", "/issues/1/labels"). It is how a test sends a broken
// response.
func (s *Server) SetRawREST(method, pathSuffix, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rawREST[method+" "+pathSuffix] = body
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

// Labels returns the labels on issue n, sorted.
func (s *Server) Labels(n int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for l := range s.labels[n] {
		out = append(out, l)
	}
	sort.Strings(out)
	return out
}

// Comments returns the bodies of the comments on issue n, oldest first.
func (s *Server) Comments(n int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.comments[n]...)
}

// SetComments replaces the comments on issue n. A test uses it to seed more
// comments than fit on one page.
func (s *Server) SetComments(n int, bodies ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.comments[n] = append([]string(nil), bodies...)
}

// restIssue checks the route's repository and issue number, and answers 404
// itself when either is unknown. It returns with s.mu held when ok.
func (s *Server) restIssue(w http.ResponseWriter, r *http.Request) (n int, ok bool) {
	if r.PathValue("owner")+"/"+r.PathValue("repo") != s.repo {
		s.restError(w, http.StatusNotFound, "Not Found")
		return 0, false
	}
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		s.restError(w, http.StatusNotFound, "Not Found")
		return 0, false
	}
	s.mu.Lock()
	for k, body := range s.rawREST {
		if m, suffix, _ := strings.Cut(k, " "); m == r.Method && strings.HasSuffix(r.URL.Path, suffix) {
			s.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, body)
			return 0, false
		}
	}
	if !s.hasIssue(n) {
		s.mu.Unlock()
		s.restError(w, http.StatusNotFound, "Not Found")
		return 0, false
	}
	return n, true
}

func (s *Server) hasIssue(n int) bool {
	for _, is := range s.issues {
		if is.Number == n {
			return true
		}
	}
	return false
}

func (s *Server) restError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": msg})
}

func (s *Server) restJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

type labelJSON struct {
	Name string `json:"name"`
}

func (s *Server) restAddLabels(w http.ResponseWriter, r *http.Request) {
	n, ok := s.restIssue(w, r)
	if !ok {
		return
	}
	defer s.mu.Unlock()
	var in struct {
		Labels []string `json:"labels"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		s.restError(w, http.StatusUnprocessableEntity, "bad body")
		return
	}
	if s.labels[n] == nil {
		s.labels[n] = map[string]bool{}
	}
	for _, l := range in.Labels {
		s.labels[n][l] = true
	}
	// Like GitHub, answer with every label now on the issue.
	all := []labelJSON{}
	for l := range s.labels[n] {
		all = append(all, labelJSON{l})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	s.restJSON(w, http.StatusOK, all)
}

type commentJSON struct {
	ID   int    `json:"id"`
	Body string `json:"body"`
}

func (s *Server) restListComments(w http.ResponseWriter, r *http.Request) {
	n, ok := s.restIssue(w, r)
	if !ok {
		return
	}
	defer s.mu.Unlock()
	perPage, page := 30, 1
	if v, err := strconv.Atoi(r.URL.Query().Get("per_page")); err == nil && v > 0 {
		perPage = min(v, 100)
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && v > 0 {
		page = v
	}
	all := s.comments[n]
	lo := min((page-1)*perPage, len(all))
	hi := min(lo+perPage, len(all))
	out := []commentJSON{}
	for i, b := range all[lo:hi] {
		out = append(out, commentJSON{ID: lo + i + 1, Body: b})
	}
	if hi < len(all) {
		next := fmt.Sprintf("https://%s%s?per_page=%d&page=%d", r.Host, r.URL.Path, perPage, page+1)
		w.Header().Set("Link", fmt.Sprintf(`<%s>; rel="next"`, next))
	}
	s.restJSON(w, http.StatusOK, out)
}

func (s *Server) restAddComment(w http.ResponseWriter, r *http.Request) {
	n, ok := s.restIssue(w, r)
	if !ok {
		return
	}
	defer s.mu.Unlock()
	var in struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Body == "" {
		s.restError(w, http.StatusUnprocessableEntity, "bad body")
		return
	}
	s.comments[n] = append(s.comments[n], in.Body)
	s.restJSON(w, http.StatusCreated, commentJSON{ID: len(s.comments[n]), Body: in.Body})
}
