package githubapp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agent-proxy/internal/config"
)

func TestPersonalRotation(t *testing.T) {
	path := t.TempDir() + "/token"
	rotate := func(value string) config.SecretSource {
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		return config.SecretSource{File: path}
	}
	testPersonalRotation(t, rotate)
}

func testPersonalRotation(t *testing.T, rotate func(string) config.SecretSource) {
	now := time.Now()
	source := rotate("synthetic-one\n")
	cfg := config.GitHub{Auth: &config.GitHubAuth{Token: source}, ExpectedAccount: new("Alice"), Repositories: []string{"demo/a", "demo/b"}}
	var calls atomic.Int32
	candidate := "synthetic-one"
	mode := ""
	tr := roundTrip(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Scheme != "https" || r.URL.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer "+candidate {
			t.Error("unexpected verification request")
		}
		w := httptest.NewRecorder()
		switch r.URL.RequestURI() {
		case "/user":
			switch mode {
			case "account":
				fmt.Fprint(w, `{"id":2,"login":"alice"}`)
			case "login":
				fmt.Fprint(w, `{"id":1,"login":"bob"}`)
			case "missing":
				fmt.Fprint(w, `{"login":"alice"}`)
			case "revoked":
				http.Error(w, "synthetic-secret", 401)
			default:
				fmt.Fprint(w, `{"id":1,"login":"alice"}`)
			}
		case "/repos/demo/a":
			fmt.Fprint(w, `{"id":7,"node_id":"A","full_name":"Demo/A"}`)
		case "/repos/demo/b":
			switch mode {
			case "redirect":
				http.Redirect(w, r, "https://other.invalid", 301)
			case "denied":
				http.Error(w, "synthetic-secret", 404)
			case "id":
				fmt.Fprint(w, `{"id":9,"node_id":"B","full_name":"demo/b"}`)
			case "duplicate":
				fmt.Fprint(w, `{"id":7,"node_id":"B","full_name":"demo/b"}`)
			case "node":
				fmt.Fprint(w, `{"id":8,"node_id":"C","full_name":"demo/b"}`)
			case "name":
				fmt.Fprint(w, `{"id":8,"node_id":"B","full_name":"other/b"}`)
			default:
				fmt.Fprint(w, `{"id":8,"node_id":"B","full_name":"demo/b"}`)
			}
		default:
			t.Error("unexpected route")
		}
		return w.Result(), nil
	})
	s := &tokens{cfg: cfg, tr: tr, now: func() time.Time { return now }}
	check := func(want string) {
		t.Helper()
		v, err := s.Token(t.Context())
		if v != want || (err == nil) != (want != "") || err != nil && strings.Contains(err.Error(), "synthetic") {
			t.Error("unexpected token result", mode)
		}
	}
	mode = "login"
	check("")
	if s.pinned != nil || calls.Load() != 1 {
		t.Fatal("accepted wrong startup account")
	}
	now = now.Add(time.Minute)
	mode = ""
	check(candidate)
	rotate("synthetic-two")
	check(candidate)
	now = now.Add(5 * time.Minute)
	candidate = "synthetic-two"
	before := calls.Load()
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { check(candidate) })
	}
	wg.Wait()
	if calls.Load() != before+3 {
		t.Fatal("concurrent refresh")
	}
	s.invalidate("synthetic-one")
	check(candidate)
	s.invalidate(candidate)
	check("")
	candidate = "synthetic-three"
	rotate(candidate)
	for _, mode = range []string{"account", "login", "missing", "revoked", "redirect", "denied", "duplicate", "id", "node", "name"} {
		now = now.Add(time.Minute)
		check("")
		n := calls.Load()
		check("")
		if calls.Load() != n {
			t.Fatal("no failure backoff")
		}
	}
	mode = ""
	now = now.Add(time.Minute)
	check(candidate)
	rotate("bad\nsecond")
	now = now.Add(5 * time.Minute)
	n := calls.Load()
	check("")
	if calls.Load() != n {
		t.Fatal("invalid token reached upstream")
	}
}

func TestPersonalCancellation(t *testing.T) {
	t.Setenv("SYNTHETIC", "synthetic")
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	entered := make(chan struct{})
	s := tokens{lifetime: ctx, cfg: config.GitHub{Auth: &config.GitHubAuth{Token: config.SecretSource{Env: "SYNTHETIC"}}, Repositories: []string{"demo/a"}}, now: time.Now, tr: roundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		if r.URL.Path == "/user" {
			fmt.Fprint(w, `{"id":1,"login":"alice"}`)
		} else {
			close(entered)
			<-r.Context().Done()
			fmt.Fprint(w, `{"id":7,"node_id":"A","full_name":"demo/a"}`)
		}
		return w.Result(), nil
	})}
	caller, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := s.Token(caller); done <- err }()
	<-entered
	cancel()
	if <-done != context.Canceled {
		t.Fatal("caller cancellation")
	}
	stop()
	s.wg.Wait()
	if s.value != "" || s.pinned != nil {
		t.Fatal("adopted after shutdown")
	}
}

func TestRejectionDuringVerification(t *testing.T) {
	t.Setenv("SYNTHETIC", "synthetic")
	s := tokens{cfg: config.GitHub{Auth: &config.GitHubAuth{Token: config.SecretSource{Env: "SYNTHETIC"}}, Repositories: []string{"demo/a"}}, now: time.Now}
	s.tr = roundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		if r.URL.Path == "/user" {
			fmt.Fprint(w, `{"id":1,"login":"alice"}`)
		} else {
			s.invalidate("synthetic")
			fmt.Fprint(w, `{"id":7,"node_id":"A","full_name":"demo/a"}`)
		}
		return w.Result(), nil
	})
	if v, err := s.Token(t.Context()); err == nil || v != "" || s.pinned != nil || s.verifying != "" {
		t.Fatal("adopted rejected candidate")
	}
}
