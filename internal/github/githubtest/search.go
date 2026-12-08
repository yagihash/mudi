package githubtest

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// query is the supported subset of GitHub's issue search syntax.
type query struct {
	issuesOnly bool
	prsOnly    bool
	state      string // "", "open" or "closed"
	labels     []string
	notLabels  []string
	repos      []string // "owner/name"
	owners     []string // user: and org:
}

// parseQuery parses the qualifiers mudi uses: is:issue, is:pr, is:open,
// is:closed, label:X, -label:X, repo:o/r, user:X and org:X. Anything else
// (including free text) is an error, so tests fail instead of the fake
// silently ignoring a qualifier it does not implement.
func parseQuery(q string) (query, error) {
	var out query
	for _, tok := range splitTokens(q) {
		neg := strings.HasPrefix(tok, "-")
		key, val, ok := strings.Cut(strings.TrimPrefix(tok, "-"), ":")
		if !ok || val == "" {
			return out, fmt.Errorf("unsupported search term %q", tok)
		}
		val = strings.Trim(val, `"`)
		switch {
		case !neg && key == "is" && val == "issue":
			out.issuesOnly = true
		case !neg && key == "is" && val == "pr":
			out.prsOnly = true
		case !neg && key == "is" && (val == "open" || val == "closed"):
			out.state = val
		case !neg && key == "label":
			out.labels = append(out.labels, val)
		case neg && key == "label":
			out.notLabels = append(out.notLabels, val)
		case !neg && key == "repo":
			out.repos = append(out.repos, val)
		case !neg && (key == "user" || key == "org"):
			out.owners = append(out.owners, val)
		default:
			return out, fmt.Errorf("unsupported search qualifier %q", tok)
		}
	}
	if out.issuesOnly && out.prsOnly {
		return out, fmt.Errorf("is:issue and is:pr together match nothing")
	}
	return out, nil
}

// splitTokens splits on white space (as strings.Fields does), keeping quoted
// values such as label:"needs human" together.
func splitTokens(q string) []string {
	var toks []string
	var cur strings.Builder
	inQuote := false
	for _, r := range q {
		switch {
		case r == '"':
			inQuote = !inQuote
			cur.WriteRune(r)
		case unicode.IsSpace(r) && !inQuote:
			if cur.Len() > 0 {
				toks = append(toks, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		toks = append(toks, cur.String())
	}
	return toks
}

func (q query) matches(owner, name string, is *Issue) bool {
	if q.issuesOnly && is.PullRequest {
		return false
	}
	if q.prsOnly && !is.PullRequest {
		return false
	}
	if q.state != "" && is.State != q.state {
		return false
	}
	for _, l := range q.labels {
		if !slices.Contains(is.Labels, l) {
			return false
		}
	}
	for _, l := range q.notLabels {
		if slices.Contains(is.Labels, l) {
			return false
		}
	}
	if len(q.repos) > 0 && !slices.Contains(q.repos, owner+"/"+name) {
		return false
	}
	if len(q.owners) > 0 && !slices.Contains(q.owners, owner) {
		return false
	}
	return true
}

// maxSearchResults is how many results GitHub's search serves.
const maxSearchResults = 1000

// search handles GET /search/issues. Results are ordered by repository and
// number. Paging follows GitHub: per_page (default 30, max 100), page, and a
// Link header with rel="next".
func (f *Fake) search(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	q, err := parseQuery(params.Get("q"))
	if err != nil {
		f.t.Errorf("githubtest: search %q: %v", params.Get("q"), err)
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	perPage := atoiDefault(params.Get("per_page"), 30)
	perPage = min(max(perPage, 1), 100)
	page := max(atoiDefault(params.Get("page"), 1), 1)

	f.mu.Lock()
	var matched []issueResponse
	keys := make([]string, 0, len(f.repos))
	for k := range f.repos {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		rs := f.repos[k]
		numbers := make([]int, 0, len(rs.issues))
		for n := range rs.issues {
			numbers = append(numbers, n)
		}
		sort.Ints(numbers)
		for _, n := range numbers {
			if is := rs.issues[n]; q.matches(rs.owner, rs.name, is) {
				matched = append(matched, issueJSON(rs.owner, rs.name, *is))
			}
		}
	}
	f.mu.Unlock()

	// Like GitHub, report all matches but serve only the first 1000.
	total := len(matched)
	matched = matched[:min(total, maxSearchResults)]
	start := min((page-1)*perPage, len(matched))
	end := min(start+perPage, len(matched))
	if end < len(matched) {
		next := url.Values{"q": {params.Get("q")}, "per_page": {strconv.Itoa(perPage)}, "page": {strconv.Itoa(page + 1)}}
		w.Header().Set("Link", fmt.Sprintf(`<https://%s/search/issues?%s>; rel="next"`, host, next.Encode()))
	}
	items := matched[start:end]
	if items == nil {
		items = []issueResponse{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total_count":        total,
		"incomplete_results": false,
		"items":              items,
	})
}

func atoiDefault(s string, def int) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}
