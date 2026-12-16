package githubapp

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
	"slices"
	"strings"
)

type createVariables struct {
	Input struct {
		ID     string `json:"repositoryId"`
		Base   string `json:"baseRefName"`
		Head   string `json:"headRefName"`
		Title  string `json:"title"`
		Body   string `json:"body"`
		Draft  bool   `json:"draft"`
		Modify bool   `json:"maintainerCanModify"`
	} `json:"input"`
}

func (s *tokens) graphql(r *http.Request) operation {
	var deny operation
	var doc struct {
		Query     string         `json:"query"`
		Variables jsontext.Value `json:"variables"`
	}
	if !decode(jsonBody(r), &doc) {
		return deny
	}
	var kind string
	for k, q := range documents {
		if doc.Query == q {
			kind = k
			break
		}
	}
	if kind == "" {
		return deny
	}
	pull := s.cfg.Permissions["pull_requests"]
	if kind == "create" {
		var v createVariables
		if pull != "write" || !decode(doc.Variables, &v) {
			return deny
		}
		in := v.Input
		id, ok := s.pinned[in.ID]
		if !ok || !branch(in.Base) || !branch(in.Head) || in.Title == "" {
			return deny
		}
		return operation{id.Name, kind}
	}
	var v struct {
		Owner  string   `json:"owner"`
		Repo   string   `json:"repo"`
		Name   string   `json:"name"`
		Number int      `json:"number"`
		PR     int      `json:"pr_number"`
		Limit  int      `json:"limit"`
		Cursor string   `json:"endCursor"`
		States []string `json:"states"`
		State  []string `json:"state"`
		Head   string   `json:"headRefName"`
	}
	if !decode(doc.Variables, &v) {
		return deny
	}
	// Reject even unused variables. Future gh documents require a fresh review.
	var keys map[string]jsontext.Value
	if !decode(doc.Variables, &keys) {
		return deny
	}
	allowed := []string{"owner", "repo"}
	if kind == "issues" || kind == "issue" {
		if s.cfg.Permissions["issues"] == "" {
			return deny
		}
	} else if pull == "" {
		return deny
	}
	switch kind {
	case "repository":
		allowed = []string{"owner", "name"}
		v.Repo = v.Name
	case "issues", "pulls":
		allowed = append(allowed, "limit", "endCursor")
		states := v.States
		if kind == "pulls" {
			allowed = append(allowed, "state")
			states = v.State
		} else {
			allowed = append(allowed, "states")
		}
		if v.Limit < 1 || v.Limit > 100 || len(v.Cursor) > 1024 || !slices.Equal(states, []string{"OPEN"}) {
			return deny
		}
	case "issue":
		allowed = append(allowed, "number")
		if v.Number < 1 || v.Number > 2147483647 {
			return deny
		}
	case "pull":
		allowed = append(allowed, "pr_number")
		if v.PR < 1 || v.PR > 2147483647 {
			return deny
		}
	case "branch":
		allowed = append(allowed, "headRefName", "states")
		if !branch(v.Head) || !slices.Equal(v.States, []string{"OPEN"}) {
			return deny
		}
	default:
		return deny
	}
	for k, value := range keys {
		if !slices.Contains(allowed, k) || value.Kind() == 'n' {
			return deny
		}
	}
	for _, ch := range v.Owner + v.Repo {
		if ch > 127 {
			return deny
		}
	}
	repo := strings.ToLower(v.Owner + "/" + v.Repo)
	if !slices.Contains(s.cfg.Repositories, repo) {
		return deny
	}
	// Rewrite only after matching the entire client document and validating
	// its variables. Never apply these substitutions to arbitrary client text.
	switch kind {
	case "repository":
		// Explicit, same-repository PR creation doesn't need the fork parent.
		doc.Query = strings.Replace(documents[kind], "parent {\n\t\t\t\t...repo\n\t\t\t}", "", 1)
	case "issue", "pull":
		// gh 2.45 requests retired Projects classic fields, including both
		// branches of the issueOrPullRequest union.
		const cards = "projectCards(first:100){nodes{project{name}column{name}},totalCount},"
		doc.Query = strings.ReplaceAll(documents[kind], cards, "")
		if s.cfg.Auth != nil {
			switch {
			case kind == "issue" && pull == "":
				// Narrow the union to Issue before sending the query.
				before, _, ok := strings.Cut(doc.Query, "...on PullRequest{")
				if !ok {
					return deny
				}
				doc.Query = strings.Replace(before, "issue: issueOrPullRequest(", "issue(", 1) + "} } }"
			case kind == "pull":
				// The personal policy does not delegate checks or workflow data.
				before, _, ok := strings.Cut(doc.Query, "statusCheckRollup:")
				if !ok {
					return deny
				}
				doc.Query = strings.Replace(before, "headRepository{id,name},", "", 1) + "id} } }"
			}
		}
	default:
		return operation{repo, kind}
	}
	if strings.Contains(doc.Query, "projectCards") || strings.Contains(doc.Query, "parent {") {
		return deny
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return deny
	}
	r.Body = io.NopCloser(bytes.NewReader(b))
	r.ContentLength = int64(len(b))
	return operation{repo, kind}
}
