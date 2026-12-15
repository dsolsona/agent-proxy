package githubapp

import (
	"context"
	"fmt"
	"io"
	"net"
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
	run := clients(t, "127.0.0.1:0", "../../README.md", "../../README.md")
	t.Log(run(true, "git --version; gh --version"))
	run(false, "ap git push https://github.com/demo/project.git HEAD")
	run(false, "ap gh api repos/other/project")
}
