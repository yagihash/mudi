package githubtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
)

// issueRef locates an issue in the fake.
type issueRef struct {
	owner, name string
	number      int
}

// SubIssues returns the sub-issues of a parent in the order they were added.
func (f *Fake) SubIssues(owner, repo string, number int) []Issue {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []Issue
	for _, id := range f.children[issueRef{owner, repo, number}] {
		_, is := f.byID(id)
		cp := *is
		cp.Labels = append([]string(nil), is.Labels...)
		out = append(out, cp)
	}
	return out
}

// byID finds an issue by its id across repositories. f.mu must be held.
func (f *Fake) byID(id int64) (issueRef, *Issue) {
	for _, rs := range f.repos {
		for n, is := range rs.issues {
			if is.ID == id {
				return issueRef{rs.owner, rs.name, n}, is
			}
		}
	}
	return issueRef{}, nil
}

// createIssue handles POST /repos/{owner}/{repo}/issues.
func (f *Fake) createIssue(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Title == "" {
		writeError(w, http.StatusUnprocessableEntity, "Validation Failed")
		return
	}
	owner, repo := r.PathValue("owner"), r.PathValue("repo")
	f.mu.Lock()
	_, exists := f.repos[owner+"/"+repo]
	f.mu.Unlock()
	if !exists {
		writeError(w, http.StatusNotFound, "Not Found")
		return
	}
	is := f.AddIssue(owner, repo, Issue{Title: in.Title, Body: in.Body})
	writeJSON(w, http.StatusCreated, issueJSON(owner, repo, is))
}

// addSubIssue handles POST /repos/{owner}/{repo}/issues/{number}/sub_issues.
func (f *Fake) addSubIssue(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		writeError(w, http.StatusNotFound, "Not Found")
		return
	}
	var in struct {
		SubIssueID int64 `json:"sub_issue_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "Validation Failed")
		return
	}
	owner, repo := r.PathValue("owner"), r.PathValue("repo")
	parent := issueRef{owner, repo, number}

	f.mu.Lock()
	rs, ok := f.repos[owner+"/"+repo]
	var p *Issue
	if ok {
		p = rs.issues[number]
	}
	if p == nil {
		f.mu.Unlock()
		writeError(w, http.StatusNotFound, "Not Found")
		return
	}
	childRef, child := f.byID(in.SubIssueID)
	switch {
	case child == nil:
		f.mu.Unlock()
		writeError(w, http.StatusNotFound, fmt.Sprintf("Not Found: no issue with id %d", in.SubIssueID))
		return
	case childRef == parent:
		f.mu.Unlock()
		writeError(w, http.StatusUnprocessableEntity, "An issue cannot be its own sub-issue")
		return
	}
	if _, has := f.parents[in.SubIssueID]; has {
		f.mu.Unlock()
		writeError(w, http.StatusUnprocessableEntity, "Issue already has a parent")
		return
	}
	f.parents[in.SubIssueID] = parent
	f.children[parent] = append(f.children[parent], in.SubIssueID)
	resp := issueJSON(owner, repo, *p)
	f.mu.Unlock()
	writeJSON(w, http.StatusCreated, resp)
}

// listSubIssues handles GET /repos/{owner}/{repo}/issues/{number}/sub_issues.
// It does not paginate: all sub-issues are returned in one page.
func (f *Fake) listSubIssues(w http.ResponseWriter, r *http.Request) {
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		writeError(w, http.StatusNotFound, "Not Found")
		return
	}
	owner, repo := r.PathValue("owner"), r.PathValue("repo")
	if _, ok := f.GetIssue(owner, repo, number); !ok {
		writeError(w, http.StatusNotFound, "Not Found")
		return
	}
	f.mu.Lock()
	out := []issueResponse{}
	for _, id := range f.children[issueRef{owner, repo, number}] {
		ref, is := f.byID(id)
		out = append(out, issueJSON(ref.owner, ref.name, *is))
	}
	f.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}
