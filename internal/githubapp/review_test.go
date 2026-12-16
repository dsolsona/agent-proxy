package githubapp

import (
	"context"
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

func personalGateway(t *testing.T, handle http.HandlerFunc) *gateway {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("TEST_PERSONAL", "fixture-secret")
	cfg, err := config.Read(strings.NewReader(`version: 3
github:
  auth: {token: {env: TEST_PERSONAL}}
  repositories: [demo/project]
  permissions: {contents: write, issues: read, pull_requests: write}
`))
	if err != nil {
		t.Fatal(err)
	}
	s := &tokens{lifetime: t.Context(), cfg: *cfg.GitHub, now: time.Now, tr: roundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		if r.URL.Path == "/user" {
			io.WriteString(w, `{"login":"demo","id":2}`)
		} else {
			handle(w, r)
		}
		return w.Result(), nil
	})}
	g := &gateway{source: s, log: slog.New(slog.DiscardHandler)}
	t.Cleanup(g.Close)
	if _, err := s.Token(t.Context()); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestCachedRepositoryReplacement(t *testing.T) {
	const path = "/repos/demo/project"
	id := 7
	forwarded := 0
	g := personalGateway(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == path {
			fmt.Fprintf(w, `{"id":%d,"node_id":"R_1","full_name":"demo/project","description":"private"}`, id)
			return
		}
		forwarded++
		io.WriteString(w, `{"data":{"private":true}}`)
	})
	id = 8
	for _, tc := range []struct{ path, body string }{
		{path, ""}, {path + "/issues", ""}, {path + "/pulls", `{"head":"feature","base":"main","title":"example"}`},
		{"/demo/project.git/info/refs?service=git-upload-pack", ""},
		{"/demo/project.git/git-receive-pack", "pack"},
		{"/graphql", graph(documents["pull"], `{"repo":"project","owner":"demo","pr_number":1}`)},
		{"/graphql", graph(documents["create"], `{"input":{"repositoryId":"R_1","headRefName":"topic","baseRefName":"main","title":"title"}}`)},
	} {
		method := "GET"
		if tc.body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, tc.path, strings.NewReader(tc.body))
		r.Host = "api.github.com"
		r.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(tc.path, "/demo/") {
			r.Host = "github.com"
			r.Header.Set("Content-Type", "application/x-git-receive-pack-request")
		}
		w := httptest.NewRecorder()
		g.forward(w, r, r.Host)
		if w.Code < 400 || strings.Contains(w.Body.String(), "private") {
			t.Error("served remapped repository", tc.path)
		}
	}
	if forwarded != 0 {
		t.Error("forwarded operations to replacement", forwarded)
	}
}

func TestAPIResponseIsolation(t *testing.T) {
	const repo = "/repos/demo/project"
	var accept string
	g := personalGateway(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == repo {
			io.WriteString(w, `{"id":7,"node_id":"R_1","full_name":"demo/project"}`)
			return
		}
		accept = r.Header.Get("Accept")
		io.WriteString(w, `{"title":"fixture\u002dsecret"}`)
	})
	r := httptest.NewRequest("GET", repo+"/pulls/1", nil)
	r.Host = "api.github.com"
	r.Header.Set("Accept", "application/vnd.github.diff")
	w := httptest.NewRecorder()
	g.forward(w, r, r.Host)
	if strings.Contains(accept, "diff") {
		t.Error("client selected non-JSON PR representation")
	}
	if w.Code != 502 || strings.Contains(w.Body.String(), "secret") {
		t.Error("encoded credential echo")
	}
}

func TestMalformedPersonalIdentity(t *testing.T) {
	t.Setenv("TEST_PERSONAL", "fixture-secret")
	for _, tc := range []struct{ login, name, node string }{
		{" ", "demo/project", "NODE"},
		{"demo", "demo/project", " "},
		{"demo", "demo/project", strings.Repeat("x", 1<<20)},
		{"demo", "demo/projec\u212a", "NODE"},
		{"\u212a", "demo/project", "NODE"},
	} {
		s := tokens{now: time.Now, cfg: config.GitHub{Auth: &config.GitHubAuth{Token: config.SecretSource{Env: "TEST_PERSONAL"}}, Repositories: []string{"demo/project"}}}
		if tc.name != "demo/project" {
			s.cfg.Repositories = []string{"demo/projeck"}
		}
		if tc.login == "\u212a" {
			s.cfg.ExpectedAccount = new("K")
		}
		s.tr = roundTrip(func(r *http.Request) (*http.Response, error) {
			w := httptest.NewRecorder()
			if r.URL.Path == "/user" {
				fmt.Fprintf(w, `{"login":%q,"id":1}`, tc.login)
			} else {
				fmt.Fprintf(w, `{"full_name":%q,"node_id":%q,"id":2}`, tc.name, tc.node)
			}
			return w.Result(), nil
		})
		if _, err := s.Token(t.Context()); err == nil {
			t.Errorf("accepted malformed identity: login %q, name %q, node length %d", tc.login, tc.name, len(tc.node))
		}
	}
}

func TestRepositoryCheckRecovery(t *testing.T) {
	var checks, writes int
	var status int
	var cancel context.CancelFunc
	g := personalGateway(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			writes++
			io.WriteString(w, `{"title":"ok\nline"}`)
			return
		}
		if r.URL.Path != "/repos/demo/project" || r.Header.Get("If-None-Match") != "" || r.Header.Get("Authorization") != "Bearer fixture-secret" {
			t.Error("unexpected identity request")
		}
		checks++
		if cancel != nil {
			cancel()
		}
		if status != 0 {
			w.Header().Set("Location", "https://other.invalid")
			http.Error(w, "private", status)
			return
		}
		io.WriteString(w, `{"id":7,"node_id":"R_1","full_name":"Demo/Project"}`)
	})
	now := time.Now()
	g.source.now = func() time.Time { return now }
	send := func(want int, interrupt bool) {
		t.Helper()
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		if interrupt {
			cancel = stop
		} else {
			cancel = nil
		}
		r := httptest.NewRequestWithContext(ctx, "POST", "/repos/demo/project/pulls", strings.NewReader(`{"head":"topic","base":"main","title":"example"}`))
		r.Host = "api.github.com"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("If-None-Match", "spoof")
		w := httptest.NewRecorder()
		g.forward(w, r, r.Host)
		if w.Code != want || strings.Contains(w.Body.String(), "private") || w.Header().Get("Location") != "" {
			t.Error("unexpected result", w.Code)
		}
	}
	send(502, true)
	for _, status = range []int{301, 404, 401} {
		send(502, false)
	}
	status = 0
	before := checks
	send(502, false)
	if checks != before || writes != 0 {
		t.Fatal("rejected request replayed or cooldown ignored")
	}
	now = now.Add(6 * time.Second)
	send(200, false)
	if writes != 1 {
		t.Fatal("recovery")
	}
}

func TestEscapedJSON(t *testing.T) {
	for _, bad := range []string{`{"key":"\u0073ecret"}`, `{"\u0073ecret":1}`, `{"text":"a\n"}{}`, `{"text":"a\n","text":1}`, `{"text":"a\n"`} {
		if safeJSON([]byte(bad), "secret") {
			t.Error("accepted invalid or sensitive JSON")
		}
	}
	if !safeJSON([]byte(`[{"key":"line\nvalue"}]`), "secret") {
		t.Error("ordinary escaped JSON")
	}
}
