// Package board puts the issues of the management repository together with
// the session records of their worktrees. It is the one place that does, so
// state.SectionOf and state.EnterAction can decide on a complete state.Issue.
package board

import (
	"context"
	"errors"
	"fmt"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/github"
	"github.com/yagihash/mudi/internal/launch"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
)

// Lister reads the issues of a repository. *github.Client is one.
type Lister interface {
	ListIssues(ctx context.Context, repo config.Repo, query string) ([]state.Issue, error)
}

// List reads the issues of repo that match query and sets the Session of each
// from the record of its worktree under dataDir. The issues keep the order
// the Lister returned them in; grouping into sections is up to the caller
// (state.Sections and state.SectionOf).
//
// A record that can not be read does not fail the whole list. The issue with
// the broken record is left out (showing it as Not started would offer to
// start it over a session that may still hold work), the other issues are
// returned, and the error says which issues were left out and why. So a
// caller gets the issues and a non-nil error at the same time when some
// records are broken. The same goes for the issues the Lister left out
// (*github.LeftOutError) and for a query that matches more issues than the
// Lister reads (*github.MoreMatchesError). If the Lister itself fails, no issues are returned.
func List(ctx context.Context, l Lister, dataDir string, repo config.Repo, query string) ([]state.Issue, error) {
	issues, err := l.ListIssues(ctx, repo, query)
	var errs []error
	var leftOut *github.LeftOutError
	var more *github.MoreMatchesError
	switch {
	case errors.As(err, &leftOut), errors.As(err, &more):
		// The Lister read these issues and left others out: they are listed,
		// and the error says which are not.
		errs = append(errs, err)
	case err != nil:
		return nil, err
	}
	out := make([]state.Issue, 0, len(issues))
	for _, is := range issues {
		s, err := launch.ReadIssue(dataDir, repo, is.Number)
		if err != nil {
			// The error may carry bytes of the record file; it is shown on screen.
			errs = append(errs, fmt.Errorf("issue #%d: %s", is.Number, textsafe.Multiline(err.Error())))
			continue
		}
		is.Session = s
		out = append(out, is)
	}
	return out, errors.Join(errs...)
}
