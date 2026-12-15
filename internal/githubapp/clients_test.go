package githubapp

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Only a public certificate, local password, ap and a socket enter the client.
// Docker has no external interface. A local relay connects to the host proxy.
func clients(t *testing.T, addr, ca, password string) func(bool, string) string {
	t.Helper()
	image := os.Getenv("AP_TEST_IMAGE")
	name := os.Getenv("AP_TEST_CONTAINER")
	dir := t.TempDir()
	for dst, src := range map[string]string{"ca": ca, "password": password, "ap": "../../bin/ap"} {
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, dst), data, 0700); err != nil {
			t.Fatal(err)
		}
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
	docker(true, "run", "-d", "--rm", "--name", name, "--network", "none", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), "-v", dir+":/client:ro", "--tmpfs", "/tmp:mode=1777,exec", "-w", "/tmp", "-e", "HOME=/tmp", "-e", "PATH=/client:/usr/bin:/bin", "-e", "AP_CONFIG=/tmp/gh", "-e", "AP_CA=/client/ca", "-e", "AP_CLOUD_PASSWORD=/client/password", "-e", "AP_PROXY=http://127.0.0.1:3134", "-e", "NO_PROXY=*", "-e", "GIT_AUTHOR_NAME=Fixture", "-e", "GIT_AUTHOR_EMAIL=test@example.invalid", "-e", "GIT_COMMITTER_NAME=Fixture", "-e", "GIT_COMMITTER_EMAIL=test@example.invalid", image, "/usr/bin/socat", "TCP4-LISTEN:3134,bind=127.0.0.1,reuseaddr,fork", "UNIX-CONNECT:/client/socket")
	return func(ok bool, script string) string {
		t.Helper()
		return docker(ok, "exec", name, "/bin/sh", "-ec", script)
	}
}

func TestClients(t *testing.T) {
	if os.Getenv("AP_TEST_IMAGE") == "" {
		t.Skip("make test-github")
	}
	dir := t.TempDir()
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
	backend := &cgi.Handler{Path: git("", "--exec-path") + "/git-http-backend", Dir: dir, Env: []string{"GIT_PROJECT_ROOT=" + dir, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=fixture", "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1"}}
	f := setup(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "github.com" {
			http.NotFound(w, r)
			return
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
	}))
	run := clients(t, f.proxy.Listener.Addr().String(), f.cfg.Cert, f.cfg.ClientToken)
	t.Log(run(true, "git --version; gh --version"))
	run(false, "ap git ls-remote https://github.com/demo/private.git")
	run(true, "ap git clone https://github.com/demo/project.git")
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
	local("ap git push -qu origin HEAD")
	if bare("rev-parse", "topic") != sha {
		t.Fatal("first push")
	}
	f.offset.Store(int64(56 * time.Minute))
	sha = local("ap git commit -q --allow-empty -m second; ap git push -q; ap git rev-parse HEAD")
	if bare("rev-parse", "topic") != sha || f.mints.Load() != 2 {
		t.Fatal("renewed push")
	}
	if local("ap git remote get-url origin") != "https://github.com/demo/project.git" {
		t.Fatal("remote changed")
	}
}
