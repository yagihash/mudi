package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/cli/go-gh/v2/pkg/api"
)

// readable is the REST paths Read serves: repositories and what is in them,
// search, and the lists of repositories.
var readable = regexp.MustCompile(`^(repos/[^/]+/[^/]+(/.*)?|search/[a-z]+|user/repos|(orgs|users)/[^/]+/repos)$`)

// maxRead bounds how much of one response is read.
const maxRead = 5 << 20

// Read sends a GET request for path, a path of GitHub's REST API with its
// query ("repos/o/r/contents/go.mod?ref=main"), and returns the text of the
// answer. A file under contents/ comes as it is; JSON comes without the
// fields that only repeat it as API URLs. It is what a claude that may only
// read gets GitHub through, so path is not trusted: it can not name another
// host or leave the paths in readable.
func (c *Client) Read(ctx context.Context, path string) (string, error) {
	u, err := url.Parse(strings.TrimPrefix(path, "/"))
	if err != nil {
		return "", fmt.Errorf("bad path: %w", err)
	}
	if u.Scheme != "" || u.Host != "" || u.User != nil || u.Fragment != "" || strings.ContainsAny(u.Path, "\\?#") ||
		slices.Contains(strings.Split(u.Path, "/"), "..") || slices.Contains(strings.Split(u.Path, "/"), ".") || !readable.MatchString(u.Path) {
		return "", errors.New("path must be a REST path under repos/OWNER/NAME, search/, user/repos, orgs/NAME/repos or users/NAME/repos")
	}
	client := c.rest
	switch parts := strings.Split(u.Path, "/"); {
	case u.Path == "search/code":
		client = c.match // with the lines that matched
	case len(parts) > 3 && parts[0] == "repos" && (parts[3] == "contents" || parts[3] == "readme"):
		client = c.raw // the file, not its base64
	}
	return read(ctx, client, u.String())
}

func read(ctx context.Context, client *api.RESTClient, path string) (string, error) {
	resp, err := client.RequestWithContext(ctx, "GET", path, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRead+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxRead {
		return "", fmt.Errorf("the answer is larger than %d bytes", maxRead)
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", errors.New("the answer is not text")
	}
	if ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); ct != "application/json" {
		return string(data), nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", fmt.Errorf("bad answer: %w", err)
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(slim(v)); err != nil {
		return "", err
	}
	return out.String(), nil
}

// slim drops from a JSON value what says nothing to a reader: nulls, ids of
// GraphQL and the URLs of the API (html_url stays).
func slim(v any) any {
	switch v := v.(type) {
	case []any:
		for i := range v {
			v[i] = slim(v[i])
		}
	case map[string]any:
		for k, e := range v {
			if e == nil || k == "node_id" || k == "_links" || k == "url" || k == "reactions" || (strings.HasSuffix(k, "_url") && k != "html_url") {
				delete(v, k)
				continue
			}
			v[k] = slim(e)
		}
	}
	return v
}
