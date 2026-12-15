package githubapp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agent-proxy/internal/config"
)

func TestGitRoute(t *testing.T) {
	c := config.GitHub{Repositories: []string{"demo/project"}, Permissions: map[string]string{"contents": "read"}}
	for _, p := range []string{"demo/project", "DEMO/Project.git", "demo/project.git.git", "demo/projectx", "demo2/project", "demo//project", "demo%2fproject", "demo%5Cproject", "demo/../project", "demo/project/", "demo/project.git/info/lfs"} {
		for _, q := range []string{"service=git-upload-pack", "service=git-receive-pack", "service=other", "service=git-upload-pack&token=x", "service=git-upload-pack&service=git-upload-pack"} {
			r := httptest.NewRequest("GET", "/"+p+"/info/refs?"+q, nil)
			want := (p == "demo/project" || p == "DEMO/Project.git") && q == "service=git-upload-pack"
			if (gitRoute(c, r).kind != "") != want {
				t.Error(p, q)
			}
		}
	}
	r := httptest.NewRequest("POST", "/demo/project/git-receive-pack", nil)
	r.Header.Set("Content-Type", "application/x-git-receive-pack-request")
	if gitRoute(c, r).kind != "" {
		t.Error("read-only push")
	}
	c.Permissions["contents"] = "write"
	r.Header.Set("Content-Type", "text/plain")
	if gitRoute(c, r).kind != "" {
		t.Error("wrong media type")
	}
}

func TestStreaming(t *testing.T) {
	const path = "https://github.com/demo/project/git-receive-pack"
	entered := make(chan struct{})
	canceled := make(chan struct{})
	f := setup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch string(b) {
		case "cancel":
			close(entered)
			<-r.Context().Done()
			close(canceled)
		case "reject":
			w.WriteHeader(401)
			io.WriteString(w, "private diagnostic")
		default:
			io.WriteString(w, "ok")
		}
	}))
	send := func(ctx context.Context, data string) int {
		r, _ := http.NewRequestWithContext(ctx, "POST", path, strings.NewReader(data))
		r.Header.Set("Content-Type", "application/x-git-receive-pack-request")
		r.Header.Set("Expect", "100-continue")
		resp, err := f.client(true, "").Do(r)
		if err != nil {
			return 0
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if strings.Contains(string(b), "private") {
			t.Error("leak")
		}
		return resp.StatusCode
	}
	if send(t.Context(), "ok") != 200 {
		t.Fatal("continue")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go send(ctx, "cancel")
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("origin")
	}
	cancel()
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("cancel")
	}
	if send(t.Context(), "reject") != 401 || send(t.Context(), "other") != 502 || f.calls.Load() != 3 {
		t.Fatal("write replay or stale token")
	}
}
