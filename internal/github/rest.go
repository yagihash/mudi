package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"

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
	next := fmt.Sprintf("%s?per_page=%d", path, perPage)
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
	have := map[string]bool{}
	for _, l := range resp {
		if l.Name == nil {
			return fmt.Errorf("label issue #%d of %s: a label in the response has no name", n, repo)
		}
		have[*l.Name] = true
	}
	for _, l := range labels {
		if !have[l] {
			return fmt.Errorf("label issue #%d of %s: %q is not on the issue after the request", n, repo, l)
		}
	}
	return nil
}

type commentNode struct {
	Body *string `json:"body"`
}

// AddComment writes body as a comment on issue n of repo, with a hidden mark
// made from key at its end. If a comment with the same mark is already
// there, nothing is written. It reports whether it wrote one.
func (c *Client) AddComment(ctx context.Context, repo config.Repo, n int, key, body string) (bool, error) {
	mark, err := marker(key)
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
			if strings.Contains(*cn.Body, mark) {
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
