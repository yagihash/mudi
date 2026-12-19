package github

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/yagihash/mudi/internal/config"
	"github.com/yagihash/mudi/internal/state"
	"github.com/yagihash/mudi/internal/textsafe"
)

// OpIssueStatus is the name of the query that reads the statuses a
// repository offers, and the status of an issue and of its sub-issues.
const OpIssueStatus = "MudiIssueStatus"

// OpSetIssueStatus is the name of the mutation that sets an issue's status.
const OpSetIssueStatus = "MudiSetIssueStatus"

// maxStatuses bounds the statuses of a repository read; GitHub offers a
// handful.
const maxStatuses = 50

var issueStatusQuery = fmt.Sprintf(`query %s($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    planningStatuses(first: %d) { nodes { id name } }
    issue(number: $number) {
      id state status { name }
      subIssues(first: %d) { nodes { id number state status { name } repository { nameWithOwner } } }
    }
  }
}`, OpIssueStatus, maxStatuses, maxSubIssues)

var setIssueStatusMutation = fmt.Sprintf(`mutation %s($issue: ID!, $status: ID!) {
  setIssueStatus(input: {issueId: $issue, statusId: $status}) {
    issue { status { name } }
  }
}`, OpSetIssueStatus)

type statusIssueNode struct {
	ID     *string `json:"id"`
	Number *int    `json:"number"`
	State  *string `json:"state"`
	Status *struct {
		Name *string `json:"name"`
	} `json:"status"`
	// Repository is read for sub-issues only.
	Repository *struct {
		NameWithOwner *string `json:"nameWithOwner"`
	} `json:"repository"`
}

func (n statusIssueNode) statusName() string {
	if n.Status == nil || n.Status.Name == nil {
		return ""
	}
	return *n.Status.Name
}

// SetIssueStatus gives issue n of repo the status s, and gives it as well to
// each of its sub-issues that is open and in repo (a sub-issue of another
// repository has that repository's statuses, and is left alone). An issue that already has it is not
// written, so it can be repeated. A closed issue, the parent or a sub-issue,
// is never written: GitHub reopens an issue given a status such as In
// progress, and closing (or reopening) an issue is the user's. StatusUnchanged
// writes nothing.
//
// The status is looked up by its name among the statuses the repository
// offers. A repository that offers none, or none of that name, is left
// alone and that is not an error. A sub-issue that fails does not stop the
// others, nor does the issue itself; the errors are joined.
func (c *Client) SetIssueStatus(ctx context.Context, repo config.Repo, n int, s state.IssueStatus) error {
	if err := c.setIssueStatus(ctx, repo, n, s); err != nil {
		return fmt.Errorf("set the status of issue #%d of %s to %s: %w", n, repo, s, err)
	}
	return nil
}

func (c *Client) setIssueStatus(ctx context.Context, repo config.Repo, n int, s state.IssueStatus) error {
	name := s.Name()
	if name == "" {
		return nil
	}
	var resp struct {
		Repository *struct {
			PlanningStatuses *struct {
				Nodes []*struct {
					ID   *string `json:"id"`
					Name *string `json:"name"`
				}
			} `json:"planningStatuses"`
			Issue *struct {
				statusIssueNode
				SubIssues *struct {
					Nodes []*statusIssueNode
				} `json:"subIssues"`
			}
		}
	}
	vars := map[string]any{"owner": repo.Owner, "name": repo.Name, "number": n}
	if err := c.gql.DoWithContext(ctx, issueStatusQuery, vars, &resp); err != nil {
		return fmt.Errorf("read statuses: %w", err)
	}
	if resp.Repository == nil || resp.Repository.Issue == nil {
		return errors.New("the response has no issue")
	}
	statusID := ""
	if ps := resp.Repository.PlanningStatuses; ps != nil {
		for _, st := range ps.Nodes {
			if st != nil && st.ID != nil && *st.ID != "" && st.Name != nil && *st.Name == name {
				statusID = *st.ID
				break
			}
		}
	}
	if statusID == "" {
		return nil // the repository does not offer it
	}
	is := resp.Repository.Issue
	var errs []error
	if err := c.setOne(ctx, is.statusIssueNode, statusID, name); err != nil {
		errs = append(errs, err)
	}
	if is.SubIssues == nil {
		return errors.Join(append(errs, errors.New("the response has no sub-issues"))...)
	}
	for _, sub := range is.SubIssues.Nodes {
		if sub == nil {
			continue // not visible
		}
		// Statuses belong to a repository: a sub-issue of another one has
		// statuses of its own, and is left alone.
		if sub.Repository == nil || sub.Repository.NameWithOwner == nil || !strings.EqualFold(*sub.Repository.NameWithOwner, repo.String()) {
			continue
		}
		if err := c.setOne(ctx, *sub, statusID, name); err != nil {
			if sub.Number != nil {
				err = fmt.Errorf("sub-issue #%d: %w", *sub.Number, err)
			}
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// setOne writes the status of one issue, unless it has it already or is not
// open.
func (c *Client) setOne(ctx context.Context, is statusIssueNode, statusID, name string) error {
	if is.State == nil {
		return errors.New("an issue has no state")
	}
	if *is.State != "OPEN" || is.statusName() == name {
		return nil
	}
	if is.ID == nil || *is.ID == "" {
		return errors.New("an issue has no id")
	}
	var resp struct {
		SetIssueStatus *struct {
			Issue *statusIssueNode
		} `json:"setIssueStatus"`
	}
	vars := map[string]any{"issue": *is.ID, "status": statusID}
	if err := c.gql.DoWithContext(ctx, setIssueStatusMutation, vars, &resp); err != nil {
		return err
	}
	if resp.SetIssueStatus == nil || resp.SetIssueStatus.Issue == nil {
		return errors.New("the response has no issue")
	}
	if got := resp.SetIssueStatus.Issue.statusName(); got != name {
		return fmt.Errorf("the issue has status %q after the request", textsafe.Line(got))
	}
	return nil
}
