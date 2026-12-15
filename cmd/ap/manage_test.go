package main

import (
	"bytes"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestManaged(t *testing.T) {
	d := t.TempDir()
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
	stale.Close()
	run(true, "start")
	defer func() { cmd := exec.Command(d+"/ap", "stop"); cmd.Env = []string{"XDG_CONFIG_HOME=" + d}; cmd.Run() }()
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
