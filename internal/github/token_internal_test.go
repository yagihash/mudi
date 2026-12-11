package github

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yagihash/mudi/internal/github/githubtest"
)

// A request whose body cannot be made again (GetBody is nil) that gets a 401
// is not sent a second time, and the 401 is returned as it is.
func TestToken401WithoutRebuildableBodyIsNotRetried(t *testing.T) {
	fake := githubtest.New(t, "o/r")
	fake.AcceptOnlyToken("new")
	reads := 0
	read := func(string) (string, string) {
		reads++
		if reads == 1 {
			return "old", "keyring"
		}
		return "new", "keyring"
	}
	tt, err := newTokenTransport("github.com", read, time.Now, fake.Transport())
	if err != nil {
		t.Fatal(err)
	}

	// A reader that is not a bytes.Reader and the like: NewRequest sets no GetBody.
	body := io.NopCloser(strings.NewReader(`{"labels":["x"]}`))
	req, err := http.NewRequest("POST", "https://api.github.com/repos/o/r/issues/1/labels", body)
	if err != nil {
		t.Fatal(err)
	}
	if req.GetBody != nil {
		t.Fatal("test setup: GetBody is set")
	}
	req.Header.Set("Authorization", "token "+placeholderToken)

	resp, err := tt.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
	if got := len(fake.Authorizations()); got != 1 {
		t.Fatalf("fake got %d requests, want 1 (no retry)", got)
	}
	if reads != 1 {
		t.Fatalf("read %d times, want 1", reads)
	}
}
