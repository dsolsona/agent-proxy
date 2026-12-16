package githubapp

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agent-proxy/internal/config"
)

// Model an upstream that accepts every operation with the host credential.
// Denials must happen before even a verification request.
func TestPersonalPolicy(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("SYNTHETIC", "personal-secret")
	var calls int
	var query string
	var logs bytes.Buffer
	cfg, err := config.Read(strings.NewReader("version: 3\ngithub: {auth: {token: {env: SYNTHETIC}}, repositories: [demo/project]}"))
	if err != nil {
		t.Fatal(err)
	}
	tr := roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		for _, h := range []string{"Cookie", "Proxy-Authorization", "X-Forwarded-For"} {
			if r.Header.Get(h) != "" {
				t.Error("client header reached upstream")
			}
		}
		w := httptest.NewRecorder()
		if r.URL.Host == "github.com" {
			u, p, ok := r.BasicAuth()
			if !ok || u != "x-access-token" || p != "personal-secret" {
				t.Error("Git auth")
			}
		} else {
			if r.Header.Get("Authorization") != "Bearer personal-secret" {
				t.Error("API auth")
			}
			switch r.URL.Path {
			case "/user":
				fmt.Fprint(w, `{"id":1,"login":"fixture"}`)
			case "/repos/demo/project":
				fmt.Fprint(w, `{"id":77,"node_id":"R_1","full_name":"demo/project"}`)
			case "/graphql":
				var doc struct {
					Query string `json:"query"`
				}
				if json.UnmarshalRead(r.Body, &doc) != nil {
					t.Error("query")
				}
				query = doc.Query
				fmt.Fprint(w, `{"data":{}}`)
			default:
				fmt.Fprint(w, "{}")
			}
		}
		return w.Result(), nil
	})
	s := &tokens{cfg: *cfg.GitHub, tr: tr, now: time.Now}
	g := gateway{source: s, log: slog.New(slog.NewJSONHandler(&logs, nil))}
	check := func(path, body string, allow bool) {
		t.Helper()
		method, host, typ := "GET", "api.github.com", "application/json"
		if body != "" {
			method = "POST"
		}
		if strings.HasPrefix(path, "/demo/") {
			host = "github.com"
			if method == "POST" {
				_, service, _ := strings.CutLast(path, "/")
				typ = "application/x-" + service + "-request"
			}
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
		r.Header.Set("Content-Type", typ)
		for _, h := range []string{"Cookie", "Authorization", "Proxy-Authorization", "X-Forwarded-For"} {
			r.Header.Set(h, "client-secret")
		}
		w := httptest.NewRecorder()
		before := calls
		g.forward(w, r, host)
		if allow && (w.Code != 200 || calls <= before) || !allow && (w.Code != 403 || calls != before) {
			t.Errorf("%s: got %d, upstream calls %d", path, w.Code, calls-before)
		}
	}
	const discover = "/demo/project.git/info/refs?service=git-receive-pack"
	const push = "/demo/project.git/git-receive-pack"
	const pulls = "/repos/demo/project/pulls"
	const pr = `{"head":"topic","base":"main","title":"ok"}`
	const create = `{"input":{"repositoryId":"R_1","headRefName":"topic","baseRefName":"main","title":"ok"}}`
	check(discover, "", false)
	check(push, "pack", false)
	check(pulls, pr, false)
	check("/user", "", false)
	check("/repos/demo/private", "", false)
	check("/demo/private.git/git-upload-pack", "pack", false)
	check("/demo/project/info/refs?service=git-upload-pack", "", true)
	check("/demo/project/git-upload-pack", "pack", true)
	check("/graphql", graph(documents["create"], create), false)
	for _, path := range []string{"/repos/demo/project", "/repos/demo/project/issues", "/repos/demo/project/issues/1", pulls, pulls + "/1"} {
		check(path, "", true)
	}
	vars := map[string]string{
		"issues":     `{"owner":"demo","repo":"project","limit":1,"states":["OPEN"]}`,
		"issue":      `{"owner":"demo","repo":"project","number":1}`,
		"pulls":      `{"owner":"demo","repo":"project","limit":1,"state":["OPEN"]}`,
		"pull":       `{"owner":"demo","repo":"project","pr_number":1}`,
		"branch":     `{"owner":"demo","repo":"project","headRefName":"topic","states":["OPEN"]}`,
		"repository": `{"owner":"demo","name":"project"}`,
	}
	for kind, v := range vars {
		check("/graphql", graph(documents[kind], v), true)
		check("/graphql", graph(documents[kind], strings.Replace(v, "demo", "other", 1)), false)
	}
	s.cfg.Permissions = map[string]string{"issues": "read"}
	check("/repos/demo/project/issues", "", false)
	check("/repos/demo/project/issues/1", "", false)
	check(pulls, "", false)
	check("/demo/project/git-upload-pack", "pack", false)
	for kind, v := range vars {
		check("/graphql", graph(documents[kind], v), kind == "issues" || kind == "issue")
		if kind == "issue" && (!strings.Contains(query, "issue(number:") || strings.Contains(query, "PullRequest")) {
			t.Error("issue query retained PR access")
		}
	}
	s.cfg.Permissions = map[string]string{"contents": "write", "pull_requests": "write"}
	check(discover, "", true)
	check(push, "pack", true)
	check(pulls, pr, true)
	check("/graphql", graph(documents["create"], create), true)
	check("/graphql", graph(documents["issue"], vars["issue"]), false)
	check("/graphql", graph(documents["issues"], vars["issues"]), false)
	check("/repos/demo/project/issues", "", false)
	check("/demo/private.git/git-receive-pack", "pack", false)
	check("/repos/demo/private/pulls", pr, false)
	check("/graphql", graph(documents["create"], strings.Replace(create, "R_1", "R_2", 1)), false)
	for _, name := range []string{"topic", "main"} {
		for _, bad := range []string{"HEAD", "fork:branch", "refs/heads/other", "a/../b", ""} {
			check(pulls, strings.Replace(pr, name, bad, 1), false)
			check("/graphql", graph(documents["create"], strings.Replace(create, name, bad, 1)), false)
		}
	}
	if strings.Contains(logs.String(), "secret") || strings.Contains(logs.String(), "topic") {
		t.Fatal("audit leak")
	}
}

func TestGitEcho(t *testing.T) {
	for _, secret := range []string{"personal-secret", "encoded-basic-credential"} {
		var out bytes.Buffer
		data := strings.Repeat("x", 65535) + secret
		err := copyGit(&out, io.MultiReader(strings.NewReader(data[:65539]), strings.NewReader(data[65539:])), "personal-secret", "encoded-basic-credential")
		if err == nil || out.Len() > 65535 {
			t.Fatal("credential echo")
		}
	}
}
