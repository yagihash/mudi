// Package githubtest is an in-memory fake of the parts of GitHub that mudi
// uses. It runs on httptest.NewTestServer, so it opens no ports.
//
// Tests seed state with AddIssue, point a github.Client at Fake.Client(), and
// read the resulting state back with GetIssue. New endpoints are added by
// registering a handler in routes and extending the state structs.
package githubtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
)

const host = "api.github.com"

// Comment is a comment on an issue in the fake.
type Comment struct {
	ID   int64
	Body string
}

// Issue is the state of one issue in the fake.
type Issue struct {
	ID     int64
	Number int // assigned by AddIssue
	Title  string
	Body   string
	State  string // "open" (default) or "closed"
	Labels []string
	// Comments are the comments left on the issue, oldest first.
	Comments []Comment
	// PullRequest marks the item as a pull request; GitHub's search returns
	// those alongside issues.
	PullRequest bool
}

type repoState struct {
	owner, name string
	issues      map[int]*Issue
	nextNumber  int
}

// Fake is a fake GitHub.
type Fake struct {
	t      testing.TB
	server *httptest.Server

	mu       sync.Mutex
	repos    map[string]*repoState // keyed by "owner/name"
	nextID   int64
	parents  map[int64]issueRef   // sub-issue id -> parent
	children map[issueRef][]int64 // parent -> sub-issue ids in order
	requests []http.Header
}

// New starts a fake GitHub that is shut down when the test ends.
func New(t testing.TB) *Fake {
	f := &Fake{t: t, repos: map[string]*repoState{}, nextID: 1000,
		parents: map[int64]issueRef{}, children: map[issueRef][]int64{}}
	mux := http.NewServeMux()
	f.routes(mux)
	f.server = httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.Header.Clone())
		f.mu.Unlock()
		mux.ServeHTTP(w, r)
	}))
	return f
}

// Client returns an HTTP client whose requests all reach the fake.
func (f *Fake) Client() *http.Client { return f.server.Client() }

// Requests returns the headers of every request received so far.
func (f *Fake) Requests() []http.Header {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]http.Header(nil), f.requests...)
}

// routes registers the handlers. Patterns include method and host.
func (f *Fake) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+host+"/repos/{owner}/{repo}/issues/{number}", f.getIssue)
	mux.HandleFunc("POST "+host+"/repos/{owner}/{repo}/issues/{number}/labels", f.addLabels)
	mux.HandleFunc("DELETE "+host+"/repos/{owner}/{repo}/issues/{number}/labels/{name}", f.removeLabel)
	mux.HandleFunc("POST "+host+"/repos/{owner}/{repo}/issues/{number}/comments", f.createComment)
	mux.HandleFunc("GET "+host+"/repos/{owner}/{repo}/issues/{number}/comments", f.listComments)
	mux.HandleFunc("GET "+host+"/search/issues", f.search)
	mux.HandleFunc("POST "+host+"/repos/{owner}/{repo}/issues", f.createIssue)
	mux.HandleFunc("POST "+host+"/repos/{owner}/{repo}/issues/{number}/sub_issues", f.addSubIssue)
	mux.HandleFunc("GET "+host+"/repos/{owner}/{repo}/issues/{number}/sub_issues", f.listSubIssues)
}

// AddIssue adds an issue to owner/repo (creating the repository if needed)
// and returns it with its number and ID assigned.
func (f *Fake) AddIssue(owner, repo string, is Issue) Issue {
	f.mu.Lock()
	defer f.mu.Unlock()
	rs := f.repo(owner, repo)
	rs.nextNumber++
	is.Number = rs.nextNumber
	if is.ID == 0 {
		f.nextID++
		is.ID = f.nextID
	}
	if is.State == "" {
		is.State = "open"
	}
	is.Labels = append([]string(nil), is.Labels...)
	is.Comments = append([]Comment(nil), is.Comments...)
	rs.issues[is.Number] = &is
	return is
}

// GetIssue returns the current state of an issue.
func (f *Fake) GetIssue(owner, repo string, number int) (Issue, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rs, ok := f.repos[owner+"/"+repo]
	if !ok {
		return Issue{}, false
	}
	is, ok := rs.issues[number]
	if !ok {
		return Issue{}, false
	}
	cp := *is
	cp.Labels = append([]string(nil), is.Labels...)
	cp.Comments = append([]Comment(nil), is.Comments...)
	return cp, true
}

// repo returns the state of owner/name, creating it. f.mu must be held.
func (f *Fake) repo(owner, name string) *repoState {
	key := owner + "/" + name
	rs, ok := f.repos[key]
	if !ok {
		rs = &repoState{owner: owner, name: name, issues: map[int]*Issue{}}
		f.repos[key] = rs
	}
	return rs
}

func (f *Fake) getIssue(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		writeError(w, http.StatusNotFound, "Not Found")
		return
	}
	is, ok := f.GetIssue(r.PathValue("owner"), r.PathValue("repo"), number)
	if !ok {
		writeError(w, http.StatusNotFound, "Not Found")
		return
	}
	writeJSON(w, http.StatusOK, issueJSON(r.PathValue("owner"), r.PathValue("repo"), is))
}

type labelJSON struct {
	Name string `json:"name"`
}

type issueResponse struct {
	ID            int64             `json:"id"`
	Number        int               `json:"number"`
	Title         string            `json:"title"`
	Body          string            `json:"body"`
	State         string            `json:"state"`
	Labels        []labelJSON       `json:"labels"`
	HTMLURL       string            `json:"html_url"`
	RepositoryURL string            `json:"repository_url"`
	PullRequest   map[string]string `json:"pull_request,omitempty"`
}

func issueJSON(owner, repo string, is Issue) issueResponse {
	out := issueResponse{
		ID:            is.ID,
		Number:        is.Number,
		Title:         is.Title,
		Body:          is.Body,
		State:         is.State,
		Labels:        []labelJSON{},
		HTMLURL:       fmt.Sprintf("https://github.com/%s/%s/issues/%d", owner, repo, is.Number),
		RepositoryURL: fmt.Sprintf("https://%s/repos/%s/%s", host, owner, repo),
	}
	for _, l := range is.Labels {
		out.Labels = append(out.Labels, labelJSON{Name: l})
	}
	if is.PullRequest {
		out.PullRequest = map[string]string{}
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"message": msg})
}
