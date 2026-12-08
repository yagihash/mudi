package githubtest

import "testing"

func TestParseQuery(t *testing.T) {
	q, err := parseQuery(`is:issue is:open -label:needs_human label:"a b" repo:o/r user:u org:g`)
	if err != nil {
		t.Fatal(err)
	}
	if !q.issuesOnly || q.state != "open" || len(q.notLabels) != 1 || q.labels[0] != "a b" ||
		q.repos[0] != "o/r" || len(q.owners) != 2 {
		t.Errorf("unexpected query %+v", q)
	}
}

func TestParseQueryRejectsUnsupported(t *testing.T) {
	for _, s := range []string{"is:issue assignee:me", "free text", "-repo:o/r", "-is:open", "label:", "is:merged"} {
		if _, err := parseQuery(s); err == nil {
			t.Errorf("parseQuery(%q) succeeded, want error", s)
		}
	}
}

func TestSplitTokensMatchesFieldsOutsideQuotes(t *testing.T) {
	in := "is:open\t-label:x\nrepo:o/r user:u　org:g  label:\"a  b\""
	got := splitTokens(in)
	want := []string{"is:open", "-label:x", "repo:o/r", "user:u", "org:g", `label:"a  b"`}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("token %d = %q, want %q", i, got[i], want[i])
		}
	}
}
