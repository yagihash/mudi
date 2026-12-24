// Package githubtest is a fake GitHub for tests. It keeps issues, sub-issues
// and pull requests as in-memory state and answers the GraphQL operations
// mudi sends, by operation name, from that state. It runs on the in-memory
// network of httptest.NewTestServer, so it needs no port.
//
// The REST writes (labels, comments, issues, sub-issue links) and the status
// mutation change the same state, and a test reads the state back to check
// them. FailNext makes one
// request fail, to test that a repeated write settles to the same state.
package githubtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

// Operation names the fake answers.
const (
	OpIssueList      = "MudiIssueList"
	OpSubIssues      = "MudiSubIssues"
	OpIssueParent    = "MudiIssueParent"
	OpIssueStatus    = "MudiIssueStatus"
	OpSetIssueStatus = "MudiSetIssueStatus"
)

// Status is an issue status a repository offers.
type Status struct{ ID, Name string }

// DefaultStatuses are the statuses a repository offers unless SetStatuses
// says otherwise: GitHub's own, with ids of the fake.
var DefaultStatuses = []Status{
	{"IS_draft", "Draft"}, {"IS_backlog", "Backlog"}, {"IS_todo", "Todo"},
	{"IS_progress", "In progress"}, {"IS_review", "In review"}, {"IS_done", "Done"},
	{"IS_notplanned", "Not planned"}, {"IS_duplicate", "Duplicate"},
}

// closingStatuses close the issue they are set on, as on GitHub; any other
// reopens a closed one.
var closingStatuses = []string{"Done", "Not planned", "Duplicate"}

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
	Title  string
	State  string
	Merged bool
}

// SubIssue is a sub-issue of an Issue.
type SubIssue struct {
	Number   int
	Title    string
	State    string
	ClosedBy []PR
	// Status is the name of its issue status; empty is none.
	Status string
}

// Issue is an issue of the management repository.
type Issue struct {
	Number    int
	Title     string
	Body      string
	URL       string
	SubIssues []SubIssue
	// State is IssueOpen or IssueClosed; empty is open.
	State string
	// Status is the name of its issue status; empty is none.
	Status string
}

// Server is the fake GitHub.
type Server struct {
	t    testing.TB
	srv  *httptest.Server
	repo string

	mu         sync.Mutex
	issues     []Issue
	searches   []string
	subReads   [][]int // the issues of each read of sub-issues, in order
	subFirsts  []int   // how many sub-issues each of those reads asked for of an issue
	rev        int     // goes up with every change of what the fake holds
	watches    []bool  // each conditional read of the newest issue: true when it answered 304
	afterList  func()  // called once, after the next issue list is answered
	raw        map[string]string
	labels     map[int]map[string]bool
	comments   map[int][]comment
	rawREST    map[string]string
	created    []createdIssue
	links      map[int][]int // parent number -> numbers of created issues
	fails      []failRule
	losses     []failRule
	assignable []string       // users an issue can be assigned to
	token      string         // when set, the only token accepted
	auths      []string       // the Authorization of each request, in order
	offered    []Status       // the statuses the repository offers
	status     map[int]string // issue number -> name of its status
	closed     map[int]bool   // issue number -> closed
	statusSets []int          // the issue of each status written, in order
}

// Login is the user the fake's token belongs to, and the author of every
// issue created through it.
const Login = "mudi-user"

type comment struct{ Author, Body string }

type createdIssue struct {
	Number    int
	Title     string
	Body      string
	Labels    []string
	Assignees []string
}

type failRule struct {
	method, suffix string
	code           int
}

// issueID is the id GitHub would give issue n. The REST API links sub-issues
// by id, not by number.
func issueID(n int) int { return 1_000_000 + n }

// New starts a fake GitHub that holds the issues of repo ("owner/name").
func New(t testing.TB, repo string) *Server {
	s := &Server{t: t, repo: repo, raw: map[string]string{}, labels: map[int]map[string]bool{}, comments: map[int][]comment{}, rawREST: map[string]string{}, links: map[int][]int{}, assignable: []string{Login},
		offered: slices.Clone(DefaultStatuses), status: map[int]string{}, closed: map[int]bool{}}
	// REST routes name the host, as the real API does. GraphQL stays on the
	// catch-all, which does not care about the host.
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.serve)
	mux.HandleFunc("POST api.github.com/repos/{owner}/{repo}/issues/{n}/labels", s.restAddLabels)
	mux.HandleFunc("GET api.github.com/repos/{owner}/{repo}/issues/{n}/comments", s.restListComments)
	mux.HandleFunc("POST api.github.com/repos/{owner}/{repo}/issues/{n}/comments", s.restAddComment)
	mux.HandleFunc("GET api.github.com/user", s.restUser)
	mux.HandleFunc("GET api.github.com/repos/{owner}/{repo}/issues", s.restListIssues)
	mux.HandleFunc("POST api.github.com/repos/{owner}/{repo}/issues", s.restCreateIssue)
	mux.HandleFunc("GET api.github.com/repos/{owner}/{repo}/issues/{n}/sub_issues", s.restListSubIssues)
	mux.HandleFunc("POST api.github.com/repos/{owner}/{repo}/issues/{n}/sub_issues", s.restLinkSubIssue)
	s.srv = httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r) {
			s.restError(w, http.StatusUnauthorized, "Bad credentials")
			return
		}
		if code, ok := s.failed(r); ok {
			s.restError(w, code, "injected failure")
			return
		}
		if r.Method != http.MethodGet && !strings.HasSuffix(r.URL.Path, "/graphql") {
			s.Touch() // a write through the REST API
		}
		if code, ok := s.match(&s.losses, r); ok {
			mux.ServeHTTP(httptest.NewRecorder(), r)
			s.restError(w, code, "injected loss of the answer")
			return
		}
		if body, ok := s.rawBody(r); ok {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, body)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	return s
}

// Transport sends every request to the fake, whatever its host.
func (s *Server) Transport() http.RoundTripper { return s.srv.Client().Transport }

// AcceptOnlyToken makes the fake answer 401 to every request that does not
// carry token, as GitHub does for an expired one. Before it is called every
// token is accepted.
func (s *Server) AcceptOnlyToken(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = token
}

// Authorizations returns the Authorization header of each request the fake
// received, in order (an empty string when there was none).
func (s *Server) Authorizations() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.auths...)
}

func (s *Server) authorized(r *http.Request) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := r.Header.Get("Authorization")
	s.auths = append(s.auths, a)
	return s.token == "" || a == "token "+s.token
}

// SetIssues replaces the issues of the repository. The state and status of
// each, and of each sub-issue, are what Status and Closed report until the
// status mutation changes them.
func (s *Server) SetIssues(issues ...Issue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rev++
	s.issues = append([]Issue(nil), issues...)
	for _, is := range issues {
		s.status[is.Number], s.closed[is.Number] = is.Status, is.State == IssueClosed
		for _, sub := range is.SubIssues {
			s.status[sub.Number], s.closed[sub.Number] = sub.Status, sub.State == IssueClosed
		}
	}
}

// SetStatuses sets the statuses the repository offers; none means it offers
// none, as a repository without issue statuses.
func (s *Server) SetStatuses(statuses ...Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.offered = slices.Clone(statuses)
}

// Status returns the name of the status of issue n; empty when it has none.
func (s *Server) Status(n int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status[n]
}

// Closed reports whether issue n is closed.
func (s *Server) Closed(n int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed[n]
}

// StatusSets returns the number of the issue of each status mutation the fake
// received, in order.
func (s *Server) StatusSets() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.statusSets)
}

// nodeID is the GraphQL node id of issue n.
func nodeID(n int) string { return "I_" + strconv.Itoa(n) }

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

// SubIssueReads returns the numbers of the issues each MudiSubIssues query
// asked about, in order.
func (s *Server) SubIssueReads() [][]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.subReads)
}

// Touch makes the fake's issues count as changed, as an update of any issue
// of the repository does on GitHub: the next conditional read of the newest
// issue is answered whole. SetIssues and every write through the REST API do
// it themselves.
func (s *Server) Touch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rev++
}

// Watches returns, for each read of the most recently updated issue (the REST
// list of issues with sort=updated and per_page=1), whether it was answered
// 304 Not Modified, in order. GitHub does not count such an answer against
// the rate limit.
func (s *Server) Watches() []bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.watches)
}

// SubIssueFirsts returns how many sub-issues of an issue each MudiSubIssues
// query asked for (first:), in order. GitHub charges a query for that number
// times the issues asked about.
func (s *Server) SubIssueFirsts() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.subFirsts)
}

// AfterIssueList makes the fake call f once, after it made its next answer to
// MudiIssueList and before it sends it. A test uses it to change the state
// between the issue list and the read of the sub-issues.
func (s *Server) AfterIssueList(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.afterList = f
}

var operationName = regexp.MustCompile(`^\s*(?:query|mutation)\s+(\w+)`)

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
	if m[1] == OpIssueList {
		// Deferred before the lock is taken, so it runs once it is released.
		defer s.runAfterList()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if m[1] == OpSubIssues {
		// Recorded even when the answer is a raw one.
		s.subReads = append(s.subReads, issueNumbers(req.Variables["ids"]))
		first, _ := req.Variables["first"].(float64)
		s.subFirsts = append(s.subFirsts, int(first))
	}
	if m[1] == OpIssueList {
		// no:parent-issue is silently ignored by the other search types.
		if !strings.Contains(req.Query, "search(type: ISSUE_ADVANCED,") {
			s.fail(w, http.StatusBadRequest, "githubtest: the issue list must search with type ISSUE_ADVANCED")
			return
		}
		// Recorded even when the answer is a raw one.
		q, _ := req.Variables["q"].(string)
		s.searches = append(s.searches, q)
	}
	if body, ok := s.raw[m[1]]; ok {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
		return
	}
	switch m[1] {
	case OpIssueList:
		q, _ := req.Variables["q"].(string)
		s.writeJSON(w, s.issueList(q))
	case OpSubIssues:
		first, ok := req.Variables["first"].(float64)
		if !ok || first < 1 || first > 100 || !strings.Contains(req.Query, "subIssues(first: $first)") {
			s.fail(w, http.StatusBadRequest, "githubtest: the sub-issues must be asked for with first: $first between 1 and 100, got %v", req.Variables["first"])
			return
		}
		data, errs := s.subIssues(issueNumbers(req.Variables["ids"]), int(first))
		w.Header().Set("Content-Type", "application/json")
		out := map[string]any{"data": data}
		if len(errs) > 0 {
			out["errors"] = errs
		}
		_ = json.NewEncoder(w).Encode(out)
	case OpIssueParent:
		n, _ := req.Variables["number"].(float64)
		s.writeJSON(w, s.issueParent(int(n)))
	case OpIssueStatus:
		n, _ := req.Variables["number"].(float64)
		s.writeJSON(w, s.issueStatus(int(n)))
	case OpSetIssueStatus:
		s.rev++
		id, _ := req.Variables["issue"].(string)
		st, _ := req.Variables["status"].(string)
		data, err := s.setIssueStatus(id, st)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"setIssueStatus": nil},
				"errors": []map[string]string{{"message": err.Error()}}})
			return
		}
		s.writeJSON(w, data)
	default:
		s.fail(w, http.StatusBadRequest, "githubtest: unknown operation %q", m[1])
	}
}

func (s *Server) runAfterList() {
	s.mu.Lock()
	f := s.afterList
	s.afterList = nil
	s.mu.Unlock()
	if f != nil {
		f()
	}
}

// issueNumbers turns the node ids of a query's variable into issue numbers;
// an id that is not one of the fake's becomes 0.
func issueNumbers(ids any) []int {
	list, _ := ids.([]any)
	out := []int{}
	for _, v := range list {
		id, _ := v.(string)
		n, _ := strconv.Atoi(strings.TrimPrefix(id, "I_"))
		out = append(out, n)
	}
	return out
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
// MudiIssueList and MudiSubIssues queries.
type (
	prNode struct {
		URL    string `json:"url"`
		Title  string `json:"title"`
		State  string `json:"state"`
		Merged bool   `json:"merged"`
	}
	subNode struct {
		Number                         int    `json:"number"`
		Title                          string `json:"title"`
		State                          string `json:"state"`
		ClosedByPullRequestsReferences struct {
			TotalCount int      `json:"totalCount"`
			Nodes      []prNode `json:"nodes"`
		} `json:"closedByPullRequestsReferences"`
	}
	subIssuesSummary struct {
		Total int `json:"total"`
	}
	issueNode struct {
		Typename         string           `json:"__typename"`
		ID               string           `json:"id"`
		Number           int              `json:"number"`
		Title            string           `json:"title"`
		Body             string           `json:"body"`
		URL              string           `json:"url"`
		SubIssuesSummary subIssuesSummary `json:"subIssuesSummary"`
		SubIssues        struct {
			TotalCount int `json:"totalCount"`
		} `json:"subIssues"`
	}
	subIssuesNode struct {
		ID               string           `json:"id"`
		SubIssuesSummary subIssuesSummary `json:"subIssuesSummary"`
		SubIssues        struct {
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
			n := issueNode{Typename: "Issue", ID: nodeID(is.Number), Number: is.Number, Title: is.Title, Body: is.Body, URL: is.URL}
			n.SubIssues.TotalCount = len(s.subNodes(is))
			n.SubIssuesSummary.Total = n.SubIssues.TotalCount
			nodes = append(nodes, n)
		}
	}
	// Like GitHub, it answers with the first 100 and says that there are more.
	const first = 100
	count := len(nodes)
	if count > first {
		nodes = nodes[:first]
	}
	return map[string]any{"search": map[string]any{"issueCount": count, "pageInfo": map[string]any{"hasNextPage": count > first}, "nodes": nodes}}
}

// subIssues answers the sub-issues of the issues with the given numbers, in
// that order. As on GitHub, an unknown issue is null and comes with an error.
func (s *Server) subIssues(numbers []int, first int) (data any, errs []map[string]string) {
	nodes := []*subIssuesNode{}
	for _, num := range numbers {
		i := slices.IndexFunc(s.issues, func(is Issue) bool { return is.Number == num })
		if i < 0 {
			nodes = append(nodes, nil)
			errs = append(errs, map[string]string{"type": "NOT_FOUND",
				"message": fmt.Sprintf("Could not resolve to a node with the global id of '%s'", nodeID(num))})
			continue
		}
		n := &subIssuesNode{ID: nodeID(num)}
		n.SubIssues.Nodes = s.subNodes(s.issues[i])
		n.SubIssuesSummary.Total = len(n.SubIssues.Nodes)
		// Like GitHub, it gives the first ones asked for and the whole total.
		n.SubIssues.Nodes = n.SubIssues.Nodes[:min(first, len(n.SubIssues.Nodes))]
		nodes = append(nodes, n)
	}
	return map[string]any{"nodes": nodes}, errs
}

// subNodes are the sub-issues of is: the ones it was set with, then the ones
// linked through the REST API.
func (s *Server) subNodes(is Issue) []subNode {
	out := []subNode{}
	for _, sub := range is.SubIssues {
		sn := subNode{Number: sub.Number, Title: sub.Title, State: sub.State}
		sn.ClosedByPullRequestsReferences.Nodes = []prNode{}
		sn.ClosedByPullRequestsReferences.TotalCount = len(sub.ClosedBy)
		for _, pr := range sub.ClosedBy {
			sn.ClosedByPullRequestsReferences.Nodes = append(sn.ClosedByPullRequestsReferences.Nodes,
				prNode{URL: pr.URL, Title: pr.Title, State: pr.State, Merged: pr.Merged})
		}
		out = append(out, sn)
	}
	for _, k := range s.links[is.Number] {
		c := s.createdIssue(k)
		sn := subNode{Number: c.Number, Title: c.Title, State: IssueOpen}
		sn.ClosedByPullRequestsReferences.Nodes = []prNode{}
		out = append(out, sn)
	}
	return out
}

// issueParent answers the parent of issue n: null when it has none. The REST
// list of the fake does not tell the parent, as the real one does not always.
func (s *Server) issueParent(n int) any {
	issue := map[string]any{"parent": nil}
	for p, kids := range s.links {
		if slices.Contains(kids, n) {
			issue["parent"] = map[string]int{"number": p}
		}
	}
	return map[string]any{"repository": map[string]any{"issue": issue}}
}

// statusNode is an issue in the answer of MudiIssueStatus.
func (s *Server) statusNode(n int) map[string]any {
	state := IssueOpen
	if s.closed[n] {
		state = IssueClosed
	}
	var status any
	if name := s.status[n]; name != "" {
		status = map[string]string{"name": name}
	}
	return map[string]any{"id": nodeID(n), "number": n, "state": state, "status": status,
		"repository": map[string]string{"nameWithOwner": s.repo}}
}

// issueStatus answers the statuses the repository offers and the status of
// issue n and of its sub-issues; the issue is null when it is unknown.
func (s *Server) issueStatus(n int) any {
	offered := []map[string]string{}
	for _, st := range s.offered {
		offered = append(offered, map[string]string{"id": st.ID, "name": st.Name})
	}
	var issue any
	if s.hasIssue(n) {
		node := s.statusNode(n)
		subs := []any{}
		for _, is := range s.issues {
			if is.Number == n {
				for _, sub := range is.SubIssues {
					subs = append(subs, s.statusNode(sub.Number))
				}
			}
		}
		for _, k := range s.links[n] {
			subs = append(subs, s.statusNode(k))
		}
		node["subIssues"] = map[string]any{"nodes": subs}
		issue = node
	}
	return map[string]any{"repository": map[string]any{
		"planningStatuses": map[string]any{"nodes": offered},
		"issue":            issue,
	}}
}

// setIssueStatus sets the status of the issue with node id to the status
// with id statusID. As on GitHub, a closing status closes the issue and any
// other reopens it.
func (s *Server) setIssueStatus(id, statusID string) (any, error) {
	n, err := strconv.Atoi(strings.TrimPrefix(id, "I_"))
	if err != nil || !strings.HasPrefix(id, "I_") || !s.hasIssue(n) && !s.isSubIssue(n) {
		return nil, fmt.Errorf("could not resolve to a node with the global id of %q", id)
	}
	i := slices.IndexFunc(s.offered, func(st Status) bool { return st.ID == statusID })
	if i < 0 {
		return nil, fmt.Errorf("could not resolve to an issue status with the id of %q", statusID)
	}
	name := s.offered[i].Name
	s.status[n] = name
	s.closed[n] = slices.Contains(closingStatuses, name)
	s.statusSets = append(s.statusSets, n)
	return map[string]any{"setIssueStatus": map[string]any{"issue": map[string]any{"status": map[string]string{"name": name}}}}, nil
}

func (s *Server) isSubIssue(n int) bool {
	for _, is := range s.issues {
		for _, sub := range is.SubIssues {
			if sub.Number == n {
				return true
			}
		}
	}
	return false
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
	out := []string{}
	for _, c := range s.comments[n] {
		out = append(out, c.Body)
	}
	return out
}

// SetComments replaces the comments on issue n with comments by Login. A test
// uses it to seed more comments than fit on one page.
func (s *Server) SetComments(n int, bodies ...string) { s.SetCommentsBy(n, Login, bodies...) }

// SetCommentsBy replaces the comments on issue n with comments by author.
func (s *Server) SetCommentsBy(n int, author string, bodies ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.comments[n] = nil
	for _, b := range bodies {
		s.comments[n] = append(s.comments[n], comment{author, b})
	}
}

// SetParent makes issue n, an issue created through the REST API, a
// sub-issue of parent, as if another tool had linked it.
func (s *Server) SetParent(parent, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.links[parent] = append(s.links[parent], n)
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
	return s.createdIssue(n) != nil
}

func (s *Server) createdIssue(n int) *createdIssue {
	for i := range s.created {
		if s.created[i].Number == n {
			return &s.created[i]
		}
	}
	return nil
}

// FailNext makes the next request whose method is method and whose path ends
// with pathSuffix fail with status code, before it changes anything. It
// fires once.
func (s *Server) FailNext(method, pathSuffix string, code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fails = append(s.fails, failRule{method, pathSuffix, code})
}

func (s *Server) rawBody(r *http.Request) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, body := range s.rawREST {
		if m, suffix, _ := strings.Cut(k, " "); m == r.Method && strings.HasSuffix(r.URL.Path, suffix) {
			return body, true
		}
	}
	return "", false
}

// LoseNext makes the next request with this method and a path ending with
// pathSuffix do its work but answer with status code, as when the answer is
// lost on the way. It fires once.
func (s *Server) LoseNext(method, pathSuffix string, code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.losses = append(s.losses, failRule{method, pathSuffix, code})
}

func (s *Server) failed(r *http.Request) (int, bool) { return s.match(&s.fails, r) }

// match takes the first of rules that is for r.
func (s *Server) match(rules *[]failRule, r *http.Request) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, f := range *rules {
		if f.method == r.Method && strings.HasSuffix(r.URL.Path, f.suffix) {
			*rules = append((*rules)[:i], (*rules)[i+1:]...)
			return f.code, true
		}
	}
	return 0, false
}

// Created returns the number, title and body of every issue created through
// the REST API, in order.
func (s *Server) Created() []Issue {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Issue{}
	for _, c := range s.created {
		out = append(out, Issue{Number: c.Number, Title: c.Title, Body: c.Body})
	}
	return out
}

// CreatedWith returns the labels and assignees issue n was given when it was
// created through the REST API.
func (s *Server) CreatedWith(n int) (labels, assignees []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.createdIssue(n); c != nil {
		return slices.Clone(c.Labels), slices.Clone(c.Assignees)
	}
	return nil, nil
}

// SetAssignable sets the users an issue can be assigned to; Login alone by
// default. Creating an issue assigned to anyone else fails with 422, as on
// GitHub.
func (s *Server) SetAssignable(logins ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.assignable = slices.Clone(logins)
}

// Parent returns the number of the issue that issue n is a sub-issue of, or
// 0 when it is nobody's sub-issue.
func (s *Server) Parent(n int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	for p, kids := range s.links {
		for _, k := range kids {
			if k == n {
				return p
			}
		}
	}
	return 0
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

// The sizes GitHub takes, in characters: of the body of a comment or an issue,
// and of the title of an issue. The fake answers 422 to a longer one, as
// GitHub does. (For a comment, GitHub's limit is also reported as 262,144
// bytes. A body the fake takes is taken under that rule as well.)
const (
	MaxBodyChars  = 65536
	MaxTitleChars = 256
)

// tooLong answers 422 when text has more than limit characters, and reports
// whether it did. what names the text in the answer.
func (s *Server) tooLong(w http.ResponseWriter, what, text string, limit int) bool {
	if utf8.RuneCountInString(text) <= limit {
		return false
	}
	s.restJSON(w, http.StatusUnprocessableEntity, map[string]any{
		"message": "Validation Failed",
		"errors":  []map[string]string{{"code": "custom", "message": fmt.Sprintf("%s is too long (maximum is %d characters)", what, limit)}},
	})
	return true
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
		// Label names are case-insensitive; the first spelling is kept.
		exists := false
		for have := range s.labels[n] {
			if strings.EqualFold(have, l) {
				exists = true
			}
		}
		if !exists {
			s.labels[n][l] = true
		}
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
	User struct {
		Login string `json:"login"`
	} `json:"user"`
}

func newCommentJSON(id int, c comment) commentJSON {
	j := commentJSON{ID: id, Body: c.Body}
	j.User.Login = c.Author
	return j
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
		out = append(out, newCommentJSON(lo+i+1, b))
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
	if s.tooLong(w, "body", in.Body, MaxBodyChars) {
		return
	}
	s.comments[n] = append(s.comments[n], comment{Login, in.Body})
	s.restJSON(w, http.StatusCreated, newCommentJSON(len(s.comments[n]), s.comments[n][len(s.comments[n])-1]))
}

func (s *Server) issueURL(host string, n int) string {
	return fmt.Sprintf("https://%s/%s/issues/%d", strings.TrimPrefix(host, "api."), s.repo, n)
}

type issueJSON struct {
	ID      int    `json:"id"`
	Number  int    `json:"number"`
	HTMLURL string `json:"html_url"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	State   string `json:"state"`
	User    struct {
		Login string `json:"login"`
	} `json:"user"`
}

func (s *Server) issueJSON(host string, c createdIssue) issueJSON {
	j := issueJSON{ID: issueID(c.Number), Number: c.Number, HTMLURL: s.issueURL(host, c.Number), Title: c.Title, Body: c.Body, State: "open"}
	j.User.Login = Login
	return j
}

func (s *Server) restUser(w http.ResponseWriter, r *http.Request) {
	s.restJSON(w, http.StatusOK, map[string]string{"login": Login})
}

// restListIssues lists the issues created through the REST API, open ones
// (with state=all, closed ones too), by creator. The fake's seeded issues have no author and are left out.
func (s *Server) restListIssues(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("owner")+"/"+r.PathValue("repo") != s.repo {
		s.restError(w, http.StatusNotFound, "Not Found")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if q := r.URL.Query(); q.Get("sort") == "updated" && q.Get("per_page") == "1" {
		// The read that watches for a change: like GitHub, the answer has an
		// ETag, and a request that names the current one gets 304.
		etag := fmt.Sprintf(`W/"rev-%d"`, s.rev)
		same := r.Header.Get("If-None-Match") == etag
		s.watches = append(s.watches, same)
		w.Header().Set("ETag", etag)
		if same {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	if c := r.URL.Query().Get("creator"); c != "" && c != Login {
		s.restJSON(w, http.StatusOK, []issueJSON{})
		return
	}
	all := []issueJSON{}
	for _, c := range s.created {
		if s.closed[c.Number] && r.URL.Query().Get("state") != "all" {
			continue
		}
		all = append(all, s.issueJSON(r.Host, c))
	}
	s.page(w, r, len(all), func(lo, hi int) any { return all[lo:hi] })
}

// page answers one page of a list of total items, with the Link header.
func (s *Server) page(w http.ResponseWriter, r *http.Request, total int, slice func(lo, hi int) any) {
	perPage, page := 30, 1
	if v, err := strconv.Atoi(r.URL.Query().Get("per_page")); err == nil && v > 0 {
		perPage = min(v, 100)
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil && v > 0 {
		page = v
	}
	lo := min((page-1)*perPage, total)
	hi := min(lo+perPage, total)
	if hi < total {
		q := r.URL.Query()
		q.Set("per_page", strconv.Itoa(perPage))
		q.Set("page", strconv.Itoa(page+1))
		w.Header().Set("Link", fmt.Sprintf(`<https://%s%s?%s>; rel="next"`, r.Host, r.URL.Path, q.Encode()))
	}
	s.restJSON(w, http.StatusOK, slice(lo, hi))
}

func (s *Server) restCreateIssue(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("owner")+"/"+r.PathValue("repo") != s.repo {
		s.restError(w, http.StatusNotFound, "Not Found")
		return
	}
	var in struct {
		Title     string   `json:"title"`
		Body      string   `json:"body"`
		Labels    []string `json:"labels"`
		Assignees []string `json:"assignees"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Title == "" {
		s.restError(w, http.StatusUnprocessableEntity, "bad body")
		return
	}
	if s.tooLong(w, "title", in.Title, MaxTitleChars) || s.tooLong(w, "body", in.Body, MaxBodyChars) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// GitHub refuses the whole request when an assignee cannot be assigned.
	for _, a := range in.Assignees {
		if !slices.ContainsFunc(s.assignable, func(b string) bool { return strings.EqualFold(a, b) }) {
			s.restJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"message": "Validation Failed",
				"errors":  []map[string]string{{"value": a, "resource": "Issue", "field": "assignees", "code": "invalid"}},
			})
			return
		}
	}
	next := 0
	for _, is := range s.issues {
		next = max(next, is.Number)
	}
	for _, c := range s.created {
		next = max(next, c.Number)
	}
	c := createdIssue{Number: next + 1, Title: in.Title, Body: in.Body, Labels: in.Labels, Assignees: in.Assignees}
	s.created = append(s.created, c)
	s.restJSON(w, http.StatusCreated, s.issueJSON(r.Host, c))
}

func (s *Server) restListSubIssues(w http.ResponseWriter, r *http.Request) {
	n, ok := s.restIssue(w, r)
	if !ok {
		return
	}
	defer s.mu.Unlock()
	all := []issueJSON{}
	for _, is := range s.issues {
		if is.Number == n {
			for _, sub := range is.SubIssues {
				all = append(all, s.issueJSON(r.Host, createdIssue{Number: sub.Number, Title: sub.Title}))
			}
		}
	}
	for _, k := range s.links[n] {
		all = append(all, s.issueJSON(r.Host, *s.createdIssue(k)))
	}
	s.page(w, r, len(all), func(lo, hi int) any { return all[lo:hi] })
}

func (s *Server) restLinkSubIssue(w http.ResponseWriter, r *http.Request) {
	n, ok := s.restIssue(w, r)
	if !ok {
		return
	}
	defer s.mu.Unlock()
	var in struct {
		SubIssueID int `json:"sub_issue_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		s.restError(w, http.StatusUnprocessableEntity, "bad body")
		return
	}
	var child *createdIssue
	for i := range s.created {
		if issueID(s.created[i].Number) == in.SubIssueID {
			child = &s.created[i]
		}
	}
	if child == nil {
		s.restError(w, http.StatusNotFound, "sub_issue_id is not an issue id")
		return
	}
	for _, kids := range s.links {
		for _, k := range kids {
			if k == child.Number {
				s.restError(w, http.StatusUnprocessableEntity, "Issue is already a sub-issue")
				return
			}
		}
	}
	s.links[n] = append(s.links[n], child.Number)
	s.restJSON(w, http.StatusCreated, map[string]int{"number": n})
}
