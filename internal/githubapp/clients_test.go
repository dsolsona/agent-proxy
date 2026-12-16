package githubapp

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"agent-proxy/internal/config"
)

// Only a public certificate, local password, ap and a socket enter the client.
// Docker has no external interface. A local relay connects to the host proxy.
func clients(t *testing.T, addr, ca, password string) func(bool, string) string {
	t.Helper()
	image := os.Getenv("AP_TEST_IMAGE")
	name := os.Getenv("AP_TEST_CONTAINER")
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for dst, src := range map[string]string{"github.pem": ca, "github.password": password, "ap": "../../bin/ap"} {
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, dst), data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(dir+"/github.addr", []byte("127.0.0.1:3134"), 0600); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", dir+"/socket")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				up, e := net.DialTimeout("tcp", addr, time.Second)
				if e != nil {
					return
				}
				defer up.Close()
				go io.Copy(up, c)
				io.Copy(c, up)
			}()
		}
	}()
	docker := func(ok bool, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		if (err == nil) != ok || ctx.Err() != nil {
			t.Fatalf("client %s: %v", args[len(args)-1], err)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", name).Run() })
	docker(true, "run", "-d", "--rm", "--name", name, "--network", "none", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), "-v", dir+":/client:ro", "--tmpfs", "/tmp:mode=1777,exec", "-w", "/tmp",
		"-e", "HOME=/tmp",
		"-e", "PATH=/client:/usr/bin:/bin",
		"-e", "AP_CLIENT_DIR=/client",
		"-e", "NO_PROXY=*",
		"-e", "GIT_AUTHOR_NAME=Fixture",
		"-e", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"-e", "GIT_COMMITTER_NAME=Fixture",
		"-e", "GIT_COMMITTER_EMAIL=test@example.invalid",
		image, "/usr/bin/socat", "TCP4-LISTEN:3134,bind=127.0.0.1,reuseaddr,fork", "UNIX-CONNECT:/client/socket")
	return func(ok bool, script string) string {
		t.Helper()
		return docker(ok, "exec", name, "/bin/sh", "-ec", script)
	}
}

func TestClients(t *testing.T) {
	if os.Getenv("AP_TEST_IMAGE") == "" {
		t.Skip("make test-github")
	}
	for _, mode := range []string{"app", "gh", "token"} {
		t.Run(mode, func(t *testing.T) { testClients(t, mode, false) })
		if mode != "app" {
			t.Run(mode+"-read-only", func(t *testing.T) { testClients(t, mode, true) })
		}
	}
}

func testClients(t *testing.T, mode string, readOnly bool) {
	dir := t.TempDir()
	rotate := func(token string) {
		if mode == "app" {
			return
		}
		path := dir + "/token"
		if mode == "gh" {
			path = dir + "/hosts.yml"
			token = "github.com:\n    user: fixture\n    oauth_token: " + token + "\n"
		}
		if err := os.WriteFile(path, []byte(token), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "GH_CONFIG_DIR"} {
		t.Setenv(key, dir)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+dir+"/missing")
	t.Setenv("GH_TOKEN", "ignored")
	t.Setenv("GITHUB_TOKEN", "ignored")
	rotate("fixture-token-1")
	repo := dir + "/demo/project.git"
	git := func(input string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid"}
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(args, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("", "init", "--bare", "-b", "main", repo)
	bare := func(args ...string) string { return git("", append([]string{"--git-dir", repo}, args...)...) }
	tree := bare("mktree")
	first := bare("commit-tree", tree, "-m", "seed")
	bare("update-ref", "refs/heads/main", first)
	// Distinct tips force Git to compress its upload-pack negotiation.
	for i := range 60 {
		id := bare("commit-tree", tree, "-m", fmt.Sprintf("tip %d", i))
		bare("update-ref", fmt.Sprintf("refs/heads/feature%d", i), id)
	}
	var compressed atomic.Bool
	backend := &cgi.Handler{Path: git("", "--exec-path") + "/git-http-backend", Dir: dir, Env: []string{"GIT_PROJECT_ROOT=" + dir, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=fixture", "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1"}}
	var created atomic.Bool
	f := setupWith(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "github.com" {
			fakeAPI(t, w, r, &created, mode)
			return
		}
		if r.URL.Path == "/demo/project.git/git-upload-pack" && r.Header.Get("Content-Encoding") == "gzip" {
			compressed.Store(true)
		}
		// CGI requires a known length. Only the fixture buffers chunked pushes.
		if r.ContentLength < 0 {
			b, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error("chunked push")
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(b))
			r.ContentLength = int64(len(b))
			r.TransferEncoding = nil
		}
		backend.ServeHTTP(w, r)
	}), func(t *testing.T, c *config.GitHub) tls.Certificate {
		return provisionGitHub(t, c, mode, dir, readOnly)
	})
	client := filepath.Join(filepath.Dir(f.cfg.Cert), "..", "client")
	run := clients(t, f.proxy.Listener.Addr().String(), client+"/github.pem", client+"/github.password")
	t.Log(run(true, "git --version; gh --version"))
	run(false, "ap git ls-remote https://github.com/demo/private.git")
	run(true, "ap git clone https://github.com/demo/project.git")
	if !compressed.Load() {
		t.Fatal("clone did not exercise gzip negotiation")
	}
	local := func(script string) string { return run(true, "cd project; "+script) }
	if !strings.Contains(local("ap git ls-remote origin"), first) {
		t.Fatal("ls-remote")
	}
	next := bare("commit-tree", tree, "-p", first, "-m", "second")
	bare("update-ref", "refs/heads/main", next)
	if local("ap git fetch -q; ap git pull --ff-only -q; ap git rev-parse HEAD") != next {
		t.Fatal("pull")
	}
	before := f.calls.Load()
	sha := local("ap git switch -qc topic; head -c 2097152 /dev/urandom > large; ap git status >/dev/null; ap git diff; ap git add large; ap git commit -qm large; ap git rev-parse HEAD")
	if f.calls.Load() != before {
		t.Fatal("local operation contacted gateway")
	}
	if readOnly {
		run(false, "cd project; ap git push -qu origin HEAD")
		run(false, "ap gh api repos/demo/project/pulls -f head=topic -f base=main -f title=Example")
		if f.calls.Load() != before {
			t.Fatal("read-only push discovery or REST creation forwarded")
		}
		run(false, "ap gh pr create -R demo/project --head topic --base main --title Example --body test")
		if created.Load() || bare("branch", "--list", "topic") != "" {
			t.Fatal("read-only write")
		}
		return
	}
	local("ap git push -qu origin HEAD")
	if bare("rev-parse", "topic") != sha {
		t.Fatal("first push")
	}
	rotate("fixture-token-2")
	f.offset.Store(int64(56 * time.Minute))
	sha = local("ap git commit -q --allow-empty -m second; ap git push -q; ap git rev-parse HEAD")
	if bare("rev-parse", "topic") != sha || f.mints.Load() != 2 {
		t.Fatal("renewed push")
	}
	pass, err := os.ReadFile(client + "/github.password")
	if err != nil || len(pass) != 64 {
		t.Fatal("fixture password")
	}
	if strings.Contains(local("ap git config --list"), string(pass)) {
		t.Fatal("local proxy password exposed in Git config")
	}
	if local("ap git remote get-url origin") != "https://github.com/demo/project.git" {
		t.Fatal("remote changed")
	}
	for _, cmd := range []string{"api repos/demo/project", "issue list -R demo/project", "issue view 1 -R demo/project", "pr list -R demo/project", "pr view 1 -R demo/project"} {
		want := "fixture"
		if strings.HasPrefix(cmd, "issue ") {
			want = "fixture issue"
		}
		if strings.HasPrefix(cmd, "pr ") {
			want = "fixture pull"
		}
		if !strings.Contains(run(true, "ap gh "+cmd), want) {
			t.Fatal(cmd)
		}
	}
	if !strings.Contains(run(true, "ap gh api --paginate 'repos/demo/project/issues?per_page=1'"), "second-page") {
		t.Fatal("pagination")
	}
	if !strings.Contains(run(true, "ap gh pr create -R demo/project --head topic --base main --title Example --body test"), "https://github.com/demo/project/pull/1") || !created.Load() {
		t.Fatal("PR creation")
	}
	run(false, "ap gh api repos/demo/project/issues/2")
	n := f.calls.Load()
	run(false, "ap gh api repos/demo/private")
	run(false, "ap gh issue list -R demo/private")
	run(false, "ap gh api user")
	if f.calls.Load() != n {
		t.Error("denied operation reached server")
	}
	if mode != "app" {
		// Same login, different numeric identity. Reject before any repo
		// lookup, then accept a new credential for the original account.
		rotate("fixture-token-3")
		f.account.Store(456)
		f.offset.Add(int64(6 * time.Minute))
		run(false, "ap gh api repos/demo/project")
		if f.mints.Load() != 3 || f.calls.Load() != n {
			t.Fatal("account switch reached repository")
		}
		rotate("fixture-token-4")
		f.account.Store(123)
		f.offset.Add(int64(time.Minute))
		if !strings.Contains(run(true, "ap gh api repos/demo/project"), "fixture") || f.mints.Load() != 4 {
			t.Fatal("account recovery")
		}
	}
}

func fakeAPI(t *testing.T, w http.ResponseWriter, r *http.Request, created *atomic.Bool, mode string) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/repos/demo/project":
		io.WriteString(w, `{"id":7,"node_id":"R_1","full_name":"demo/project","description":"fixture"}`)
	case "/repos/demo/project/issues/2":
		w.WriteHeader(403)
	case "/repos/demo/project/issues":
		if r.URL.Query().Get("page") == "2" {
			io.WriteString(w, `[{"title":"second-page"}]`)
			return
		}
		w.Header().Set("Link", `<https://api.github.com/repositories/7/issues?per_page=1&page=2>; rel="next"`)
		io.WriteString(w, `[{"title":"fixture"}]`)
	case "/graphql":
		var doc struct {
			Query     string          `json:"query"`
			Variables createVariables `json:"variables"`
		}
		if json.UnmarshalRead(r.Body, &doc) != nil || strings.Contains(doc.Query, "parent {") || strings.Contains(doc.Query, "projectCards") {
			t.Error("unexpected document")
			w.WriteHeader(400)
			return
		}
		// Return only the selection for the expected operation. Keep rewritten
		// documents independent of the production transformations.
		const issues = `{"number":1,"title":"fixture issue","state":"OPEN","url":"https://github.com/demo/project/issues/1"}`
		const pull = `{"number":1,"title":"fixture pull","state":"OPEN","url":"https://github.com/demo/project/pull/1"}`
		const page = `{"totalCount":1,"nodes":[%s],"pageInfo":{"hasNextPage":false,"endCursor":null}}`
		var fields string
		switch doc.Query {
		case documents["issues"]:
			fields = `"hasIssuesEnabled":true,"issues":` + fmt.Sprintf(page, issues)
		case documents["pulls"]:
			fields = `"pullRequests":` + fmt.Sprintf(page, pull)
		case documents["branch"]:
			fields = `"pullRequests":{"nodes":[]},"defaultBranchRef":{"name":"main"}`
		case documents["create"]:
			in := doc.Variables.Input
			if in.Base != "main" || in.Head != "topic" || in.ID != "R_1" || in.Title != "Example" || in.Body != "test" || created.Swap(true) {
				t.Error("incorrect or repeated mutation")
			}
			io.WriteString(w, `{"data":{"createPullRequest":{"pullRequest":{"id":"PR_1","url":"https://github.com/demo/project/pull/1"}}}}`)
			return
		default:
			pullQuery := "pull"
			if mode != "app" {
				pullQuery = "personal-pull"
			}
			switch strings.Join(strings.Fields(doc.Query), " ") {
			case expectedQuery(t, "repository"):
				fields = `"id":"R_1","name":"project","owner":{"login":"demo"},"hasIssuesEnabled":true,"defaultBranchRef":{"name":"main"}`
			case expectedQuery(t, "issue"):
				fields = `"hasIssuesEnabled":true,"issue":{"__typename":"Issue",` + strings.TrimPrefix(issues, "{")
			case expectedQuery(t, pullQuery):
				fields = `"pullRequest":` + pull
			default:
				t.Error("unrecognized GraphQL selection")
				w.WriteHeader(400)
				return
			}
		}
		fmt.Fprintf(w, `{"data":{"repository":{%s}}}`, fields)
	default:
		t.Error("unknown API route")
		w.WriteHeader(404)
	}
}

func expectedQuery(t *testing.T, operation string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + operation + ".graphql")
	if err != nil {
		t.Error(err)
		return ""
	}
	return strings.Join(strings.Fields(string(b)), " ")
}

// Use the real managed leaf and local credential with the synthetic grant.
func provisionGitHub(t *testing.T, c *config.GitHub, mode, dir string, readOnly bool) tls.Certificate {
	t.Helper()
	d := t.TempDir()
	path := d + "/policy"
	auth := `  app_id: 12
  installation_id: 34
  private_key: {env: UNUSED}`
	switch mode {
	case "gh":
		auth = "  auth: gh\n  expected_account: fixture"
	case "token":
		auth = "  auth: {token: {file: " + dir + "/token}}"
	}
	policy := `version: 3
github:
` + auth + `
  repositories: [demo/project]
`
	if !readOnly {
		policy += "  permissions: {contents: write, issues: read, pull_requests: write}\n"
	}
	parsed, err := config.Read(strings.NewReader(policy))
	if err != nil {
		t.Fatal(err)
	}
	if mode != "app" {
		*c = *parsed.GitHub
	}
	if err := os.WriteFile(path, []byte(policy), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "../../bin/ap", "init", "-config", path)
	cmd.Env = []string{"HOME=" + d}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	base := d + "/.config/agent-proxy/"
	c.Cert = base + "operator/github.pem"
	c.Key.File = base + "operator/github.key"
	c.ClientToken.File = base + "operator/github.password"
	if err := os.Link(base+"client/github.pem", base+"operator/ca"); err != nil {
		t.Fatal(err)
	}
	cert, err := tls.LoadX509KeyPair(c.Cert, c.Key.File)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}
