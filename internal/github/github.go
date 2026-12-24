// Package github reads the issue list of the management repository from
// GitHub's GraphQL API, and turns it into state types. It also writes to the
// repository through REST, in ways that are safe to repeat. Every value is checked
// here, once; the rest of mudi trusts the types.
package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/auth"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
)

// The list is read without paging, so each level is capped.
// A search that matches more than maxIssues issues shows the first
// maxIssues, and says so (*MoreMatchesError). Below that, a list is not cut
// either without saying so: an issue whose
// subIssuesSummary.total is not the number of sub-issues read (more than
// maxSubIssues, or some not visible, which come back null), and a sub-issue
// whose closing pull requests' totalCount is not the number read (more than
// maxClosingPRs, or some null), are errors, because counts over a cut-off
// list would be wrong.
const (
	maxIssues     = 100
	maxSubIssues  = 50
	maxClosingPRs = 10
)

// OpIssueList is the name of the query that lists the issues. The fake GitHub
// tells queries apart by it.
const OpIssueList = "MudiIssueList"

// OpSubIssues is the name of the query that reads the sub-issues of the
// listed issues that have some.
const OpSubIssues = "MudiSubIssues"

// OpIssueParent is the name of the query that reads an issue's parent.
const OpIssueParent = "MudiIssueParent"

// The list is read in two queries because GitHub charges a query for the sizes
// it asks for (first:), not for what comes back. Sub-issues and their closing
// pull requests nested in the search cost 1 + 100 + 100*50 requests, 51 points
// of the 5,000 an hour that the user's every tool shares. Apart, the search
// costs 1 point, and the sub-issues 1 + n + n*first requests for n issues that
// have some. So first is not maxSubIssues but the largest number of
// sub-issues the search just counted (subIssuesFirst): 25 issues with up to 5
// sub-issues each cost 2 points a read instead of 13.
//
// The search reads how many sub-issues an issue has in two ways, only to tell
// which issues to ask about: see mayHaveSubIssues.
var issueListQuery = fmt.Sprintf(`query %s($q: String!) {
  search(type: ISSUE_ADVANCED, query: $q, first: %d) {
    issueCount
    pageInfo { hasNextPage }
    nodes {
      __typename
      ... on Issue {
        id number title body url
        subIssuesSummary { total }
        subIssues { totalCount }
      }
    }
  }
}`, OpIssueList, maxIssues)

// subIssuesQuery reads subIssuesSummary again, so that the number of
// sub-issues read is checked against a total of the same response: sub-issues
// can come and go between the two queries. nodes takes up to 100 ids, which
// maxIssues does not exceed. $first is how many sub-issues are asked for of
// each issue; GitHub charges for it, whatever comes back.
var subIssuesQuery = fmt.Sprintf(`query %s($ids: [ID!]!, $first: Int!) {
  nodes(ids: $ids) {
    ... on Issue {
      id
      subIssuesSummary { total }
      subIssues(first: $first) {
        nodes {
          number title state
          closedByPullRequestsReferences(first: %d, includeClosedPrs: true) {
            totalCount
            nodes { url title state merged }
          }
        }
      }
    }
  }
}`, OpSubIssues, maxClosingPRs)

// Options configures a Client. The zero value talks to config.Host and reads
// the token from gh (auth.TokenForHost), again every TokenMaxAge and when
// GitHub answers 401.
type Options struct {
	// Host is the GitHub host; empty means config.Host, and never gh's
	// default host (see config.Host).
	Host string
	// AuthToken is a token that is never read again; tests use it. When it
	// is empty the token comes from Tokens.
	AuthToken string
	// Tokens reads the token; the default is auth.TokenForHost.
	Tokens TokenReader
	// Now is the clock; the default is time.Now.
	Now       func() time.Time
	Transport http.RoundTripper
}

// requestTimeout bounds one request, so that a connection that hangs does not
// hold a session, and its slot, for ever. A variable for tests.
var requestTimeout = 30 * time.Second

// Client reads from and writes to GitHub.
type Client struct {
	gql  *api.GraphQLClient
	rest *api.RESTClient
	// raw and match are rest with another Accept header, for Read.
	raw, match *api.RESTClient
	// opts makes one more REST client, for a request with a header of its
	// own (Changed).
	opts api.ClientOptions
}

// NewClient makes a Client. It fails when there is no token.
func NewClient(opts Options) (*Client, error) {
	if opts.Host == "" {
		opts.Host = config.Host
	}
	if opts.AuthToken != "" {
		token := opts.AuthToken
		opts.Tokens = func(string) (string, string) { return token, "GH_TOKEN" }
	}
	if opts.Tokens == nil {
		opts.Tokens = auth.TokenForHost
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	base := opts.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	// go-gh is not given the token: it reads it once and keeps it. The
	// transport puts the current one on the requests go-gh marks with a
	// placeholder.
	tt, err := newTokenTransport(opts.Host, opts.Tokens, opts.Now, base)
	if err != nil {
		return nil, err
	}
	co := api.ClientOptions{
		Host:      opts.Host,
		AuthToken: placeholderToken,
		Transport: tt,
		Timeout:   requestTimeout,
	}
	gco := co
	// Sub-issue fields are served only with this feature header.
	gco.Headers = map[string]string{"GraphQL-Features": "sub_issues"}
	gql, err := api.NewGraphQLClient(gco)
	if err != nil {
		return nil, err
	}
	rest, err := api.NewRESTClient(co)
	if err != nil {
		return nil, err
	}
	c := &Client{gql: gql, rest: rest, opts: co}
	for accept, to := range map[string]**api.RESTClient{
		"application/vnd.github.raw+json":        &c.raw,
		"application/vnd.github.text-match+json": &c.match,
	} {
		ro := co
		ro.Headers = map[string]string{"Accept": accept}
		if *to, err = api.NewRESTClient(ro); err != nil {
			return nil, err
		}
	}
	return c, nil
}

type response struct {
	Search struct {
		IssueCount *int `json:"issueCount"`
		PageInfo   *struct {
			HasNextPage *bool `json:"hasNextPage"`
		} `json:"pageInfo"`
		Nodes []*issueNode
	}
}

// MoreMatchesError is what ListIssues returns together with the issues it
// read, when the search matches more than it reads: the issues that come with
// it are whole, and they are the first of the search. Matches counts what the
// search matches, pull requests too; it is 0 when GitHub did not say.
type MoreMatchesError struct{ Matches, Read int }

func (e *MoreMatchesError) Error() string {
	if e.Matches > e.Read {
		return fmt.Sprintf("the query matches %d issues and pull requests, and mudi reads the first %d: the others are not listed", e.Matches, e.Read)
	}
	return fmt.Sprintf("the query matches more than the first %d results mudi reads: the others are not listed", e.Read)
}

// cut is a *MoreMatchesError when the search has more results than the ones
// in the answer, and nil otherwise. Either sign is enough: a next page, or a
// count above what one read holds.
func (r *response) cut() error {
	s := r.Search
	matches := 0
	if s.IssueCount != nil {
		matches = *s.IssueCount
	}
	if (s.PageInfo != nil && s.PageInfo.HasNextPage != nil && *s.PageInfo.HasNextPage) || matches > maxIssues {
		return &MoreMatchesError{Matches: matches, Read: len(s.Nodes)}
	}
	return nil
}

type issueNode struct {
	Typename  string  `json:"__typename"`
	ID        *string `json:"id"`
	Number    *int    `json:"number"`
	Title     *string `json:"title"`
	Body      *string `json:"body"`
	URL       *string `json:"url"`
	SubIssues *struct {
		TotalCount *int `json:"totalCount"`
	} `json:"subIssues"`
	SubIssuesSummary *subIssuesSummary `json:"subIssuesSummary"`
}

type subIssuesSummary struct {
	Total *int `json:"total"`
}

// subIssuesNode is an issue in the answer of subIssuesQuery.
type subIssuesNode struct {
	ID        *string `json:"id"`
	SubIssues *struct {
		Nodes []*subNode
	} `json:"subIssues"`
	SubIssuesSummary *subIssuesSummary `json:"subIssuesSummary"`
}

type subNode struct {
	Number *int    `json:"number"`
	Title  *string `json:"title"`
	State  *string `json:"state"`
	Closes *struct {
		TotalCount *int `json:"totalCount"`
		Nodes      []*prNode
	} `json:"closedByPullRequestsReferences"`
}

type prNode struct {
	URL    *string `json:"url"`
	Title  *string `json:"title"`
	State  *string `json:"state"`
	Merged *bool   `json:"merged"`
}

// LeftOutError is what ListIssues returns together with the issues it read,
// when it left some out: each of its errors names an issue that matched and
// says why it could not be read. The issues that come with it are whole.
type LeftOutError struct{ errs []error }

func (e *LeftOutError) Error() string {
	parts := make([]string, len(e.errs))
	for i, err := range e.errs {
		parts[i] = err.Error()
	}
	return "left out of the list: " + strings.Join(parts, "; ")
}

// Unwrap returns the error of each issue that was left out.
func (e *LeftOutError) Unwrap() []error { return e.errs }

// ListIssues reads the issues of repo that match query, with their
// sub-issues and the pull requests that close them. The sessions are not
// known here: every issue comes back with a nil Session.
//
// An issue that can not be read whole (more sub-issues or closing pull
// requests than mudi reads, a sub-issue the user may not see, an answer that
// lacks a field) is left out, and the others are returned with a
// *LeftOutError that names it: one such issue does not take the list from the
// screen. It is left out and not shown with what could be read, since an
// issue without its sub-issues would be put in another section, and could
// get its worktree swept. When a query itself fails there are no issues, and
// the error is not a *LeftOutError.
//
// When the search matches more than is read, the issues read are returned
// together with a *MoreMatchesError. Both errors can come at once, joined.
func (c *Client) ListIssues(ctx context.Context, repo config.Repo, query string) ([]state.Issue, error) {
	// The advanced search binds OR looser than the repo: qualifier, so the
	// user's query is grouped to keep the search inside the repository.
	q := "repo:" + repo.String() + " (" + query + ")"
	var resp response
	if err := c.gql.DoWithContext(ctx, issueListQuery, map[string]any{"q": q}, &resp); err != nil {
		return nil, fmt.Errorf("list issues of %s: %w", repo, err)
	}
	issues := make([]state.Issue, 0, len(resp.Search.Nodes))
	var leftOut []error
	var ids []string // of the issues to read the sub-issues of
	var at []int     // the index in issues of each of ids
	first := 1       // the most sub-issues the search counted for one of ids
	for i, n := range resp.Search.Nodes {
		// A search for issues can also return pull requests, and a node can
		// be null when it is not visible.
		if n == nil || n.Typename == "PullRequest" {
			continue
		}
		is, err := n.issue()
		if err != nil {
			leftOut = append(leftOut, fmt.Errorf("result %d: %w", i, err))
			continue
		}
		if n.mayHaveSubIssues() {
			ids, at = append(ids, *n.ID), append(at, len(issues))
			first = max(first, *n.SubIssuesSummary.Total, *n.SubIssues.TotalCount)
		}
		issues = append(issues, is)
	}
	if len(ids) > 0 {
		// As many sub-issues are asked for as the search counted, since each
		// one asked for is paid for. An issue can have got more since the
		// search: then all are read again with the most mudi reads, so an
		// issue is never taken for one with too many because of this saving.
		first = min(first, maxSubIssues)
		var subs struct{ Nodes []*subIssuesNode }
		for {
			subs.Nodes = nil
			if err := c.gql.DoWithContext(ctx, subIssuesQuery, map[string]any{"ids": ids, "first": first}, &subs); err != nil {
				return nil, fmt.Errorf("list sub-issues of %s: %w", repo, err)
			}
			if len(subs.Nodes) != len(ids) {
				return nil, fmt.Errorf("list sub-issues of %s: asked for %d issues, got %d", repo, len(ids), len(subs.Nodes))
			}
			if first == maxSubIssues || !slices.ContainsFunc(subs.Nodes, func(n *subIssuesNode) bool { return n.moreThan(first) }) {
				break
			}
			first = maxSubIssues
		}
		// The answer is in the order of ids.
		drop := map[int]bool{} // indexes in issues
		for i, n := range subs.Nodes {
			is := &issues[at[i]]
			var err error
			if n == nil || n.ID == nil || *n.ID != ids[i] {
				err = errors.New("not in the response")
			} else {
				is.SubIssues, err = n.subIssues()
			}
			if err != nil {
				leftOut = append(leftOut, fmt.Errorf("issue #%d: %w", is.Number, err))
				drop[at[i]] = true
			}
		}
		if len(drop) > 0 {
			kept := issues[:0]
			for i, is := range issues {
				if !drop[i] {
					kept = append(kept, is)
				}
			}
			issues = kept
		}
	}
	// Both can be true of one read: some issues left out, and more matches
	// than were read. Each error is found with errors.As.
	var partial []error
	if len(leftOut) > 0 {
		partial = append(partial, &LeftOutError{errs: leftOut})
	}
	if err := resp.cut(); err != nil {
		partial = append(partial, err)
	}
	return issues, errors.Join(partial...)
}

// issue checks the fields of a search result. Its sub-issues are not read
// yet.

func (n *issueNode) issue() (state.Issue, error) {
	if n.Typename != "Issue" {
		return state.Issue{}, fmt.Errorf("unexpected type %q", n.Typename)
	}
	if n.Number == nil {
		return state.Issue{}, fmt.Errorf("an issue has no number")
	}
	num := *n.Number
	switch {
	case n.Title == nil:
		return state.Issue{}, fmt.Errorf("issue #%d: no title", num)
	case n.Body == nil:
		return state.Issue{}, fmt.Errorf("issue #%d: no body", num)
	case n.URL == nil:
		return state.Issue{}, fmt.Errorf("issue #%d: no url", num)
	case n.ID == nil:
		return state.Issue{}, fmt.Errorf("issue #%d: no id", num)
	case n.SubIssues == nil || n.SubIssues.TotalCount == nil || n.SubIssuesSummary == nil || n.SubIssuesSummary.Total == nil:
		return state.Issue{}, fmt.Errorf("issue #%d: no number of sub-issues", num)
	}
	if err := checkURL(*n.URL); err != nil {
		return state.Issue{}, fmt.Errorf("issue #%d: %w", num, err)
	}
	return state.Issue{
		Number: num,
		Title:  textsafe.Line(*n.Title),
		Body:   textsafe.Multiline(*n.Body),
		URL:    *n.URL,
	}, nil
}

// mayHaveSubIssues reports whether to read the sub-issues of a node that
// issue accepted. Either count is enough: when GitHub's two counts disagree,
// the issue is not taken for one without sub-issues on the word of one.
func (n *issueNode) mayHaveSubIssues() bool {
	return *n.SubIssuesSummary.Total != 0 || *n.SubIssues.TotalCount != 0
}

// moreThan reports whether the issue says it has more than first sub-issues.
func (n *subIssuesNode) moreThan(first int) bool {
	return n != nil && n.SubIssuesSummary != nil && n.SubIssuesSummary.Total != nil && *n.SubIssuesSummary.Total > first
}

func (n *subIssuesNode) subIssues() ([]state.SubIssue, error) {
	if n.SubIssues == nil || n.SubIssuesSummary == nil || n.SubIssuesSummary.Total == nil {
		return nil, fmt.Errorf("no sub-issues")
	}
	total := *n.SubIssuesSummary.Total
	if total > maxSubIssues {
		return nil, fmt.Errorf("%d sub-issues, more than the %d mudi reads", total, maxSubIssues)
	}
	var subs []state.SubIssue
	for _, sn := range n.SubIssues.Nodes {
		if sn == nil {
			continue // not visible; caught by the count check below
		}
		sub, err := sn.subIssue()
		if err != nil {
			return nil, err
		}
		subs = append(subs, sub)
	}
	if len(subs) != total {
		return nil, fmt.Errorf("read %d of %d sub-issues (some are not visible)", len(subs), total)
	}
	return subs, nil
}

func (n *subNode) subIssue() (state.SubIssue, error) {
	if n.Number == nil {
		return state.SubIssue{}, fmt.Errorf("a sub-issue has no number")
	}
	num := *n.Number
	switch {
	case n.Title == nil:
		return state.SubIssue{}, fmt.Errorf("sub-issue #%d: no title", num)
	case n.State == nil:
		return state.SubIssue{}, fmt.Errorf("sub-issue #%d: no state", num)
	case n.Closes == nil || n.Closes.TotalCount == nil:
		return state.SubIssue{}, fmt.Errorf("sub-issue #%d: no closing pull requests", num)
	case *n.Closes.TotalCount > maxClosingPRs:
		return state.SubIssue{}, fmt.Errorf("sub-issue #%d: %d closing pull requests, more than the %d mudi reads", num, *n.Closes.TotalCount, maxClosingPRs)
	}
	sub := state.SubIssue{Number: num, Title: textsafe.Line(*n.Title)}
	switch *n.State {
	case "OPEN":
	case "CLOSED":
		sub.Closed = true
	default:
		return state.SubIssue{}, fmt.Errorf("sub-issue #%d: unknown state %q", num, *n.State)
	}
	read := 0
	for _, pn := range n.Closes.Nodes {
		if pn == nil {
			continue // not visible; caught by the count check below
		}
		read++
		pr, err := pn.pr()
		if err != nil {
			return state.SubIssue{}, fmt.Errorf("sub-issue #%d: %w", num, err)
		}
		// Of several pull requests that would close it, show the one that
		// matters most: merged, then open, then closed.
		if sub.ClosedBy == nil || rank(pr.State) > rank(sub.ClosedBy.State) {
			p := pr
			sub.ClosedBy = &p
		}
	}
	if read != *n.Closes.TotalCount {
		return state.SubIssue{}, fmt.Errorf("sub-issue #%d: read %d of %d closing pull requests (some are not visible)", num, read, *n.Closes.TotalCount)
	}
	return sub, nil
}

func rank(s state.PRState) int {
	switch s {
	case state.PRMerged:
		return 3
	case state.PROpen:
		return 2
	}
	return 1
}

func (n *prNode) pr() (state.PR, error) {
	if n.URL == nil {
		return state.PR{}, fmt.Errorf("a pull request has no url")
	}
	if err := checkURL(*n.URL); err != nil {
		return state.PR{}, fmt.Errorf("pull request: %w", err)
	}
	if n.State == nil || n.Merged == nil {
		return state.PR{}, fmt.Errorf("pull request %s: no state", *n.URL)
	}
	pr := state.PR{URL: *n.URL}
	if n.Title != nil {
		pr.Title = textsafe.Line(*n.Title)
	}
	switch {
	case *n.Merged || *n.State == "MERGED":
		pr.State = state.PRMerged
	case *n.State == "OPEN":
		pr.State = state.PROpen
	case *n.State == "CLOSED":
		pr.State = state.PRClosed
	default:
		return state.PR{}, fmt.Errorf("pull request %s: unknown state %q", *n.URL, textsafe.Line(*n.State))
	}
	return pr, nil
}

// checkURL accepts only a github.com URL without control characters.
func checkURL(u string) error {
	if !strings.HasPrefix(u, "https://github.com/") {
		return fmt.Errorf("url %q is not under https://github.com/", textsafe.Line(u))
	}
	if strings.ContainsFunc(u, textsafe.IsUnsafe) {
		return fmt.Errorf("url %q has control or direction-changing characters", textsafe.Line(u))
	}
	return nil
}
