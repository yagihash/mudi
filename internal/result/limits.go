package result

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// The sizes GitHub takes of the texts mudi writes from a result: the comment
// of a done becomes a comment on the issue, and each proposed sub-issue an
// issue. GitHub's API reference gives no sizes. The numbers are the ones in
// the 422 it answers to a longer text: "body is too long (maximum is 65536
// characters)" and "title is too long (maximum is 256 characters)". It answers
// so every time the same text is sent.
//
// GitHub counts characters (code points), not bytes. For a comment the limit
// is also reported as 262,144 bytes. 65,536 characters are never more than
// that (a character is four bytes at most), so a comment that passes here is
// taken under either rule.
const (
	maxGitHubBody = 65536
	// MaxSubIssueTitle is the longest title a proposed sub-issue may have.
	MaxSubIssueTitle = 256
)

// mudi ends a text it writes with a blank line and its hidden mark
// (github.AddComment, github.CreateSubIssue): "\n\n<!-- mudi:KEY -->". KEY is
// what runner.markKey makes: the kind of the write ("done" for the comment,
// "sub" for a sub-issue), a colon and 32 hex digits. That much of GitHub's
// limit is not Claude's.
//
// The mark is made in other packages, so these numbers repeat what they do. A
// test of the runner writes texts of exactly these sizes through the real
// client to a fake GitHub that has GitHub's limits: it fails when the mark
// changes its size.
const (
	markChars = len("\n\n<!-- mudi:") + len(":") + 32 + len(" -->")
	// MaxComment is the longest comment a done may have.
	MaxComment = maxGitHubBody - markChars - len("done")
	// MaxSubIssueBody is the longest body a proposed sub-issue may have.
	MaxSubIssueBody = maxGitHubBody - markChars - len("sub")
	// MaxDraftBody is the longest body a draft may have. Its mark has the id
	// of the draft (crypto/rand.Text, 26 characters) and one more colon.
	MaxDraftBody = maxGitHubBody - markChars - len("draft") - 26 - len(":")
)

// fits returns an error when a text of res is longer than GitHub takes. A
// question has no limit: it is shown on mudi's screen only.
func fits(res Result) error {
	switch r := res.(type) {
	case Done:
		if n := written(r.Comment); n > MaxComment {
			return fmt.Errorf("result: comment has %d characters, and at most %d fit in a comment on GitHub", n, MaxComment)
		}
	case Draft:
		if n := utf8.RuneCountInString(r.Title); n > MaxSubIssueTitle {
			return fmt.Errorf("result: the title has %d characters, and GitHub takes at most %d", n, MaxSubIssueTitle)
		}
		if n := written(r.Body); n > MaxDraftBody {
			return fmt.Errorf("result: the body has %d characters, and at most %d fit in an issue on GitHub", n, MaxDraftBody)
		}
	case SubIssues:
		for i, s := range r.Issues {
			if n := utf8.RuneCountInString(s.Title); n > MaxSubIssueTitle {
				return fmt.Errorf("result: sub_issues[%d] title has %d characters, and GitHub takes at most %d", i, n, MaxSubIssueTitle)
			}
			if n := written(s.Body); n > MaxSubIssueBody {
				return fmt.Errorf("result: sub_issues[%d] body has %d characters, and at most %d fit in an issue on GitHub", i, n, MaxSubIssueBody)
			}
		}
	}
	return nil
}

// written is the number of characters of text that are written: the newlines
// at its end are cut before the mark is added.
func written(text string) int {
	return utf8.RuneCountInString(strings.TrimRight(text, "\n"))
}
