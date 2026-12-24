package github

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
)

const (
	// maxRetryAfter bounds what RetryAfter takes from an answer; GitHub's
	// limits are counted by the hour.
	maxRetryAfter = time.Hour
	// graphQLRetryAfter is the wait after a rate limit of the GraphQL API,
	// whose error does not say when it ends.
	graphQLRetryAfter = 5 * time.Minute
)

// RetryAfter is how long GitHub wants no more requests after it answered with
// err; 0 when it does not say so.
func RetryAfter(err error, now time.Time) time.Duration {
	var ge *api.GraphQLError
	if errors.As(err, &ge) && slices.ContainsFunc(ge.Errors, func(e api.GraphQLErrorItem) bool { return e.Type == "RATE_LIMITED" }) {
		return graphQLRetryAfter
	}
	var he *api.HTTPError
	if !errors.As(err, &he) || (he.StatusCode != http.StatusForbidden && he.StatusCode != http.StatusTooManyRequests) {
		return 0
	}
	var wait time.Duration
	if s, err := strconv.ParseInt(he.Headers.Get("Retry-After"), 10, 32); err == nil {
		wait = time.Duration(s) * time.Second
	} else if he.Headers.Get("X-RateLimit-Remaining") == "0" {
		if at, err := strconv.ParseInt(he.Headers.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			wait = time.Unix(at, 0).Sub(now)
		}
	}
	return min(max(wait, 0), maxRetryAfter)
}
