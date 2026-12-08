package githubtest

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
)

// withIssue runs fn on the issue named by the request path with f.mu held. It
// writes a 404 and returns false if the issue does not exist.
func (f *Fake) withIssue(w http.ResponseWriter, r *http.Request, fn func(is *Issue)) bool {
	number, err := strconv.Atoi(r.PathValue("number"))
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		if rs, ok := f.repos[r.PathValue("owner")+"/"+r.PathValue("repo")]; ok {
			if is, ok := rs.issues[number]; ok {
				fn(is)
				return true
			}
		}
	}
	writeError(w, http.StatusNotFound, "Not Found")
	return false
}

func labelsJSON(labels []string) []labelJSON {
	out := []labelJSON{}
	for _, l := range labels {
		out = append(out, labelJSON{Name: l})
	}
	return out
}

func (f *Fake) addLabels(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Labels []string `json:"labels"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "Invalid request body")
		return
	}
	var out []labelJSON
	f.withIssue(w, r, func(is *Issue) {
		for _, l := range in.Labels {
			if !slices.Contains(is.Labels, l) {
				is.Labels = append(is.Labels, l)
			}
		}
		out = labelsJSON(is.Labels)
		writeJSON(w, http.StatusOK, out)
	})
}

func (f *Fake) removeLabel(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	f.withIssue(w, r, func(is *Issue) {
		i := slices.Index(is.Labels, name)
		if i < 0 {
			writeError(w, http.StatusNotFound, "Label does not exist")
			return
		}
		is.Labels = slices.Delete(is.Labels, i, i+1)
		writeJSON(w, http.StatusOK, labelsJSON(is.Labels))
	})
}

type commentResponse struct {
	ID   int64  `json:"id"`
	Body string `json:"body"`
}

func (f *Fake) createComment(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Body string `json:"body"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Body == "" {
		writeError(w, http.StatusUnprocessableEntity, "Validation Failed")
		return
	}
	f.withIssue(w, r, func(is *Issue) {
		f.nextID++
		c := Comment{ID: f.nextID, Body: in.Body}
		is.Comments = append(is.Comments, c)
		writeJSON(w, http.StatusCreated, commentResponse{ID: c.ID, Body: c.Body})
	})
}

func (f *Fake) listComments(w http.ResponseWriter, r *http.Request) {
	f.withIssue(w, r, func(is *Issue) {
		out := []commentResponse{}
		for _, c := range is.Comments {
			out = append(out, commentResponse{ID: c.ID, Body: c.Body})
		}
		writeJSON(w, http.StatusOK, out)
	})
}
