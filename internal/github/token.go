package github

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// TokenReader reads the token for host and says where it came from: what
// auth.TokenForHost returns. It is "" when there is none.
type TokenReader func(host string) (token, source string)

// TokenMaxAge is how long a token read from gh is used before it is read
// again. gh renews its token on its own (it lives about 8 hours), and
// asking gh for it starts a process, so this is not done for each request.
const TokenMaxAge = 10 * time.Minute

// placeholderToken makes go-gh add an Authorization header to the requests it
// means to authenticate; tokenTransport replaces its value. It is not a secret.
const placeholderToken = "mudi-placeholder"

// origin says whether a token can be read again. It is decided once, where
// the token is read; the rest of the code looks only at this.
type origin int

const (
	// fromGH is a token that gh keeps (its config, the keyring); gh renews it,
	// so it is read again.
	fromGH origin = iota
	// fromEnv is a token from an environment variable (GH_TOKEN and the
	// like); nobody renews it, so it is never read again.
	fromEnv
)

// readToken reads the token and turns go-gh's source, which is the name of
// the environment variable for such a token, into an origin.
func readToken(read TokenReader, host string) (string, origin) {
	token, source := read(host)
	if strings.HasSuffix(source, "_TOKEN") {
		return token, fromEnv
	}
	return token, fromGH
}

// tokenTransport puts the current token on each request. It reads the token
// again when the one it has is TokenMaxAge old, and when GitHub answers 401
// (then the request is sent once more, if the token is another one). A token from the environment is never
// read again. This is the one place that decides when a token is read; it is
// safe to use from many goroutines. At most one read runs at a time, and no
// lock is held during it. A token is never put in an error.
type tokenTransport struct {
	host string
	read TokenReader
	now  func() time.Time
	next http.RoundTripper

	mu       sync.Mutex
	token    string
	origin   origin
	readAt   time.Time
	inflight chan struct{} // closed when the read in progress ends; nil if none
}

// newTokenTransport reads the token once, so that a missing login is found
// when the client is made.
func newTokenTransport(host string, read TokenReader, now func() time.Time, next http.RoundTripper) (*tokenTransport, error) {
	t := &tokenTransport{host: host, read: read, now: now, next: next}
	if t.reload("") == "" {
		return nil, fmt.Errorf("authentication token not found for host %s", host)
	}
	return t, nil
}

// reload reads the token again, unless another request has done it since stale
// was used. It returns the token to use, "" when there is none. When a read is
// already running it waits for that one instead of starting another.
func (t *tokenTransport) reload(stale string) string {
	t.mu.Lock()
	if stale != "" && t.token != stale {
		defer t.mu.Unlock()
		return t.token
	}
	if wait := t.inflight; wait != nil {
		t.mu.Unlock()
		<-wait
		t.mu.Lock()
		defer t.mu.Unlock()
		return t.token
	}
	done := make(chan struct{})
	t.inflight = done
	t.mu.Unlock()

	tok, org := readToken(t.read, t.host) // may start gh; no lock held

	t.mu.Lock()
	defer t.mu.Unlock()
	// A read that found none keeps the token there is, and counts as a read:
	// gh is not asked again for each request.
	t.readAt = t.now()
	if tok != "" {
		t.token, t.origin = tok, org
	}
	t.inflight = nil
	close(done)
	return t.token
}

func (t *tokenTransport) current() string {
	t.mu.Lock()
	stale := t.token != "" && t.origin == fromGH && t.now().Sub(t.readAt) >= TokenMaxAge
	tok := t.token
	t.mu.Unlock()
	if stale {
		return t.reload(tok)
	}
	return tok
}

func (t *tokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// go-gh adds Authorization only to the hosts the token may go to; the
	// others are left without.
	if req.Header.Get("Authorization") == "" {
		return t.next.RoundTrip(req)
	}
	used := t.current()
	resp, err := t.send(req, used)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}
	t.mu.Lock()
	env := t.origin == fromEnv
	t.mu.Unlock()
	if env {
		return resp, nil
	}
	// The request can be sent again only when its body can be made again.
	retry, ok := cloneForRetry(req)
	if !ok {
		return resp, nil
	}
	fresh := t.reload(used)
	if fresh == "" || fresh == used {
		return resp, nil
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return t.send(retry, fresh)
}

// send sends req with token. req itself is not changed.
func (t *tokenTransport) send(req *http.Request, token string) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Header.Set("Authorization", "token "+token)
	return t.next.RoundTrip(r)
}

// cloneForRetry makes the request for the second try, with a fresh body.
func cloneForRetry(req *http.Request) (*http.Request, bool) {
	r := req.Clone(req.Context())
	if req.Body == nil || req.Body == http.NoBody {
		return r, true
	}
	if req.GetBody == nil {
		return nil, false
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, false
	}
	r.Body = body
	return r, true
}
