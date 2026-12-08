// Package github is a small client for the parts of the GitHub REST API that
// mudi uses. It talks to api.github.com directly with a token; tests point it
// at the fake in the githubtest package.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	baseURL    = "https://api.github.com"
	apiVersion = "2022-11-28"
)

// Client calls the GitHub REST API.
type Client struct {
	http  *http.Client
	token string
}

// New returns a Client that sends requests with httpClient, authenticating
// with token. A nil httpClient means http.DefaultClient.
func New(httpClient *http.Client, token string) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{http: httpClient, token: token}
}

// APIError is returned for 4xx and 5xx responses.
type APIError struct {
	Method     string
	Path       string
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("github: %s %s: %d %s: %s", e.Method, e.Path, e.StatusCode, http.StatusText(e.StatusCode), e.Message)
}

// IsNotFound reports whether err is a 404 response from GitHub.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound
}

// Repo identifies a repository.
type Repo struct {
	Owner string
	Name  string
}

func (r Repo) String() string { return r.Owner + "/" + r.Name }

// Issue is a GitHub issue.
type Issue struct {
	ID     int64
	Number int
	Title  string
	Body   string
	State  string
	Labels []string
	URL    string // html_url
	Repo   Repo
}

// issueJSON is the wire form shared by the issue and search endpoints.
type issueJSON struct {
	ID            int64  `json:"id"`
	Number        int    `json:"number"`
	Title         string `json:"title"`
	Body          string `json:"body"`
	State         string `json:"state"`
	HTMLURL       string `json:"html_url"`
	RepositoryURL string `json:"repository_url"`
	Labels        []struct {
		Name string `json:"name"`
	} `json:"labels"`
	PullRequest *json.RawMessage `json:"pull_request"`
}

func (j issueJSON) issue() Issue {
	is := Issue{
		ID:     j.ID,
		Number: j.Number,
		Title:  j.Title,
		Body:   j.Body,
		State:  j.State,
		URL:    j.HTMLURL,
		Repo:   repoFromURL(j.RepositoryURL),
	}
	for _, l := range j.Labels {
		is.Labels = append(is.Labels, l.Name)
	}
	return is
}

// repoFromURL extracts owner/name from a repository_url such as
// https://api.github.com/repos/owner/name.
func repoFromURL(s string) Repo {
	u, err := url.Parse(s)
	if err != nil {
		return Repo{}
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 3 || parts[0] != "repos" {
		return Repo{}
	}
	return Repo{Owner: parts[1], Name: parts[2]}
}

// GetIssue fetches one issue.
func (c *Client) GetIssue(ctx context.Context, owner, repo string, number int) (Issue, error) {
	path := fmt.Sprintf("/repos/%s/%s/issues/%d", url.PathEscape(owner), url.PathEscape(repo), number)
	var j issueJSON
	if _, err := c.do(ctx, http.MethodGet, path, nil, &j); err != nil {
		return Issue{}, err
	}
	is := j.issue()
	// Be independent of repository_url being present in the response.
	is.Repo = Repo{Owner: owner, Name: repo}
	return is, nil
}

// Comment is an issue comment.
type Comment struct {
	ID   int64
	Body string
}

func issuePath(owner, repo string, number int) string {
	return fmt.Sprintf("/repos/%s/%s/issues/%d", url.PathEscape(owner), url.PathEscape(repo), number)
}

func jsonBody(v any) (io.Reader, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(data), nil
}

// AddLabels adds labels to an issue. Labels already on the issue are kept.
func (c *Client) AddLabels(ctx context.Context, owner, repo string, number int, labels []string) error {
	body, err := jsonBody(map[string][]string{"labels": labels})
	if err != nil {
		return err
	}
	_, err = c.do(ctx, http.MethodPost, issuePath(owner, repo, number)+"/labels", body, nil)
	return err
}

// RemoveLabel removes one label from an issue. A 404 (the label is not on the
// issue, or the issue does not exist) is not an error: the goal state, the
// label being absent, already holds.
func (c *Client) RemoveLabel(ctx context.Context, owner, repo string, number int, label string) error {
	_, err := c.do(ctx, http.MethodDelete, issuePath(owner, repo, number)+"/labels/"+url.PathEscape(label), nil, nil)
	if err != nil && !IsNotFound(err) {
		return err
	}
	return nil
}

// CreateComment adds a comment to an issue.
func (c *Client) CreateComment(ctx context.Context, owner, repo string, number int, body string) error {
	rb, err := jsonBody(map[string]string{"body": body})
	if err != nil {
		return err
	}
	_, err = c.do(ctx, http.MethodPost, issuePath(owner, repo, number)+"/comments", rb, nil)
	return err
}

// ListComments returns the comments of an issue, oldest first, following
// pagination.
func (c *Client) ListComments(ctx context.Context, owner, repo string, number int) ([]Comment, error) {
	next := baseURL + issuePath(owner, repo, number) + "/comments?per_page=100"
	var comments []Comment
	for page := 0; next != "" && page < maxSearchPages; page++ {
		var res []struct {
			ID   int64  `json:"id"`
			Body string `json:"body"`
		}
		hdr, err := c.doURL(ctx, http.MethodGet, next, nil, &res)
		if err != nil {
			return nil, err
		}
		for _, r := range res {
			comments = append(comments, Comment{ID: r.ID, Body: r.Body})
		}
		next = nextLink(hdr)
	}
	return comments, nil
}

// maxSearchPages bounds how many pages SearchIssues follows. GitHub's search
// returns at most 1000 results anyway (10 pages of 100).
const maxSearchPages = 10

// SearchResult is the outcome of an issue search.
type SearchResult struct {
	Issues []Issue
	// Total is the number of matches GitHub reports (total_count). It can be
	// larger than len(Issues): a search returns at most 1000 results.
	Total int
	// Truncated reports that GitHub has matches that Issues does not hold.
	Truncated bool
	// Incomplete reports that GitHub says the search timed out and the
	// results may be missing matches (incomplete_results).
	Incomplete bool
}

// SearchIssues runs an issue search and returns the matching issues. It
// ignores whether the result is truncated or incomplete; use Search to know.
func (c *Client) SearchIssues(ctx context.Context, query string) ([]Issue, error) {
	res, err := c.Search(ctx, query)
	return res.Issues, err
}

// Search runs an issue search (GET /search/issues) and returns the matching
// issues, following pagination up to maxSearchPages pages. "is:issue" is
// added to query so pull requests are not returned. The result says when
// GitHub has more matches than were fetched, or flagged the search incomplete.
func (c *Client) Search(ctx context.Context, query string) (SearchResult, error) {
	params := url.Values{
		"q":        {strings.TrimSpace(query + " is:issue")},
		"per_page": {"100"},
	}
	next := baseURL + "/search/issues?" + params.Encode()
	var out SearchResult
	fetched := 0
	for page := 0; next != "" && page < maxSearchPages; page++ {
		var res struct {
			TotalCount        int         `json:"total_count"`
			IncompleteResults bool        `json:"incomplete_results"`
			Items             []issueJSON `json:"items"`
		}
		hdr, err := c.doURL(ctx, http.MethodGet, next, nil, &res)
		if err != nil {
			return SearchResult{}, err
		}
		out.Total = res.TotalCount
		out.Incomplete = out.Incomplete || res.IncompleteResults
		fetched += len(res.Items)
		for _, j := range res.Items {
			if j.PullRequest != nil {
				continue
			}
			out.Issues = append(out.Issues, j.issue())
		}
		next = nextLink(hdr)
	}
	out.Truncated = out.Total > fetched
	return out, nil
}

// nextLink returns the rel="next" URL of a Link header, or "" if there is
// none or it does not point at the GitHub API (the token must not be sent
// elsewhere).
func nextLink(h http.Header) string {
	for _, v := range h.Values("Link") {
		for _, part := range strings.Split(v, ",") {
			target, params, _ := strings.Cut(strings.TrimSpace(part), ";")
			if !strings.Contains(params, `rel="next"`) {
				continue
			}
			target = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(target), "<"), ">")
			if strings.HasPrefix(target, baseURL+"/") {
				return target
			}
		}
	}
	return ""
}

// do sends a request to pathAndQuery (relative to the API base URL) and
// decodes a JSON response into out when out is non-nil. It returns the
// response headers.
func (c *Client) do(ctx context.Context, method, pathAndQuery string, body io.Reader, out any) (http.Header, error) {
	return c.doURL(ctx, method, baseURL+pathAndQuery, body, out)
}

func (c *Client) doURL(ctx context.Context, method, fullURL string, body io.Reader, out any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, method, fullURL, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, newAPIError(req, resp)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return nil, fmt.Errorf("github: %s %s: decode response: %w", method, req.URL.Path, err)
		}
	}
	return resp.Header, nil
}

func newAPIError(req *http.Request, resp *http.Response) error {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	msg := strings.TrimSpace(string(data))
	var payload struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &payload) == nil && payload.Message != "" {
		msg = payload.Message
	}
	return &APIError{Method: req.Method, Path: req.URL.Path, StatusCode: resp.StatusCode, Message: msg}
}
