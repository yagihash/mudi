package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/yagihash/mudi/internal/config"
)

// Changed reports whether any issue of repo was updated since the read that
// gave etag, and returns the ETag to ask with next time. An empty etag asks
// for the first one, and counts as changed.
//
// It reads the most recently updated issue of the repository, pull requests
// included, with a conditional request. Every change of an issue (its title,
// body, state, labels, assignees, comments, sub-issues) makes it the most
// recently updated one with a new time, so the answer changes. When nothing
// changed GitHub answers 304 Not Modified, which it does not count against
// the rate limit, unlike the GraphQL queries of ListIssues. A change costs
// one request of the REST limit.
//
// It does not see what is not an update of an issue of repo: above all the
// state of a pull request in another repository. Whoever skips a read on its
// word must still read from time to time.
func (c *Client) Changed(ctx context.Context, repo config.Repo, etag string) (next string, changed bool, err error) {
	opts := c.opts
	if etag != "" {
		// go-gh sets headers for a client, not for a request.
		opts.Headers = map[string]string{"If-None-Match": etag}
	}
	rest, err := api.NewRESTClient(opts)
	if err != nil {
		return etag, true, err
	}
	path := fmt.Sprintf("repos/%s/%s/issues?state=all&sort=updated&direction=desc&per_page=1", repo.Owner, repo.Name)
	resp, err := rest.RequestWithContext(ctx, "GET", path, nil)
	var he *api.HTTPError
	if errors.As(err, &he) && he.StatusCode == http.StatusNotModified && etag != "" {
		return etag, false, nil
	}
	if err != nil {
		return etag, true, fmt.Errorf("watch the issues of %s: %w", repo, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return resp.Header.Get("ETag"), true, nil
}
