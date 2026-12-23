package github

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/yagihash/mudi/internal/config"
)

// perPage is the largest page GitHub's REST API serves.
const perPage = 100

// maxPages bounds how many pages one read follows, so a broken Link header
// cannot loop forever.
const maxPages = 100

var nextLink = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

// keyPattern is what a marker key may hold. "--" is left out because it
// cannot sit inside an HTML comment.
var keyPattern = regexp.MustCompile(`^[A-Za-z0-9._:/]+(-[A-Za-z0-9._:/]+)*$`)

// marker is the hidden mark a write carries so that doing it again can be
// told from doing it first. It is an HTML comment, which GitHub does not show.
func marker(key string) (string, error) {
	if !keyPattern.MatchString(key) {
		return "", fmt.Errorf("invalid marker key %q", key)
	}
	return "<!-- mudi:" + key + " -->", nil
}

func (c *Client) post(ctx context.Context, path string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return c.rest.DoWithContext(ctx, "POST", path, bytes.NewReader(b), out)
}

// getPages reads every page of a REST list and calls each with the raw JSON
// array of a page.
func (c *Client) getPages(ctx context.Context, path string, each func(page json.RawMessage) error) error {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	next := fmt.Sprintf("%s%sper_page=%d", path, sep, perPage)
	for i := 0; next != ""; i++ {
		if i >= maxPages {
			return fmt.Errorf("more than %d pages", maxPages)
		}
		resp, err := c.rest.RequestWithContext(ctx, "GET", next, nil)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return err
		}
		if err := each(body); err != nil {
			return err
		}
		next = ""
		if m := nextLink.FindStringSubmatch(resp.Header.Get("Link")); m != nil {
			next = m[1]
		}
	}
	return nil
}

// AddLabels puts labels on issue n of repo. A label already on the issue
// stays, so it can be repeated. The response is checked to list every label
// asked for.
func (c *Client) AddLabels(ctx context.Context, repo config.Repo, n int, labels []string) error {
	if len(labels) == 0 {
		return nil
	}
	var resp []struct {
		Name *string `json:"name"`
	}
	path := fmt.Sprintf("repos/%s/issues/%d/labels", repo, n)
	if err := c.post(ctx, path, map[string]any{"labels": labels}, &resp); err != nil {
		return fmt.Errorf("label issue #%d of %s: %w", n, repo, err)
	}
	// Label names are case-insensitive on GitHub.
	var have []string
	for _, l := range resp {
		if l.Name == nil {
			return fmt.Errorf("label issue #%d of %s: a label in the response has no name", n, repo)
		}
		have = append(have, *l.Name)
	}
	for _, l := range labels {
		if !slices.ContainsFunc(have, func(h string) bool { return strings.EqualFold(h, l) }) {
			return fmt.Errorf("label issue #%d of %s: %q is not on the issue after the request", n, repo, l)
		}
	}
	return nil
}

type commentNode struct {
	Body *string `json:"body"`
	User *struct {
		Login *string `json:"login"`
	} `json:"user"`
}

// login reads the user the token belongs to.
func (c *Client) login(ctx context.Context) (string, error) {
	var me struct {
		Login *string `json:"login"`
	}
	if err := c.rest.DoWithContext(ctx, "GET", "user", nil, &me); err != nil {
		return "", fmt.Errorf("read the user: %w", err)
	}
	if me.Login == nil || *me.Login == "" {
		return "", fmt.Errorf("the user has no login")
	}
	return *me.Login, nil
}

// AddComment writes body as a comment on issue n of repo, with a hidden mark
// made from key at its end. If a comment with the same mark is already
// there, nothing is written. Only a comment by the user running mudi counts:
// anyone else can write the mark too. It reports whether it wrote one.
func (c *Client) AddComment(ctx context.Context, repo config.Repo, n int, key, body string) (bool, error) {
	mark, err := marker(key)
	if err != nil {
		return false, fmt.Errorf("comment on issue #%d of %s: %w", n, repo, err)
	}
	me, err := c.login(ctx)
	if err != nil {
		return false, fmt.Errorf("comment on issue #%d of %s: %w", n, repo, err)
	}
	path := fmt.Sprintf("repos/%s/issues/%d/comments", repo, n)
	found := false
	err = c.getPages(ctx, path, func(page json.RawMessage) error {
		var nodes []commentNode
		if err := json.Unmarshal(page, &nodes); err != nil {
			return fmt.Errorf("bad comment list: %w", err)
		}
		for _, cn := range nodes {
			if cn.Body == nil {
				return fmt.Errorf("a comment has no body")
			}
			if strings.Contains(*cn.Body, mark) && cn.User != nil && cn.User.Login != nil && strings.EqualFold(*cn.User.Login, me) {
				found = true
			}
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("read comments of issue #%d of %s: %w", n, repo, err)
	}
	if found {
		return false, nil
	}
	var resp commentNode
	if err := c.post(ctx, path, map[string]string{"body": strings.TrimRight(body, "\n") + "\n\n" + mark}, &resp); err != nil {
		return false, fmt.Errorf("comment on issue #%d of %s: %w", n, repo, err)
	}
	if resp.Body == nil {
		return false, fmt.Errorf("comment on issue #%d of %s: the response has no body", n, repo)
	}
	return true, nil
}

type issueRef struct {
	ID      *int64  `json:"id"`
	Number  *int    `json:"number"`
	HTMLURL *string `json:"html_url"`
	Body    *string `json:"body"`
}

// ref checks an issue of a REST response and returns its id and URL. A
// missing body is allowed: GitHub sends null for an empty one.
func (n issueRef) ref() (id int64, url string, err error) {
	switch {
	case n.ID == nil || *n.ID <= 0:
		return 0, "", fmt.Errorf("an issue has no id")
	case n.Number == nil || *n.Number <= 0:
		return 0, "", fmt.Errorf("an issue has no number")
	case n.HTMLURL == nil || *n.HTMLURL == "":
		return 0, "", fmt.Errorf("issue #%d has no url", *n.Number)
	}
	return *n.ID, *n.HTMLURL, nil
}

func (n issueRef) hasMark(mark string) bool { return n.Body != nil && strings.Contains(*n.Body, mark) }

// findMarked reads the pages of a REST list of issues and returns the first
// that carries mark and for which accept is true.
func (c *Client) findMarked(ctx context.Context, path, mark string, accept func(issueRef) (bool, error)) (*issueRef, error) {
	var found *issueRef
	err := c.getPages(ctx, path, func(page json.RawMessage) error {
		var nodes []issueRef
		if err := json.Unmarshal(page, &nodes); err != nil {
			return fmt.Errorf("bad issue list: %w", err)
		}
		for _, n := range nodes {
			if found != nil || !n.hasMark(mark) {
				continue
			}
			ok, err := accept(n)
			if err != nil {
				return err
			}
			if ok {
				n := n
				found = &n
			}
		}
		return nil
	})
	return found, err
}

// parentQuery asks for the parent of an issue. The REST issue list does not
// always tell it (parent_issue_url), so the parent is read from GraphQL.
var parentQuery = fmt.Sprintf(`query %s($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    issue(number: $number) { parent { number } }
  }
}`, OpIssueParent)

// isOrphan reports whether issue n of repo is nobody's sub-issue.
func (c *Client) isOrphan(ctx context.Context, repo config.Repo, n issueRef) (bool, error) {
	if n.Number == nil {
		return false, fmt.Errorf("an issue has no number")
	}
	var resp struct {
		Repository *struct {
			Issue *struct {
				Parent *struct{ Number *int }
			}
		}
	}
	vars := map[string]any{"owner": repo.Owner, "name": repo.Name, "number": *n.Number}
	if err := c.gql.DoWithContext(ctx, parentQuery, vars, &resp); err != nil {
		return false, fmt.Errorf("read the parent of issue #%d: %w", *n.Number, err)
	}
	if resp.Repository == nil || resp.Repository.Issue == nil {
		return false, fmt.Errorf("issue #%d: the response has no issue", *n.Number)
	}
	return resp.Repository.Issue.Parent == nil, nil
}

// CreateSubIssue makes sure that issue parent of repo has a sub-issue with
// the hidden mark made from key, and returns its URL. The mark is put at the
// end of body. The issue is made only when none carries the mark, so a
// repeat, even after a failure between the steps, ends with one issue linked
// to the parent:
//
//  1. a sub-issue of parent with the mark is the answer;
//  2. else an open issue by the token's user with the mark that is nobody's
//     sub-issue was created but not linked, so it is linked (one already
//     linked to another parent is skipped, so the link cannot fail with 422
//     again and again);
//  3. else the issue is created, then linked.
//
// The issue is created with the labels and assignees of extra, in the same
// request, so a failure cannot leave it half labelled. An assignee of
// config.Me is the token's user. An issue found in step 1 or 2 is taken as
// it is: it was given them when it was created, and they are not put on
// again (someone may have changed them since).
func (c *Client) CreateSubIssue(ctx context.Context, repo config.Repo, parent int, key, title, body string, extra config.IssueFields) (string, error) {
	issueURL, err := c.createSubIssue(ctx, repo, parent, key, title, body, extra)
	if err != nil {
		return "", fmt.Errorf("sub-issue of issue #%d of %s: %w", parent, repo, err)
	}
	return issueURL, nil
}

func (c *Client) createSubIssue(ctx context.Context, repo config.Repo, parent int, key, title, body string, extra config.IssueFields) (string, error) {
	mark, err := marker(key)
	if err != nil {
		return "", err
	}
	subs, err := c.findMarked(ctx, fmt.Sprintf("repos/%s/issues/%d/sub_issues", repo, parent), mark, func(issueRef) (bool, error) { return true, nil })
	if err != nil {
		return "", fmt.Errorf("read sub-issues: %w", err)
	}
	if subs != nil {
		_, u, err := subs.ref()
		return u, err
	}
	me, err := c.login(ctx)
	if err != nil {
		return "", err
	}
	orphan, err := c.findMarked(ctx, fmt.Sprintf("repos/%s/issues?state=open&creator=%s", repo, url.QueryEscape(me)), mark, func(n issueRef) (bool, error) { return c.isOrphan(ctx, repo, n) })
	if err != nil {
		return "", fmt.Errorf("look for an unlinked issue: %w", err)
	}
	// An orphan found here keeps the labels and assignees it was created
	// with: they are not put on again.
	if orphan == nil {
		if orphan, err = c.postIssue(ctx, repo, me, title, body, mark, extra, "sub_issue_assignees"); err != nil {
			return "", err
		}
	}
	id, issueURL, err := orphan.ref()
	if err != nil {
		return "", err
	}
	if err := c.post(ctx, fmt.Sprintf("repos/%s/issues/%d/sub_issues", repo, parent), map[string]int64{"sub_issue_id": id}, nil); err != nil {
		return "", fmt.Errorf("link %s: %w", issueURL, err)
	}
	return issueURL, nil
}

// postIssue creates an issue of repo with mark at the end of its body and with
// the labels and assignees of extra, in one request. me is the token's user.
// assigneesKey is the config key extra.Assignees came from, for the error.
func (c *Client) postIssue(ctx context.Context, repo config.Repo, me, title, body, mark string, extra config.IssueFields, assigneesKey string) (*issueRef, error) {
	in := map[string]any{"title": title, "body": strings.TrimRight(body, "\n") + "\n\n" + mark}
	if len(extra.Labels) > 0 {
		in["labels"] = extra.Labels
	}
	assignees := resolveAssignees(extra.Assignees, me)
	if len(assignees) > 0 {
		in["assignees"] = assignees
	}
	var made issueRef
	if err := c.post(ctx, fmt.Sprintf("repos/%s/issues", repo), in, &made); err != nil {
		return nil, fmt.Errorf("create the issue: %w", explainCreateError(err, assignees, assigneesKey))
	}
	return &made, nil
}

// CreatedEarlierError is returned by CreateIssue when the draft was already
// made into an issue, with another text than the one given now.
type CreatedEarlierError struct {
	Number int
	URL    string
}

func (e *CreatedEarlierError) Error() string {
	return fmt.Sprintf("issue #%d was already created from an earlier version of this draft: %s", e.Number, e.URL)
}

// CreateIssue makes sure that repo has the issue of the draft draftID, and
// returns its number. The issue carries a hidden mark with the draft's id and
// a hash of its text. When an issue by the token's user has the mark of this
// draft already (its creation succeeded but the answer was lost), none is
// created: it is the answer when it was made from the same text, and a
// *CreatedEarlierError when not. A closed one counts too. since is when the
// draft was begun: no issue of it is older, so only issues updated after that
// are read.
//
// Like a sub-issue, the issue gets the labels and assignees of extra in the
// request that creates it.
func (c *Client) CreateIssue(ctx context.Context, repo config.Repo, draftID string, since time.Time, title, body string, extra config.IssueFields) (int, error) {
	n, err := c.createIssue(ctx, repo, draftID, since, title, body, extra)
	if err != nil {
		return 0, fmt.Errorf("new issue in %s: %w", repo, err)
	}
	return n, nil
}

func (c *Client) createIssue(ctx context.Context, repo config.Repo, draftID string, since time.Time, title, body string, extra config.IssueFields) (int, error) {
	text := sha256.Sum256([]byte(strconv.Itoa(len(title)) + ":" + title + body))
	draft := "draft:" + draftID + ":"
	mark, err := marker(draft + hex.EncodeToString(text[:16]))
	if err != nil {
		return 0, err
	}
	me, err := c.login(ctx)
	if err != nil {
		return 0, err
	}
	// A day of room for a clock that differs from GitHub's.
	after := since.Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	path := fmt.Sprintf("repos/%s/issues?state=all&creator=%s&since=%s", repo, url.QueryEscape(me), url.QueryEscape(after))
	is, err := c.findMarked(ctx, path, "<!-- mudi:"+draft, func(issueRef) (bool, error) { return true, nil })
	if err != nil {
		return 0, fmt.Errorf("look for the issue: %w", err)
	}
	found := is != nil
	if !found {
		if is, err = c.postIssue(ctx, repo, me, title, body, mark, extra, "issue_assignees"); err != nil {
			return 0, err
		}
	}
	_, issueURL, err := is.ref()
	if err != nil {
		return 0, err
	}
	if found && !is.hasMark(mark) {
		return 0, &CreatedEarlierError{Number: *is.Number, URL: issueURL}
	}
	return *is.Number, nil
}

// resolveAssignees puts me in place of config.Me and drops a name already
// listed (without case, as GitHub compares logins), which "@me" next to the
// user's own login would give.
func resolveAssignees(names []string, me string) []string {
	var out []string
	for _, n := range names {
		if n == config.Me {
			n = me
		}
		if !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, n) }) {
			out = append(out, n)
		}
	}
	return out
}

// explainCreateError adds a hint to a 422 from creating an issue with
// assignees: GitHub answers so, naming the assignees field, when one of them
// cannot be assigned in the repository (no such user, or no access to it).
// key is the config key that lists them.
func explainCreateError(err error, assignees []string, key string) error {
	var he *api.HTTPError
	if len(assignees) == 0 || !errors.As(err, &he) || he.StatusCode != 422 {
		return err
	}
	// A 422 that names another field is not about the assignees.
	if len(he.Errors) > 0 && !slices.ContainsFunc(he.Errors, func(e api.HTTPErrorItem) bool { return e.Field == "assignees" }) {
		return err
	}
	return fmt.Errorf("%w (the issue was to be assigned to %s: check that each can be assigned in the repository, or change %s in config.toml)", err, strings.Join(assignees, ", "), key)
}
