package main

import (
	"bufio"
	"bytes"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestManaged(t *testing.T) {
	d := t.TempDir()
	// Model a private config parent even with the guest's group-writable umask.
	if err := os.Chmod(d, 0700); err != nil {
		t.Fatal(err)
	}
	if b, e := exec.CommandContext(t.Context(), "go", "build", "-o", d+"/ap", ".").CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	run := func(ok bool, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), d+"/ap", args...)
		cmd.Dir = d
		cmd.Env = []string{"HOME=" + d, "PATH=/usr/bin:/bin", "XDG_CONFIG_HOME=" + d, "UPSTREAM=sentinel"}
		b, e := cmd.CombinedOutput()
		if (e == nil) != ok || bytes.Contains(b, []byte("sentinel")) {
			t.Fatalf("%v %v %s", args, e, b)
		}
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	policy := `version: 3
cloud:
  listen: ` + l.Addr().String() + `
  token: {env: UPSTREAM}
`
	if e = os.WriteFile(d+"/config.yaml", []byte(policy), 0600); e != nil {
		t.Fatal(e)
	}
	run(false, "status")
	run(true, "init")
	op := d + "/agent-proxy/operator/"
	client := d + "/agent-proxy/client/"
	first, e := os.ReadFile(op + "cloud.password")
	if e != nil || len(first) != 64 {
		t.Fatal("missing credential")
	}
	run(true, "init")
	run(false, "init", "--keyring")
	if e = os.Chmod(op+"cloud.password", 0644); e != nil {
		t.Fatal(e)
	}
	run(false, "init")
	if e = os.Chmod(op+"cloud.password", 0600); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{op + "cloud.password", client + "cloud.password"} {
		b, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(first, b) {
			t.Fatal("credential replaced")
		}
	}
	if e = filepath.Walk(client, func(path string, i os.FileInfo, e error) error {
		if e != nil {
			return e
		}
		if i.Mode().Perm()&0077 != 0 {
			t.Fatal("public material")
		}
		if !i.IsDir() {
			b, e := os.ReadFile(path)
			if e != nil || bytes.Contains(b, []byte("PRIVATE KEY")) || strings.Contains(string(b), "sentinel") {
				t.Fatal("host leak")
			}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	run(false, "start")
	run(false, "status")
	l.Close()
	if e = os.WriteFile(op+"control", []byte("keep"), 0600); e != nil {
		t.Fatal(e)
	}
	run(false, "start")
	if b, e := os.ReadFile(op + "control"); e != nil || string(b) != "keep" {
		t.Fatal("clobbered non-socket")
	}
	os.Remove(op + "control")
	stale, e := net.ListenUnix("unix", &net.UnixAddr{Name: op + "control", Net: "unix"})
	if e != nil {
		t.Fatal(e)
	}
	stale.SetUnlinkOnClose(false)
	defer func() { cmd := exec.Command(d+"/ap", "stop"); cmd.Env = []string{"XDG_CONFIG_HOME=" + d}; cmd.Run() }()
	run(false, "start")
	stale.Close()
	// All contenders use the same private state and inherited lock.
	starts := make(chan bool, 5)
	for range cap(starts) {
		go func() {
			cmd := exec.CommandContext(t.Context(), d+"/ap", "start")
			cmd.Env = []string{"XDG_CONFIG_HOME=" + d}
			starts <- cmd.Run() == nil
		}()
	}
	succeeded := 0
	for range cap(starts) {
		if <-starts {
			succeeded++
		}
	}
	if succeeded != 1 {
		t.Fatalf("successful concurrent starts: %d", succeeded)
	}
	run(false, "start")
	run(true, "status")
	run(true, "stop")
	run(false, "status")
	run(false, "stop")
	l, e = net.Listen("tcp4", l.Addr().String())
	if e != nil {
		t.Fatal("port still held")
	}
	l.Close()
	if e = os.WriteFile(d+"/config.yaml", []byte(policy+"# changed\n"), 0600); e != nil {
		t.Fatal(e)
	}
	run(false, "init")
	run(false, "start")
}

func TestProvisionedClients(t *testing.T) {
	d := t.TempDir()
	if b, e := exec.CommandContext(t.Context(), "go", "build", "-o", d+"/ap", ".").CombinedOutput(); e != nil {
		t.Fatal(e, string(b))
	}
	var listeners []net.Listener
	for range 5 {
		l, e := net.Listen("tcp4", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		listeners = append(listeners, l)
	}
	addr := func(i int) string { return listeners[i].Addr().String() }
	policy := `version: 3
postgres:
  listen: ` + addr(0) + `
  connections:
    staging: {host: db.example.org, user: reader, database: app, password: {env: NEVER}, local_port: ` + strings.Split(addr(1), ":")[1] + `}
kube:
  listen: ` + addr(2) + `
  context: staging
  ca: ca.pem
  server: ` + addr(3) + `
  token: {env: NEVER}
cloud:
  listen: ` + addr(4) + `
  token: {env: NEVER}
`
	write := func(name, data string) {
		if e := os.WriteFile(d+"/"+name, []byte(data), 0700); e != nil {
			t.Fatal(e)
		}
	}
	write("config.yaml", policy)
	write("psql", `#!/bin/sh
test -z "$PGPASSWORD$PGOPTIONS$UPSTREAM" && test "$PGHOST" = 127.0.0.1 && test "$PGUSER:$PGDATABASE" = reader:app &&
grep -q "^127.0.0.1:$PGPORT:app:reader:" "$PGPASSFILE" || exit 2
trap 'exit 38' TERM
echo ready
read line
echo "$line"
exit 37
`)
	write("kubectl", `#!/bin/sh
test "$KUBECONFIG" = "$HOME/.config/agent-proxy/client/kube/config" && test "$4 $5" = "get pods" && test -f "$KUBECONFIG"
`)
	write("gcloud", `#!/bin/sh
test -n "$CLOUDSDK_PROXY_PASSWORD" && test -f "$CLOUDSDK_CORE_CUSTOM_CA_CERTS_FILE" && test "$CLOUDSDK_AUTH_DISABLE_CREDENTIALS" = true
`)
	cmd := func(args ...string) *exec.Cmd {
		c := exec.CommandContext(t.Context(), d+"/ap", args...)
		c.Env = []string{"HOME=" + d, "PATH=" + d + ":/usr/bin:/bin", "KUBECONFIG=/invalid", "PGPASSWORD=unused", "PGOPTIONS=bad", "UPSTREAM=sentinel"}
		c.Dir = d
		return c
	}
	run := func(args ...string) string {
		t.Helper()
		b, e := cmd(args...).CombinedOutput()
		if e != nil {
			t.Fatal(args, e, string(b))
		}
		return string(b)
	}
	run("init")
	cert, e := os.ReadFile(d + "/.config/agent-proxy/client/kube/staging-gateway.pem")
	if e != nil {
		t.Fatal(e)
	}
	write("ca.pem", string(cert))
	for _, l := range listeners {
		l.Close()
	}
	run("start")
	defer run("stop")
	run("kubectl", "staging", "get", "pods", "-nstaging", "-ojson")
	run("gcloud", "version")
	for _, args := range [][]string{{"kubectl", "other", "get", "pods"}, {"kubectl", "staging", "get", "pods", "--kubeconfig=other"}, {"psql", "unknown"}, {"psql", "staging", "-h", "other"}, {"psql", "staging", "--dbname=other"}} {
		if cmd(args...).Run() == nil {
			t.Fatal(args)
		}
	}
	for _, flags := range [][]string{{"-Ashttps://other.invalid"}, {"--client_key=other"}, {"--insecure_skip_tls_verify"}, {"--username=other"}, {"-n", "--", "--server=https://other.invalid"}} {
		if cmd(append([]string{"kubectl", "staging", "get", "pods"}, flags...)...).Run() == nil {
			t.Error("accepted kubectl override", flags)
		}
	}
	clientDir := d + "/.config/agent-proxy/client/"
	if e := os.Chmod(clientDir+"cloud.password", 0644); e != nil {
		t.Fatal(e)
	}
	if cmd("gcloud", "version").Run() == nil {
		t.Error("accepted public local password")
	}
	if e := os.WriteFile(clientDir+"kube/config", []byte("current-context: other"), 0600); e != nil {
		t.Fatal(e)
	}
	if cmd("kubectl", "staging", "get", "pods").Run() == nil {
		t.Error("accepted unrelated kubeconfig")
	}
	launch := func() func() {
		c := cmd("psql", "staging")
		input, e := c.StdinPipe()
		if e != nil {
			t.Fatal(e)
		}
		out, e := c.StdoutPipe()
		if e != nil {
			t.Fatal(e)
		}
		if e = c.Start(); e != nil {
			t.Fatal(e)
		}
		r := bufio.NewReader(out)
		if line, _ := r.ReadString('\n'); line != "ready\n" {
			t.Fatal("psql setup")
		}
		return func() {
			input.Write([]byte("sent\n"))
			input.Close()
			if line, _ := r.ReadString('\n'); line != "sent\n" {
				t.Fatal("streams")
			}
			if c.Wait() == nil || c.ProcessState.ExitCode() != 37 {
				t.Fatal("exit status")
			}
		}
	}
	interrupted := cmd("psql", "staging")
	pipe, e := interrupted.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	defer pipe.Close()
	stdout, e := interrupted.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = interrupted.Start(); e != nil {
		t.Fatal(e)
	}
	if line, _ := bufio.NewReader(stdout).ReadString('\n'); line != "ready\n" {
		t.Fatal("signal setup")
	}
	if e = interrupted.Process.Signal(syscall.SIGTERM); e != nil {
		t.Fatal(e)
	}
	if interrupted.Wait() == nil || interrupted.ProcessState.ExitCode() != 38 {
		t.Fatal("signal not forwarded")
	}
	one, two := launch(), launch()
	one()
	if run("connections") == "" {
		t.Fatal("removed concurrent listener")
	}
	two()
	deadline := time.Now().Add(2 * time.Second)
	for run("connections") != "" {
		if time.Now().After(deadline) {
			t.Fatal("leaked listener")
		}
	}
	run("connect", "staging")
	launch()()
	if run("connections") == "" {
		t.Fatal("removed existing listener")
	}
	run("disconnect", "staging")
}
