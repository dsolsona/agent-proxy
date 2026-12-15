package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestLaunch(t *testing.T) {
	if os.Getenv("AP_CHILD") == "yes" {
		os.Args = []string{"ap", os.Getenv("TOOL"), "one two"}
		main()
		return
	}
	d := t.TempDir()
	if err := os.WriteFile(d+"/secret", []byte(strings.Repeat("ab", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"git", "gh"} {
		if err := os.WriteFile(d+"/"+tool, []byte(`#!/bin/sh
test "$#" = 1 && test "$1" = 'one two' &&
test "$GH_TOKEN" = placeholder && test -z "$GITHUB_TOKEN$GH_DEBUG$GIT_TRACE$GIT_SSL_NO_VERIFY$NO_PROXY" &&
test "$GIT_ALLOW_PROTOCOL" = https && test "$GH_CONFIG_DIR" = /tmp/isolated &&
test "$HTTPS_PROXY" = "$https_proxy" && test "$GIT_TERMINAL_PROMPT" = 0 && exit 42
exit 3`), 0700); err != nil {
			t.Fatal(err)
		}
		c := exec.Command(os.Args[0], "-test.run=TestLaunch")
		c.Env = []string{"AP_CHILD=yes", "TOOL=" + tool, "PATH=" + d, "AP_CONFIG=/tmp/isolated", "AP_CA=/tmp/ca", "AP_PROXY=http://127.0.0.1:3134", "AP_CLOUD_PASSWORD=" + d + "/secret", "GITHUB_TOKEN=test", "GH_DEBUG=api", "NO_PROXY=*", "GIT_TRACE=1", "GIT_SSL_NO_VERIFY=1"}
		err := c.Run()
		if e, ok := errors.AsType[*exec.ExitError](err); !ok || e.ExitCode() != 42 {
			t.Error(tool, err)
		}
	}
}
