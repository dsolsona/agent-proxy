package githubapp

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agent-proxy/internal/config"
)

func graph(doc, vars string) string {
	q, _ := json.Marshal(doc)
	return fmt.Sprintf(`{"query":%s,"variables":%s}`, q, vars)
}

func TestAPI(t *testing.T) {
	s := &tokens{cfg: config.GitHub{Repositories: []string{"demo/project"}, Permissions: map[string]string{"issues": "read", "pull_requests": "write"}}, pinned: map[string]identity{"R_1": {Name: "demo/project"}}}
	check := func(path, body string, want bool) {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if (s.apiRoute(r).kind != "") != want {
			t.Errorf("route %s want %t", path, want)
		}
	}
	for _, p := range []string{"", "/issues", "/issues?per_page=1&page=2", "/pulls/1", "/issues/42", "/pulls"} {
		check("/repos/demo/project"+p, "", true)
	}
	for _, p := range []string{"/app/installations/34/access_tokens", "/repos/demo/other", "/repos/demo/project/issues?access_token=x", "/repos/demo/project/issues?page=1&page=2", "/repos/demo/project/pulls/0", "/repos/demo/project/actions", "/search/issues", "/repos/demo/project/git/refs"} {
		check(p, "", false)
	}
	pr := `{"head":"topic","base":"main","title":"ok"}`
	check("/repos/demo/project/pulls", pr, true)
	for _, b := range []string{strings.Replace(pr, "topic", "fork:topic", 1), strings.Replace(pr, "topic", "../evil", 1), `{"title":"ok","head":"x","head":"y","base":"main"}`, `{"title":"ok","head":"x","base":"main","head_repo":"other"}`, strings.Repeat(" ", 1<<20) + pr} {
		check("/repos/demo/project/pulls", b, false)
	}
	vars := `{"owner":"demo","repo":"project","limit":1,"states":["OPEN"],"endCursor":"next"}`
	create := `{"input":{"repositoryId":"R_1","baseRefName":"main","headRefName":"topic","title":"hi"}}`
	check("/graphql", graph(documents["issues"], vars), true)
	check("/graphql", graph(documents["create"], create), true)
	for _, b := range []string{graph(documents["create"], strings.Replace(create, "R_1", "R_2", 1)), graph(documents["create"], strings.Replace(create, "topic", "fork:topic", 1)), graph(documents["issues"], strings.Replace(vars, "demo", "other", 1)), graph(documents["issues"], strings.Replace(vars, "limit", "extra", 1)), graph(documents["issues"]+" query Extra {viewer{login}}", vars), graph(strings.Replace(documents["issues"], "hasIssuesEnabled", `second: repository(owner:"other", name:"private"){id}`, 1), vars), "[" + graph(documents["issues"], vars) + "]", graph(documents["issues"], strings.Replace(vars, "1", "1,\"limit\":2", 1))} {
		check("/graphql", b, false)
	}
	s.cfg.Permissions["pull_requests"] = "read"
	check("/graphql", graph(documents["create"], create), false)
	check("/repos/demo/project/pulls", pr, false)
}

func TestResponses(t *testing.T) {
	for _, status := range []int{302, 304, 403, 429} {
		f := setup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Set-Cookie", "sensitive")
			w.Header().Set("Location", "https://other.invalid/private")
			w.Header().Set("ETag", "tag")
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(status)
		}))
		for _, path := range []string{"api.github.com/repos/demo/project", "github.com/demo/project.git/info/refs?service=git-upload-pack"} {
			resp, err := f.client(true, "").Get("https://" + path)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			want := status
			if status == 302 {
				want = 403
			}
			if resp.StatusCode != want || resp.Header.Get("Set-Cookie")+resp.Header.Get("Location") != "" || status == 304 && resp.Header.Get("ETag") != "tag" || status == 429 && resp.Header.Get("Retry-After") != "5" {
				t.Error(status)
			}
		}
		if f.mints.Load() != 1 {
			t.Error("refresh storm")
		}
	}
}

func TestCanonicalPagination(t *testing.T) {
	for _, collection := range []string{"issues", "pulls"} {
		path := "/repos/demo/project/" + collection
		link := func(target string) string { return "<" + target + ">; rel=\"next\"" }
		canonical := apiOrigin + "/repositories/7/" + collection + "?page=2"
		named := apiOrigin + path + "?page=2"
		for _, target := range []string{canonical, named, strings.Replace(canonical, "/7/", "/8/", 1), strings.Replace(canonical, "api.github.com", "example.invalid", 1), strings.Replace(canonical, collection, "actions", 1), canonical + "&access_token=bad", canonical + "&page=3"} {
			f := setup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Link", link(target))
				w.Write([]byte("[]"))
			}))
			resp, err := f.client(true, "").Get(apiOrigin + path)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			want := ""
			if target == canonical || target == named {
				want = link(named)
			}
			if resp.Header.Get("Link") != want {
				t.Errorf("wrong pagination for %s", target)
			}
		}
	}
}

func TestDetailDocuments(t *testing.T) {
	for _, tc := range []struct{ kind, number, field string }{{"issue", "number", "issueOrPullRequest"}, {"pull", "pr_number", "pullRequest"}} {
		f := setup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var doc struct {
				Query string `json:"query"`
			}
			if json.UnmarshalRead(r.Body, &doc) != nil || strings.Contains(doc.Query, "projectCards") || !strings.Contains(doc.Query, tc.field+"(") || !strings.Contains(doc.Query, "title") {
				t.Error("unexpected detail selection", tc.kind)
			}
			w.Write([]byte(`{"data":{"repository":{}}}`))
		}))
		vars := fmt.Sprintf(`{"owner":"demo","repo":"project","%s":1}`, tc.number)
		send := func(query string) int {
			resp, err := f.client(true, "").Post(apiOrigin+"/graphql", "application/json", strings.NewReader(graph(query, vars)))
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			return resp.StatusCode
		}
		if send(documents[tc.kind]) != 200 || send(strings.Replace(documents[tc.kind], "title", "title,viewerCanUpdate", 1)) != 403 || f.calls.Load() != 1 {
			t.Error("detail authorization")
		}
	}
}
