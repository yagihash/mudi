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

// What Read serves is a list of what a claude that drafts an issue reads:
// the code of a repository, its history, its issues and pull requests, the
// runs of its workflows, and searches. It is a list of what is allowed, not of
// what is refused: a repository's REST API also serves its settings, the logs
// and artifacts of its runs, its webhooks and deploy keys, and its security
// alerts (a secret-scanning alert holds the secret it found), and GitHub adds
// to that. The claude that calls Read has read text nobody checked, so a path
// it asks for may be one that text told it to ask for.

// repoFamilies are the first parts of a path under repos/OWNER/NAME below
// which everything is served.
var repoFamilies = []string{
	"contents", "readme", "commits", "compare", "issues", "pulls", "releases", "labels", "milestones",
}

// repoExact are the paths under repos/OWNER/NAME that are served as they are,
// and nothing below them, with the parts of git/, actions/ and check-runs/
// that are served. Of actions/ that is the workflows, the runs and their
// jobs: not the logs, the artifacts, the caches, the secrets, the variables
// or the runners.
var repoExact = regexp.MustCompile(`^(tags|languages|topics|license|contributors` +
	`|git/(trees|blobs|commits|tags|refs|ref|matching-refs)/.+` +
	`|actions/workflows(/[^/]+(/runs)?)?` +
	`|actions/runs(/[0-9]+(/jobs|/attempts/[0-9]+(/jobs)?)?)?` +
	`|actions/jobs/[0-9]+` +
	`|check-runs/[0-9]+(/annotations)?)$`)

// searches are the searches that are served.
var searches = []string{"repositories", "code", "issues", "commits"}

// readablePaths says what Read serves; it is the text of the error for any
// other path, which the claude that asked reads.
const readablePaths = "path must be one of: repos/OWNER/NAME; under it contents/, readme, git/{trees,blobs,commits,tags,refs,ref,matching-refs}/, commits, compare/, branches, tags, issues, pulls, releases, labels, milestones, languages, topics, license, contributors, actions/workflows, actions/runs (and their jobs; no logs or artifacts), actions/jobs/ID, check-runs/ID; search/{repositories,code,issues,commits}; user/repos, orgs/NAME/repos, users/NAME/repos"

// readable reports whether Read serves path, which has no dot segments.
func readable(path string) bool {
	parts := strings.Split(path, "/")
	switch parts[0] {
	case "search":
		return len(parts) == 2 && slices.Contains(searches, parts[1])
	case "user":
		return path == "user/repos"
	case "orgs", "users":
		return len(parts) == 3 && parts[1] != "" && parts[2] == "repos"
	case "repos":
	default:
		return false
	}
	if len(parts) < 3 || parts[1] == "" || parts[2] == "" {
		return false
	}
	rest := parts[3:]
	switch {
	case len(rest) == 0, len(rest) == 1 && rest[0] == "":
		return true // the repository itself
	case slices.Contains(repoFamilies, rest[0]):
		return true
	case rest[0] == "branches":
		// A branch, whose name may have slashes, but not the rules that
		// protect it. (A branch named ".../protection" is not served either.)
		return len(rest) < 3 || !slices.Contains(rest[2:], "protection")
	}
	return repoExact.MatchString(strings.Join(rest, "/"))
}

// maxRead bounds how much of one response is read.
const maxRead = 5 << 20

// Read sends a GET request for path, a path of GitHub's REST API with its
// query ("repos/o/r/contents/go.mod?ref=main"), and returns the text of the
// answer. A file under contents/ comes as it is; JSON comes without the
// fields that only repeat it as API URLs. It is what a claude that may only
// read gets GitHub through, so path is not trusted: it can not name another
// host or leave the paths readable allows.
func (c *Client) Read(ctx context.Context, path string) (string, error) {
	u, err := url.Parse(strings.TrimPrefix(path, "/"))
	if err != nil {
		return "", fmt.Errorf("bad path: %w", err)
	}
	// An encoded "/" is refused: the path is judged with it read as a
	// separator, and GitHub must not read it another way.
	if u.Scheme != "" || u.Host != "" || u.User != nil || u.Fragment != "" || strings.ContainsAny(u.Path, "\\?#") ||
		strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") ||
		slices.Contains(strings.Split(u.Path, "/"), "..") || slices.Contains(strings.Split(u.Path, "/"), ".") || !readable(u.Path) {
		return "", errors.New(readablePaths)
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
