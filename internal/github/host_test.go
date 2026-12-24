package github_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
	"github.com/yagihash/mudi/internal/state"
)

// hostLog notes the host of each request on its way to the fake GitHub, which
// answers whatever the host is.
type hostLog struct {
	next http.RoundTripper
	mu   sync.Mutex
	seen []string
}

func (h *hostLog) RoundTrip(req *http.Request) (*http.Response, error) {
	h.mu.Lock()
	h.seen = append(h.seen, req.URL.Host)
	h.mu.Unlock()
	return h.next.RoundTrip(req)
}

func (h *hostLog) hosts() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.seen)
}

// gh's default host can be another GitHub than github.com: GH_HOST, or the
// one host gh is logged in to. The management repository is on github.com all
// the same, so that is the host asked, with the token for it.
func TestClientAsksGitHubComWhateverGHsDefaultHostIs(t *testing.T) {
	t.Setenv("GH_HOST", "ghe.example.com")
	t.Setenv("GH_ENTERPRISE_TOKEN", "token-of-the-other-host")
	t.Setenv("GH_TOKEN", "token-of-github-com")
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, Status: "Todo"})
	log := &hostLog{next: fake.Transport()}
	c, err := github.NewClient(github.Options{Transport: log})
	if err != nil {
		t.Fatal(err)
	}
	// One write through each API: GraphQL, then REST.
	if err := c.SetIssueStatus(context.Background(), repo, 1, state.StatusInProgress); err != nil {
		t.Error(err)
	}
	if err := c.AddLabels(context.Background(), repo, 1, []string{"mudi"}); err != nil {
		t.Error(err)
	}
	hosts := log.hosts()
	if len(hosts) == 0 || slices.ContainsFunc(hosts, func(h string) bool { return h != "api.github.com" }) {
		t.Errorf("requests went to %q, want every one to api.github.com", hosts)
	}
	if auths := fake.Authorizations(); slices.ContainsFunc(auths, func(a string) bool { return a != "token token-of-github-com" }) {
		t.Errorf("Authorization headers = %q, want the token for github.com on each", auths)
	}
}

// Without a token for github.com no client is made, and the error names
// github.com, not gh's default host.
func TestNewClientWithoutTokenNamesGitHubCom(t *testing.T) {
	t.Setenv("GH_HOST", "ghe.example.com")
	var asked []string
	_, err := github.NewClient(github.Options{Tokens: func(host string) (string, string) {
		asked = append(asked, host)
		return "", "default"
	}})
	if err == nil || !strings.Contains(err.Error(), "github.com") {
		t.Errorf("err = %v, want one that names github.com", err)
	}
	if !slices.Equal(asked, []string{"github.com"}) {
		t.Errorf("the token was asked for %q, want github.com once", asked)
	}
}
