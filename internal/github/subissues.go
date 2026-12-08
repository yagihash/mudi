package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// IssueID is the global id of an issue (Issue.ID). It is a distinct type so
// it cannot be mixed up with an issue number (Issue.Number, an int): the
// sub-issues API takes the id of the child, not its number.
type IssueID int64

func issuesPath(owner, repo string) string {
	return fmt.Sprintf("/repos/%s/%s/issues", url.PathEscape(owner), url.PathEscape(repo))
}

func jsonBody(v any) (*bytes.Reader, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(data), nil
}

// CreateIssue creates an issue in owner/repo (POST /repos/{owner}/{repo}/issues).
func (c *Client) CreateIssue(ctx context.Context, owner, repo, title, body string) (Issue, error) {
	b, err := jsonBody(map[string]string{"title": title, "body": body})
	if err != nil {
		return Issue{}, err
	}
	var j issueJSON
	if _, err := c.do(ctx, http.MethodPost, issuesPath(owner, repo), b, &j); err != nil {
		return Issue{}, err
	}
	is := j.issue()
	is.Repo = Repo{Owner: owner, Name: repo}
	return is, nil
}

// AddSubIssue makes the issue with id subIssueID a sub-issue of
// owner/repo#parentNumber (POST .../issues/{number}/sub_issues). The child may
// live in another repository.
func (c *Client) AddSubIssue(ctx context.Context, owner, repo string, parentNumber int, subIssueID IssueID) error {
	b, err := jsonBody(map[string]int64{"sub_issue_id": int64(subIssueID)})
	if err != nil {
		return err
	}
	path := fmt.Sprintf("%s/%d/sub_issues", issuesPath(owner, repo), parentNumber)
	_, err = c.do(ctx, http.MethodPost, path, b, nil)
	return err
}

// ListSubIssues lists the sub-issues of owner/repo#parentNumber, following
// pagination.
func (c *Client) ListSubIssues(ctx context.Context, owner, repo string, parentNumber int) ([]Issue, error) {
	params := url.Values{"per_page": {"100"}}
	next := fmt.Sprintf("%s%s/%d/sub_issues?%s", baseURL, issuesPath(owner, repo), parentNumber, params.Encode())
	var issues []Issue
	for page := 0; next != "" && page < maxSearchPages; page++ {
		var items []issueJSON
		hdr, err := c.doURL(ctx, http.MethodGet, next, nil, &items)
		if err != nil {
			return nil, err
		}
		for _, j := range items {
			issues = append(issues, j.issue())
		}
		next = nextLink(hdr)
	}
	return issues, nil
}

// CreateSubIssue creates an issue in child and attaches it to
// parent#parentNumber. The repositories may differ. If the issue is created
// but cannot be attached, the created issue is returned together with the
// error so the caller can retry AddSubIssue.
func (c *Client) CreateSubIssue(ctx context.Context, parent Repo, parentNumber int, child Repo, title, body string) (Issue, error) {
	is, err := c.CreateIssue(ctx, child.Owner, child.Name, title, body)
	if err != nil {
		return Issue{}, err
	}
	if err := c.AddSubIssue(ctx, parent.Owner, parent.Name, parentNumber, IssueID(is.ID)); err != nil {
		return is, fmt.Errorf("issue %s#%d was created but not attached: %w", child, is.Number, err)
	}
	return is, nil
}
