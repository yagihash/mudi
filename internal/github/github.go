// Package github reads the issue list of the management repository from
// GitHub's GraphQL API, and turns it into state types. It also writes to the
// repository through REST, in ways that are safe to repeat. Every value is checked
// here, once; the rest of mudi trusts the types.
package github

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/state"
)

// The list is read in one query and is not paged, so each level is capped.
// A search that matches more than maxIssues issues shows the first
// maxIssues. Below that, a list is never cut silently: an issue whose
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

// OpIssueList is the name of the query. The fake GitHub tells queries apart
// by it.
const OpIssueList = "MudiIssueList"

// OpIssueParent is the name of the query that reads an issue's parent.
const OpIssueParent = "MudiIssueParent"

var issueListQuery = fmt.Sprintf(`query %s($q: String!) {
  search(type: ISSUE, query: $q, first: %d) {
    nodes {
      __typename
      ... on Issue {
        number title body url
        subIssuesSummary { total completed }
        subIssues(first: %d) {
          nodes {
            number title state
            closedByPullRequestsReferences(first: %d, includeClosedPrs: true) {
              totalCount
              nodes { url state merged }
            }
          }
        }
      }
    }
  }
}`, OpIssueList, maxIssues, maxSubIssues, maxClosingPRs)

// Options configures a Client. The zero value takes the host and the
// authentication from gh's configuration; tests set all three.
type Options struct {
	Host      string
	AuthToken string
	Transport http.RoundTripper
}

// Client reads from and writes to GitHub.
type Client struct {
	gql  *api.GraphQLClient
	rest *api.RESTClient
}

// NewClient makes a Client.
func NewClient(opts Options) (*Client, error) {
	gql, err := api.NewGraphQLClient(api.ClientOptions{
		Host:      opts.Host,
		AuthToken: opts.AuthToken,
		Transport: opts.Transport,
		// Sub-issue fields are served only with this feature header.
		Headers: map[string]string{"GraphQL-Features": "sub_issues"},
	})
	if err != nil {
		return nil, err
	}
	rest, err := api.NewRESTClient(api.ClientOptions{
		Host:      opts.Host,
		AuthToken: opts.AuthToken,
		Transport: opts.Transport,
	})
	if err != nil {
		return nil, err
	}
	return &Client{gql: gql, rest: rest}, nil
}

type response struct {
	Search struct {
		Nodes []*issueNode
	}
}

type issueNode struct {
	Typename  string  `json:"__typename"`
	Number    *int    `json:"number"`
	Title     *string `json:"title"`
	Body      *string `json:"body"`
	URL       *string `json:"url"`
	SubIssues *struct {
		Nodes []*subNode
	} `json:"subIssues"`
	SubIssuesSummary *struct {
		Total     int
		Completed int
	} `json:"subIssuesSummary"`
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
	State  *string `json:"state"`
	Merged *bool   `json:"merged"`
}

// ListIssues reads the issues of repo that match query, with their
// sub-issues and the pull requests that close them. The sessions are not
// known here: every issue comes back with a nil Session.
func (c *Client) ListIssues(ctx context.Context, repo config.Repo, query string) ([]state.Issue, error) {
	q := "repo:" + repo.String() + " " + query
	var resp response
	if err := c.gql.DoWithContext(ctx, issueListQuery, map[string]any{"q": q}, &resp); err != nil {
		return nil, fmt.Errorf("list issues of %s: %w", repo, err)
	}
	issues := make([]state.Issue, 0, len(resp.Search.Nodes))
	for i, n := range resp.Search.Nodes {
		// A search for issues can also return pull requests, and a node can
		// be null when it is not visible.
		if n == nil || n.Typename == "PullRequest" {
			continue
		}
		is, err := n.issue()
		if err != nil {
			return nil, fmt.Errorf("list issues of %s: result %d: %w", repo, i, err)
		}
		issues = append(issues, is)
	}
	return issues, nil
}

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
	case n.SubIssues == nil || n.SubIssuesSummary == nil:
		return state.Issue{}, fmt.Errorf("issue #%d: no sub-issues", num)
	}
	if err := checkURL(*n.URL); err != nil {
		return state.Issue{}, fmt.Errorf("issue #%d: %w", num, err)
	}
	if n.SubIssuesSummary.Total > maxSubIssues {
		return state.Issue{}, fmt.Errorf("issue #%d: %d sub-issues, more than the %d mudi reads", num, n.SubIssuesSummary.Total, maxSubIssues)
	}
	is := state.Issue{
		Number: num,
		Title:  stripControl(*n.Title, false),
		Body:   stripControl(*n.Body, true),
		URL:    *n.URL,
	}
	for _, sn := range n.SubIssues.Nodes {
		if sn == nil {
			continue // not visible; caught by the count check below
		}
		sub, err := sn.subIssue()
		if err != nil {
			return state.Issue{}, fmt.Errorf("issue #%d: %w", num, err)
		}
		is.SubIssues = append(is.SubIssues, sub)
	}
	if len(is.SubIssues) != n.SubIssuesSummary.Total {
		return state.Issue{}, fmt.Errorf("issue #%d: read %d of %d sub-issues (some are not visible)", num, len(is.SubIssues), n.SubIssuesSummary.Total)
	}
	return is, nil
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
	sub := state.SubIssue{Number: num, Title: stripControl(*n.Title, false)}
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
	switch {
	case *n.Merged || *n.State == "MERGED":
		pr.State = state.PRMerged
	case *n.State == "OPEN":
		pr.State = state.PROpen
	case *n.State == "CLOSED":
		pr.State = state.PRClosed
	default:
		return state.PR{}, fmt.Errorf("pull request %s: unknown state %q", *n.URL, stripControl(*n.State, false))
	}
	return pr, nil
}

// checkURL accepts only a github.com URL without control characters.
func checkURL(u string) error {
	if !strings.HasPrefix(u, "https://github.com/") {
		return fmt.Errorf("url %q is not under https://github.com/", stripControl(u, false))
	}
	if strings.ContainsFunc(u, unicode.IsControl) {
		return fmt.Errorf("url %q has control characters", stripControl(u, false))
	}
	return nil
}

// stripControl removes control characters, which could drive the terminal.
// With multiline, newlines and tabs stay.
func stripControl(s string, multiline bool) string {
	return strings.Map(func(r rune) rune {
		if multiline && (r == '\n' || r == '\t') {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
