package github_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/github/githubtest"
)

// reader is a token reader that counts its calls and can be changed.
type reader struct {
	mu     sync.Mutex
	token  string
	source string
	calls  int
}

func (r *reader) read(string) (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	return r.token, r.source
}

func (r *reader) set(token string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.token = token
}

func (r *reader) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func refreshing(t *testing.T, fake *githubtest.Server, r *reader, c *clock) *github.Client {
	t.Helper()
	cl, err := github.NewClient(github.Options{Host: "github.com", Tokens: r.read, Now: c.now, Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}
	return cl
}

func mustList(t *testing.T, cl *github.Client) {
	t.Helper()
	if _, err := cl.ListIssues(context.Background(), repo, "is:open"); err != nil {
		t.Fatal(err)
	}
}

func last(a []string) string { return a[len(a)-1] }

func TestTokenReadAgainAfterMaxAge(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	r := &reader{token: "old", source: "keyring"}
	c := &clock{t: time.Unix(1000, 0)}
	cl := refreshing(t, fake, r, c)
	list := func() { t.Helper(); mustList(t, cl) }

	list()
	list()
	if r.count() != 1 {
		t.Fatalf("read %d times before the age passed, want 1", r.count())
	}
	c.advance(github.TokenMaxAge - time.Second)
	list()
	if r.count() != 1 {
		t.Fatalf("read %d times just before the age, want 1", r.count())
	}
	r.set("new")
	c.advance(time.Second)
	list()
	list()
	if r.count() != 2 {
		t.Fatalf("read %d times after the age passed, want 2", r.count())
	}
	if got := last(fake.Authorizations()); got != "token new" {
		t.Fatalf("last Authorization = %q, want the new token", got)
	}
}

func TestTokenReadAgainOn401AndRetriedOnce(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.AcceptOnlyToken("new")
	r := &reader{token: "old", source: "keyring"}
	cl := refreshing(t, fake, r, &clock{t: time.Unix(1000, 0)})
	r.set("new")

	mustList(t, cl)
	if r.count() != 2 {
		t.Fatalf("read %d times, want 2 (start and the 401)", r.count())
	}
	got := fake.Authorizations()
	if len(got) != 2 || got[0] != "token old" || got[1] != "token new" {
		t.Fatalf("Authorizations = %q, want old then new", got)
	}
}

func TestTokenRetriedOnceOnlyWhen401Stays(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.AcceptOnlyToken("never")
	r := &reader{token: "old-secret", source: "keyring"}
	cl := refreshing(t, fake, r, &clock{t: time.Unix(1000, 0)})
	r.set("newer-secret")

	_, err := cl.ListIssues(context.Background(), repo, "is:open")
	if err == nil {
		t.Fatal("want an error")
	}
	if r.count() != 2 || len(fake.Authorizations()) != 2 {
		t.Fatalf("reads = %d, requests = %d, want 2 and 2", r.count(), len(fake.Authorizations()))
	}
	for _, secret := range []string{"old-secret", "newer-secret"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error %q has the token", err)
		}
	}
}

func TestTokenRetriedWriteKeepsItsBody(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.SetIssues(githubtest.Issue{Number: 1, Title: "t"})
	fake.AcceptOnlyToken("new")
	r := &reader{token: "old", source: "keyring"}
	cl := refreshing(t, fake, r, &clock{t: time.Unix(1000, 0)})
	r.set("new")

	if err := cl.AddLabels(context.Background(), repo, 1, []string{"mudi:done"}); err != nil {
		t.Fatal(err)
	}
	if got := fake.Labels(1); len(got) != 1 || got[0] != "mudi:done" {
		t.Fatal("the retried write lost its body")
	}
}

func TestTokenFromEnvIsNotReadAgain(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.AcceptOnlyToken("other")
	r := &reader{token: "env-secret", source: "GH_TOKEN"}
	c := &clock{t: time.Unix(1000, 0)}
	cl := refreshing(t, fake, r, c)

	c.advance(24 * time.Hour)
	_, err := cl.ListIssues(context.Background(), repo, "is:open")
	if err == nil {
		t.Fatal("want an error")
	}
	if r.count() != 1 || len(fake.Authorizations()) != 1 {
		t.Fatalf("reads = %d, requests = %d, want 1 and 1", r.count(), len(fake.Authorizations()))
	}
	if strings.Contains(err.Error(), "env-secret") {
		t.Fatalf("error %q has the token", err)
	}
}

func TestTokenConcurrentRequestsReadOnce(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.AcceptOnlyToken("new")
	started := make(chan struct{})
	release := make(chan struct{})
	var mu sync.Mutex
	calls := 0
	read := func(string) (string, string) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			return "old", "keyring"
		}
		close(started)
		<-release // the read in progress is held until all requests are in
		return "new", "keyring"
	}
	cl, err := github.NewClient(github.Options{Host: "github.com", Tokens: read, Transport: fake.Transport()})
	if err != nil {
		t.Fatal(err)
	}

	const n = 8
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			mustList(t, cl)
		}()
	}
	<-started
	close(release)
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if calls != 2 {
		t.Fatalf("read %d times, want 2 (start and one for all the 401s)", calls)
	}
}

func TestNewClientWithoutToken(t *testing.T) {
	r := &reader{}
	_, err := github.NewClient(github.Options{Host: "github.com", Tokens: r.read})
	if err == nil {
		t.Fatal("want an error when gh has no login")
	}
}

// gh gives the same token: GitHub refused it already, so it is not sent again.
func TestARefusedTokenIsNotSentTwice(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.AcceptOnlyToken("never")
	r := &reader{token: "old", source: "keyring"}
	cl := refreshing(t, fake, r, &clock{t: time.Unix(1000, 0)})
	if _, err := cl.ListIssues(context.Background(), repo, "is:open"); err == nil {
		t.Fatal("want an error")
	}
	if n := len(fake.Authorizations()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

// A gh that gives no token for a moment is asked again after TokenMaxAge, not
// for each request; the token there is goes on being used.
func TestAnEmptyReadKeepsTheTokenAndCountsAsARead(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	r := &reader{token: "tok", source: "keyring"}
	c := &clock{t: time.Unix(1000, 0)}
	cl := refreshing(t, fake, r, c)
	r.set("")
	c.advance(github.TokenMaxAge)
	for range 3 {
		mustList(t, cl)
	}
	if r.count() != 2 || last(fake.Authorizations()) != "token tok" {
		t.Errorf("read %d times, want 2; last = %q", r.count(), last(fake.Authorizations()))
	}
}
