package github

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"

	"github.com/yagihash/mudi/internal/config"
)

func TestRetryAfter(t *testing.T) {
	now := time.Unix(1000, 0)
	httpErr := func(status int, kv ...string) error {
		h := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			h.Set(kv[i], kv[i+1])
		}
		return fmt.Errorf("list: %w", &api.HTTPError{StatusCode: status, Headers: h})
	}
	for _, c := range []struct {
		name string
		err  error
		want time.Duration
	}{
		{"none", nil, 0},
		{"server error", httpErr(500, "Retry-After", "60"), 0},
		{"forbidden, not a limit", httpErr(403, "X-RateLimit-Remaining", "12", "X-RateLimit-Reset", "1100"), 0},
		{"secondary limit", httpErr(403, "Retry-After", "60"), time.Minute},
		{"primary limit", httpErr(429, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "1100"), 100 * time.Second},
		{"reset is past", httpErr(429, "X-RateLimit-Remaining", "0", "X-RateLimit-Reset", "900"), 0},
		{"far away", httpErr(429, "Retry-After", "999999"), maxRetryAfter},
		{"GraphQL", &api.GraphQLError{Errors: []api.GraphQLErrorItem{{Type: "RATE_LIMITED"}}}, graphQLRetryAfter},
	} {
		if got := RetryAfter(c.err, now); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestARequestThatHangsEnds(t *testing.T) {
	old := requestTimeout
	requestTimeout = 20 * time.Millisecond
	t.Cleanup(func() { requestTimeout = old })
	hang := roundTrip(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	c, err := NewClient(Options{Host: "github.com", AuthToken: "x", Transport: hang})
	if err != nil {
		t.Fatal(err)
	}
	repo := config.Repo{Owner: "o", Name: "r"}
	if _, err := c.ListIssues(context.Background(), repo, "is:open"); err == nil {
		t.Error("a list that hangs gave no error")
	}
	if err := c.post(context.Background(), "repos/o/r/issues", struct{}{}, nil); err == nil {
		t.Error("a write that hangs gave no error")
	}
}
